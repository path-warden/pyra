package codeintel

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Import-resolution strategies (profile.json import_strategies;
// OKF-N3GWW3KZRC56 Requirement 4).
const (
	StrategyDottedPackage     = "dotted_package"
	StrategyPyInitReexport    = "py_init_reexport"
	StrategyRelativePath      = "relative_path"
	StrategyTSConfigPaths     = "tsconfig_paths"
	StrategyPackageWorkspaces = "package_workspaces"
	StrategyJSBarrel          = "js_barrel"
	StrategyGoModule          = "go_module"
	StrategyJVMPackageDir     = "jvm_package_dir"
	StrategyCInclude          = "c_include"
	StrategyRustModule        = "rust_module"
	// StrategyShellSource resolves Bash `source` and `.` (OKF-GRGF6NN9NVWE
	// REQ-1201, design 3.11).
	StrategyShellSource = "shell_source"
)

// maxReExportDepth bounds re-export chains (barrels, package __init__).
const maxReExportDepth = 5

// ImportTarget is where an import binding leads.
type ImportTarget struct {
	// Files are the repository files the binding resolves to, sorted.
	Files []string
	// Namespace reports that a named binding resolved to a module rather than
	// a definition (Python `from pkg import mod`, Rust `use a::module`), so
	// `Name.member` reaches Files.
	Namespace bool
	// External is set when the module names no repository file.
	External *ExternalRef

	// defines reports that Files were verified to define the binding's
	// exported name (directly or through re-exports).
	defines bool
}

// ExternalRef names an external package: an import no repository file
// defines, keyed by its normalized package name (REQ-210).
type ExternalRef struct {
	Ecosystem string
	Package   string
}

// ID is the external node id, "external:<ecosystem>:<package>".
func (e ExternalRef) ID() string { return "external:" + e.Ecosystem + ":" + e.Package }

// ImportResolver resolves import bindings to repository files or external
// packages. Manifests are read at most once per resolver. It is safe for
// concurrent use.
type ImportResolver struct {
	root  string
	facts map[string]*FileFacts
	dirs  map[string][]string // repo dir → parsed files in it, sorted

	mu          sync.Mutex
	existsCache map[string]bool
	tsconfigs   map[string]*tsConfig
	workspaces  map[string]workspacePackage
	gomods      map[string]*goMod
	compileDirs []string
	compileOnce sync.Once
	diagnostics map[string]bool
}

// NewImportResolver builds a resolver over the parsed files of one graph
// build. root is the repository root the file paths are relative to.
func NewImportResolver(root string, facts []FileFacts) *ImportResolver {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	r := &ImportResolver{
		root: abs, facts: map[string]*FileFacts{}, dirs: map[string][]string{},
		existsCache: map[string]bool{}, tsconfigs: map[string]*tsConfig{}, gomods: map[string]*goMod{},
		diagnostics: map[string]bool{},
	}
	for i := range facts {
		f := &facts[i]
		r.facts[f.File] = f
		d := path.Dir(f.File)
		r.dirs[d] = append(r.dirs[d], f.File)
	}
	for d := range r.dirs {
		sort.Strings(r.dirs[d])
	}
	return r
}

// Diagnostics returns the manifest problems met so far, sorted.
func (r *ImportResolver) Diagnostics() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.diagnostics))
	for d := range r.diagnostics {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// diag records a diagnostic; the caller holds r.mu or is single-threaded.
func (r *ImportResolver) diag(strategy string, err error) {
	r.diagnostics[strategy+": "+err.Error()] = true
}

// exists reports whether rel (repo-relative) is a regular file.
func (r *ImportResolver) exists(rel string) bool {
	rel = path.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
		return false
	}
	if _, ok := r.facts[rel]; ok {
		return true
	}
	if v, ok := r.existsCache[rel]; ok {
		return v
	}
	st, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(rel)))
	v := err == nil && st.Mode().IsRegular()
	r.existsCache[rel] = v
	return v
}

func (r *ImportResolver) existsLocked(rel string) bool {
	return r.exists(rel)
}

// firstExisting returns the candidates that exist, in order, deduplicated.
func (r *ImportResolver) existing(cands []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		c = path.Clean(c)
		if !seen[c] && r.existsLocked(c) {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func (r *ImportResolver) strategies(lang string) []string {
	if def, ok := DefaultRegistry().langs[lang]; ok {
		if len(def.profile.ImportStrategies) > 0 {
			return def.profile.ImportStrategies
		}
		if def.profile.ImportResolution != "" {
			return []string{def.profile.ImportResolution}
		}
	}
	return nil
}

func has(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// definesName reports whether file defines name.
func (r *ImportResolver) definesName(file, name string) bool {
	f := r.facts[file]
	if f == nil {
		return false
	}
	for _, d := range f.Defs {
		if d.Name == name {
			return true
		}
	}
	return false
}

// Resolve resolves one import binding of file from.
func (r *ImportResolver) Resolve(from *FileFacts, im ImportFact) ImportTarget {
	return r.resolve(from, im, maxReExportDepth)
}

func (r *ImportResolver) resolve(from *FileFacts, im ImportFact, depth int) ImportTarget {
	strategies := r.strategies(from.Lang)
	fileDir := path.Dir(from.File)
	var files []string
	var ext *ExternalRef
	switch {
	case has(strategies, StrategyDottedPackage):
		files, ext = r.resolvePython(fileDir, im.Module)
	case has(strategies, StrategyRelativePath):
		files, ext = r.resolveJS(from, fileDir, im.Module, strategies)
	case has(strategies, StrategyGoModule):
		files, ext = r.resolveGo(fileDir, im.Module)
	case has(strategies, StrategyJVMPackageDir):
		files, ext = r.resolveJVM(im)
	case has(strategies, StrategyCInclude):
		files, ext = r.resolveCInclude(fileDir, im)
	case has(strategies, StrategyRustModule):
		return r.resolveRust(from, im)
	case has(strategies, StrategyShellSource):
		files = r.resolveShellSource(fileDir, im.Module)
	default:
		return ImportTarget{}
	}
	t := ImportTarget{Files: files, External: ext}
	if len(files) == 0 || im.Kind != ImportNamed || im.Source == "" {
		return t
	}
	// A named binding the target does not define is followed through
	// re-exports (js_barrel, py_init_reexport), or is a submodule.
	for _, f := range files {
		if r.definesName(f, im.Source) {
			t.defines = true
			return t
		}
	}
	if has(strategies, StrategyDottedPackage) {
		sep := "."
		if strings.HasSuffix(im.Module, ".") {
			sep = ""
		}
		if sub, _ := r.resolvePython(fileDir, im.Module+sep+im.Source); len(sub) > 0 {
			return ImportTarget{Files: sub, Namespace: true}
		}
	}
	if depth > 0 && (has(strategies, StrategyJSBarrel) || has(strategies, StrategyPyInitReexport)) {
		if via := r.followReExports(files, im.Source, depth, strategies); len(via) > 0 {
			return ImportTarget{Files: via, defines: true}
		}
	}
	return t
}

// followReExports follows re-exports of name from files: JavaScript and
// TypeScript `export ... from` (js_barrel) and Python package `__init__`
// imports (py_init_reexport), up to depth levels. It returns the files that
// define name.
func (r *ImportResolver) followReExports(files []string, name string, depth int, strategies []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range files {
		ff := r.facts[f]
		if ff == nil {
			continue
		}
		var next []ImportFact
		if has(strategies, StrategyJSBarrel) {
			for _, re := range ff.ReExports {
				switch {
				case re.All:
					next = append(next, ImportFact{Kind: ImportNamed, Name: name, Source: name, Module: re.Module})
				case re.Name == name:
					next = append(next, ImportFact{Kind: ImportNamed, Name: name, Source: re.Source, Module: re.Module})
				}
			}
		}
		if has(strategies, StrategyPyInitReexport) && path.Base(f) == "__init__.py" {
			for _, im := range ff.Imports {
				if im.Kind == ImportNamed && im.Name == name {
					next = append(next, im)
				}
			}
		}
		for _, im := range next {
			t := r.resolve(ff, im, depth-1)
			if !t.defines {
				continue
			}
			for _, tf := range t.Files {
				if !seen[tf] {
					seen[tf] = true
					out = append(out, tf)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// --- Python (dotted_package) ---

// resolvePython resolves "pkg.mod" / ".mod" against the importing file's
// directory and, for absolute modules, each ancestor directory up to the root
// (nearest first), which covers flat and src/ layouts.
func (r *ImportResolver) resolvePython(fileDir, module string) ([]string, *ExternalRef) {
	cands := func(base, rest string) []string {
		parts := strings.Split(rest, ".")
		joined := path.Join(append([]string{base}, parts...)...)
		return []string{joined + ".py", path.Join(joined, "__init__.py")}
	}
	if strings.HasPrefix(module, ".") {
		base, rest := fileDir, module[1:]
		for strings.HasPrefix(rest, ".") {
			rest = rest[1:]
			base = path.Dir(base)
		}
		if rest == "" {
			return r.existing([]string{path.Join(base, "__init__.py")}), nil
		}
		return r.existing(cands(base, rest)), nil
	}
	for dir := fileDir; ; dir = path.Dir(dir) {
		if found := r.existing(cands(dir, module)); len(found) > 0 {
			return found[:1], nil
		}
		if dir == "." || dir == "/" || dir == "" {
			break
		}
	}
	top := module
	if i := strings.IndexByte(top, '.'); i >= 0 {
		top = top[:i]
	}
	return nil, &ExternalRef{Ecosystem: "pypi", Package: top}
}

// --- JavaScript / TypeScript ---

var jsExtensions = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".d.ts"}

// jsFileCandidates lists the files a module path may name, TypeScript-style.
func jsFileCandidates(p string) []string {
	p = path.Clean(p)
	out := []string{p}
	stem := p
	for _, e := range []string{".js", ".jsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(p, e) {
			stem = strings.TrimSuffix(p, e) // ESM-style "./x.js" naming x.ts
		}
	}
	for _, e := range jsExtensions {
		out = append(out, stem+e)
	}
	for _, e := range jsExtensions {
		out = append(out, path.Join(p, "index"+e))
	}
	return out
}

func (r *ImportResolver) resolveJS(from *FileFacts, fileDir, module string, strategies []string) ([]string, *ExternalRef) {
	if strings.HasPrefix(module, "./") || strings.HasPrefix(module, "../") || module == "." || module == ".." {
		if found := r.existing(jsFileCandidates(path.Join(fileDir, module))); len(found) > 0 {
			return found[:1], nil
		}
		return nil, nil // a relative path is never external
	}
	if has(strategies, StrategyTSConfigPaths) {
		if cfg := r.nearestTSConfig(fileDir); cfg != nil {
			if found := r.resolveTSPaths(cfg, module); len(found) > 0 {
				return found[:1], nil
			}
		}
	}
	if has(strategies, StrategyPackageWorkspaces) {
		ws := r.loadWorkspaces()
		name, sub := npmPackageName(module), ""
		if len(module) > len(name) {
			sub = strings.TrimPrefix(module[len(name):], "/")
		}
		if wp, ok := ws[name]; ok {
			var cands []string
			if sub != "" {
				cands = append(cands, jsFileCandidates(path.Join(wp.dir, sub))...)
				cands = append(cands, jsFileCandidates(path.Join(wp.dir, "src", sub))...)
			} else {
				for _, e := range wp.entry {
					cands = append(cands, jsFileCandidates(e)...)
				}
			}
			if found := r.existing(cands); len(found) > 0 {
				return found[:1], nil
			}
		}
	}
	return nil, &ExternalRef{Ecosystem: "npm", Package: npmPackageName(module)}
}

// resolveTSPaths applies a tsconfig's paths aliases, then its baseUrl.
func (r *ImportResolver) resolveTSPaths(cfg *tsConfig, module string) []string {
	base := cfg.baseURL
	if base == "" {
		base = cfg.dir
	}
	for _, p := range cfg.paths {
		star := ""
		if i := strings.IndexByte(p.pattern, '*'); i >= 0 {
			prefix, suffix := p.pattern[:i], p.pattern[i+1:]
			if !strings.HasPrefix(module, prefix) || !strings.HasSuffix(module, suffix) || len(module) < len(prefix)+len(suffix) {
				continue
			}
			star = module[len(prefix) : len(module)-len(suffix)]
		} else if p.pattern != module {
			continue
		}
		for _, target := range p.targets {
			if found := r.existing(jsFileCandidates(path.Join(base, strings.Replace(target, "*", star, 1)))); len(found) > 0 {
				return found
			}
		}
	}
	if cfg.baseURL != "" {
		return r.existing(jsFileCandidates(path.Join(cfg.baseURL, module)))
	}
	return nil
}

// npmPackageName normalizes a bare specifier to its package: "@scope/name"
// or "name" (subpaths dropped; a "node:" prefix kept as the package).
func npmPackageName(module string) string {
	parts := strings.Split(module, "/")
	if strings.HasPrefix(module, "@") && len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// --- Go (go_module) ---

func (r *ImportResolver) resolveGo(fileDir, importPath string) ([]string, *ExternalRef) {
	if mod := r.nearestGoMod(fileDir); mod != nil {
		if importPath == mod.module || strings.HasPrefix(importPath, mod.module+"/") {
			dir := path.Join(mod.dir, strings.TrimPrefix(strings.TrimPrefix(importPath, mod.module), "/"))
			return r.goFilesIn(dir), nil
		}
		for _, req := range mod.requires {
			if importPath == req || strings.HasPrefix(importPath, req+"/") {
				return nil, &ExternalRef{Ecosystem: "go", Package: req}
			}
		}
	}
	return nil, &ExternalRef{Ecosystem: "go", Package: goModulePath(importPath)}
}

// goFilesIn returns the parsed non-test Go files of dir.
func (r *ImportResolver) goFilesIn(dir string) []string {
	var out []string
	for _, f := range r.dirs[path.Clean(dir)] {
		if strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
			out = append(out, f)
		}
	}
	return out
}

// goModulePath normalizes an import path with no go.mod requirement: the
// standard library keeps the path; well-known hosts keep host/owner/repo.
func goModulePath(p string) string {
	parts := strings.Split(p, "/")
	if !strings.Contains(parts[0], ".") {
		return p
	}
	switch parts[0] {
	case "github.com", "gitlab.com", "bitbucket.org", "codeberg.org":
		if len(parts) >= 3 {
			return strings.Join(parts[:3], "/")
		}
	}
	return p
}

// --- Java / Kotlin (jvm_package_dir) ---

// resolveJVM maps a package path onto every source directory ending in it.
// For a named import the module is the package; for a static import the
// module's last segment is a class, whose file is also tried.
func (r *ImportResolver) resolveJVM(im ImportFact) ([]string, *ExternalRef) {
	module := im.Module
	if module == "" {
		return nil, nil
	}
	rel := strings.ReplaceAll(module, ".", "/")
	var out []string
	add := func(files []string) {
		for _, f := range files {
			if strings.HasSuffix(f, ".java") || strings.HasSuffix(f, ".kt") || strings.HasSuffix(f, ".kts") {
				out = append(out, f)
			}
		}
	}
	for _, dir := range r.dirsEndingWith(rel) {
		add(r.dirs[dir])
	}
	if len(out) == 0 {
		// Static import or nested class: module = package.Class.
		pkg, class := splitQualified(module)
		for _, dir := range r.dirsEndingWith(strings.ReplaceAll(pkg, ".", "/")) {
			for _, f := range r.dirs[dir] {
				base := path.Base(f)
				if base == class+".java" || base == class+".kt" {
					out = append(out, f)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, &ExternalRef{Ecosystem: "maven", Package: module}
	}
	sort.Strings(out)
	return out, nil
}

// dirsEndingWith returns the parsed directories equal to or ending in suffix.
func (r *ImportResolver) dirsEndingWith(suffix string) []string {
	var out []string
	for d := range r.dirs {
		if d == suffix || strings.HasSuffix(d, "/"+suffix) {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// --- C / C++ (c_include) ---

var cImplExtensions = []string{".c", ".cc", ".cpp", ".cxx"}

// resolveCInclude resolves quoted includes against the including file's
// directory, the compile-database include directories, then the repository
// root; angle-bracket includes against the compile-database directories only
// (REQ-407–REQ-409). A found header also yields its same-stem implementation
// files, where its declarations are defined.
func (r *ImportResolver) resolveCInclude(fileDir string, im ImportFact) ([]string, *ExternalRef) {
	header := path.Clean(im.Module)
	var bases []string
	if !im.System {
		bases = append(bases, fileDir)
	}
	bases = append(bases, r.includeDirs()...)
	if !im.System {
		bases = append(bases, ".")
	}
	for _, b := range bases {
		cand := path.Join(b, header)
		if found := r.existing([]string{cand}); len(found) > 0 {
			stem := strings.TrimSuffix(cand, path.Ext(cand))
			var impl []string
			for _, e := range cImplExtensions {
				impl = append(impl, stem+e)
			}
			implFiles := r.existing(impl)
			if len(implFiles) == 0 {
				implFiles = r.implementationElsewhere(path.Base(stem))
			}
			files := append(found, implFiles...)
			sort.Strings(files)
			return files, nil
		}
	}
	return nil, &ExternalRef{Ecosystem: "c", Package: header}
}

// resolveShellSource resolves the literal path of a Bash `source FILE` or
// `. FILE` against the sourcing file's directory, then the repository root
// (design 3.11). A path that names no repository file, an absolute path
// included, stays unresolved and adds no external node: a sourced file is not
// a package.
func (r *ImportResolver) resolveShellSource(fileDir, module string) []string {
	if module == "" || path.IsAbs(module) {
		return nil
	}
	for _, base := range []string{fileDir, "."} {
		if found := r.existing([]string{path.Join(base, module)}); len(found) > 0 {
			return found
		}
	}
	return nil
}

// implementationElsewhere returns the one parsed implementation file named
// stem.{c,cc,cpp,cxx} in any directory (include/util.h ↔ src/util.c), or nil
// when there is none or more than one.
func (r *ImportResolver) implementationElsewhere(stem string) []string {
	var found []string
	for f := range r.facts {
		base := path.Base(f)
		for _, e := range cImplExtensions {
			if base == stem+e {
				found = append(found, f)
			}
		}
	}
	if len(found) != 1 {
		return nil
	}
	return found
}

// includeDirs returns the compile-database include directories, read once.
func (r *ImportResolver) includeDirs() []string {
	r.compileOnce.Do(func() {
		dirs := compileDatabaseIncludeDirs(r.root, func(err error) {
			r.mu.Lock()
			r.diag("c_include", err)
			r.mu.Unlock()
		})
		r.compileDirs = dirs
	})
	return r.compileDirs
}

// --- Rust (rust_module) ---

// resolveRust resolves `mod x;`, `use crate::a::b`, `use self::`/`super::`
// paths to module files; other paths are external crates.
func (r *ImportResolver) resolveRust(from *FileFacts, im ImportFact) ImportTarget {
	module := im.Module
	full := module
	if im.Kind == ImportNamed && im.Source != "" {
		if full != "" {
			full += "::"
		}
		full += im.Source
	}
	if im.Kind == ImportNamespace && strings.HasPrefix(module, "mod:") {
		name := strings.TrimPrefix(module, "mod:")
		return ImportTarget{Files: r.existing(rustModuleFiles(rustModuleDir(from.File), name))}
	}
	segs := strings.Split(full, "::")
	if len(segs) == 0 || segs[0] == "" {
		return ImportTarget{}
	}
	var dir string
	switch segs[0] {
	case "crate":
		dir = r.rustCrateSrc(path.Dir(from.File))
		segs = segs[1:]
	case "self":
		dir = rustModuleDir(from.File)
		segs = segs[1:]
	case "super":
		dir = path.Dir(rustModuleDir(from.File))
		segs = segs[1:]
	default:
		return ImportTarget{External: &ExternalRef{Ecosystem: "cargo", Package: segs[0]}}
	}
	// Longest module path first: a::b::c as a module, else a::b holding c.
	for n := len(segs); n >= 1; n-- {
		modDir := path.Join(append([]string{dir}, segs[:n-1]...)...)
		if files := r.existing(rustModuleFiles(modDir, segs[n-1])); len(files) > 0 {
			return ImportTarget{Files: files, Namespace: n == len(segs) && im.Kind == ImportNamed}
		}
	}
	if files := r.existing([]string{path.Join(dir, "lib.rs"), path.Join(dir, "main.rs")}); len(files) > 0 && len(segs) <= 1 {
		return ImportTarget{Files: files[:1]}
	}
	return ImportTarget{}
}

func rustModuleFiles(dir, name string) []string {
	return []string{path.Join(dir, name+".rs"), path.Join(dir, name, "mod.rs")}
}

// rustModuleDir is the directory child modules of file live in.
func rustModuleDir(file string) string {
	dir, base := path.Dir(file), path.Base(file)
	switch base {
	case "lib.rs", "main.rs", "mod.rs":
		return dir
	}
	return path.Join(dir, strings.TrimSuffix(base, ".rs"))
}

// rustCrateSrc finds the crate root directory: the nearest ancestor with a
// Cargo.toml, plus "src"; else the nearest ancestor holding lib.rs/main.rs.
func (r *ImportResolver) rustCrateSrc(dir string) string {
	for d := dir; ; d = path.Dir(d) {
		if len(r.existing([]string{path.Join(d, "Cargo.toml")})) > 0 {
			return path.Join(d, "src")
		}
		if len(r.existing([]string{path.Join(d, "lib.rs"), path.Join(d, "main.rs")})) > 0 {
			return d
		}
		if d == "." || d == "" || d == "/" {
			return dir
		}
	}
}

// ManifestDiagnostics loads every root-level manifest import resolution
// consults (tsconfig/jsconfig, package.json workspaces, go.mod, and
// compile_commands.json databases) and returns the problems found, sorted.
// `pyra doctor` reports them.
func ManifestDiagnostics(root string) []string {
	r := NewImportResolver(root, nil)
	r.nearestTSConfig(".")
	r.loadWorkspaces()
	r.nearestGoMod(".")
	r.includeDirs()
	return r.Diagnostics()
}

// String renders a target for diagnostics and tests.
func (t ImportTarget) String() string {
	if t.External != nil {
		return t.External.ID()
	}
	return fmt.Sprintf("%v", t.Files)
}
