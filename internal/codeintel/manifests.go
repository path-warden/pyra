package codeintel

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// This file reads the build manifests import resolution consults
// (OKF-N3GWW3KZRC56 Requirement 4). Every reader is read-only, offline, and
// deterministic; a manifest that cannot be read or parsed yields a diagnostic
// and the strategy that needs it is skipped.

// tsConfig is the subset of tsconfig.json / jsconfig.json used for aliases.
type tsConfig struct {
	dir     string // repo-relative directory of the config
	baseURL string // repo-relative, "" when unset
	paths   []tsPath
}

type tsPath struct {
	pattern string
	targets []string
}

type rawTSConfig struct {
	Extends         string `json:"extends"`
	CompilerOptions struct {
		BaseURL string              `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

// stripJSONC removes // and /* */ comments and trailing commas outside
// strings, so tsconfig-style JSON parses with encoding/json.
func stripJSONC(b []byte) []byte {
	var out bytes.Buffer
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
		case c == ',':
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
			out.WriteByte(c)
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes()
}

// readTSConfig parses the config at rel (repo-relative), following relative
// `extends` up to depth levels for fields the child leaves unset.
func (r *ImportResolver) readTSConfig(rel string, depth int) (*tsConfig, error) {
	b, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	var raw rawTSConfig
	if err := json.Unmarshal(stripJSONC(b), &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	dir := path.Dir(rel)
	cfg := &tsConfig{dir: dir}
	if raw.CompilerOptions.BaseURL != "" {
		cfg.baseURL = path.Clean(path.Join(dir, raw.CompilerOptions.BaseURL))
	}
	patterns := make([]string, 0, len(raw.CompilerOptions.Paths))
	for p := range raw.CompilerOptions.Paths {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)
	for _, p := range patterns {
		cfg.paths = append(cfg.paths, tsPath{pattern: p, targets: raw.CompilerOptions.Paths[p]})
	}
	if ext := raw.Extends; depth > 0 && strings.HasPrefix(ext, ".") {
		if !strings.HasSuffix(ext, ".json") {
			ext += ".json"
		}
		if parent, err := r.readTSConfig(path.Clean(path.Join(dir, ext)), depth-1); err == nil {
			if cfg.baseURL == "" {
				cfg.baseURL = parent.baseURL
			}
			if len(cfg.paths) == 0 {
				cfg.paths, cfg.dir = parent.paths, parent.dir
			}
		}
	}
	// Longest literal prefix first, as TypeScript matches.
	sort.SliceStable(cfg.paths, func(i, j int) bool {
		pi, pj := strings.Index(cfg.paths[i].pattern+"*", "*"), strings.Index(cfg.paths[j].pattern+"*", "*")
		return pi > pj
	})
	return cfg, nil
}

// nearestTSConfig returns the tsconfig.json or jsconfig.json nearest to dir
// (repo-relative), walking up to the repository root. nil when there is none.
func (r *ImportResolver) nearestTSConfig(dir string) *tsConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nearestTSConfigLocked(dir)
}

func (r *ImportResolver) nearestTSConfigLocked(dir string) *tsConfig {
	if cfg, ok := r.tsconfigs[dir]; ok {
		return cfg
	}
	var cfg *tsConfig
	for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
		rel := path.Join(dir, name)
		if !r.exists(rel) {
			continue
		}
		c, err := r.readTSConfig(rel, 5)
		if err != nil {
			r.diag("tsconfig_paths", err)
			continue
		}
		cfg = c
		break
	}
	if cfg == nil && dir != "." && dir != "" {
		cfg = r.nearestTSConfigLocked(path.Dir(dir))
	}
	r.tsconfigs[dir] = cfg
	return cfg
}

// workspacePackage is one package.json workspace member.
type workspacePackage struct {
	name  string
	dir   string // repo-relative
	entry []string
}

// loadWorkspaces reads the root package.json `workspaces` (array or
// {packages}) and pnpm-workspace.yaml `packages`, once.
func (r *ImportResolver) loadWorkspaces() map[string]workspacePackage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.workspaces != nil {
		return r.workspaces
	}
	r.workspaces = map[string]workspacePackage{}
	var globs []string
	if b, err := os.ReadFile(filepath.Join(r.root, "package.json")); err == nil {
		var raw struct {
			Workspaces json.RawMessage `json:"workspaces"`
		}
		if err := json.Unmarshal(b, &raw); err != nil {
			r.diag("package_workspaces", fmt.Errorf("package.json: %w", err))
		} else if len(raw.Workspaces) > 0 {
			var list []string
			if json.Unmarshal(raw.Workspaces, &list) != nil {
				var obj struct {
					Packages []string `json:"packages"`
				}
				if err := json.Unmarshal(raw.Workspaces, &obj); err != nil {
					r.diag("package_workspaces", fmt.Errorf("package.json workspaces: %w", err))
				}
				list = obj.Packages
			}
			globs = append(globs, list...)
		}
	}
	if b, err := os.ReadFile(filepath.Join(r.root, "pnpm-workspace.yaml")); err == nil {
		var raw struct {
			Packages []string `yaml:"packages"`
		}
		if err := yaml.Unmarshal(b, &raw); err != nil {
			r.diag("package_workspaces", fmt.Errorf("pnpm-workspace.yaml: %w", err))
		}
		globs = append(globs, raw.Packages...)
	}
	var excluded []string
	dirs := map[string]bool{}
	for _, g := range globs {
		g = strings.TrimSuffix(strings.ReplaceAll(filepath.ToSlash(g), "**", "*"), "/")
		if strings.HasPrefix(g, "!") {
			excluded = append(excluded, strings.TrimPrefix(g, "!"))
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(r.root, filepath.FromSlash(g)))
		for _, m := range matches {
			if rel, err := filepath.Rel(r.root, m); err == nil && !strings.HasPrefix(rel, "..") {
				dirs[filepath.ToSlash(rel)] = true
			}
		}
	}
	sorted := make([]string, 0, len(dirs))
	for d := range dirs {
		skip := false
		for _, ex := range excluded {
			if ok, _ := path.Match(ex, d); ok {
				skip = true
			}
		}
		if !skip {
			sorted = append(sorted, d)
		}
	}
	sort.Strings(sorted)
	for _, d := range sorted {
		b, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(d), "package.json"))
		if err != nil {
			continue
		}
		var pkg struct {
			Name   string `json:"name"`
			Source string `json:"source"`
			Module string `json:"module"`
			Main   string `json:"main"`
			Types  string `json:"types"`
		}
		if err := json.Unmarshal(b, &pkg); err != nil {
			r.diag("package_workspaces", fmt.Errorf("%s/package.json: %w", d, err))
			continue
		}
		if pkg.Name == "" {
			continue
		}
		if _, dup := r.workspaces[pkg.Name]; dup {
			continue // first in sorted order wins
		}
		wp := workspacePackage{name: pkg.Name, dir: d}
		for _, e := range []string{pkg.Source, pkg.Module, pkg.Main, pkg.Types} {
			if e != "" {
				wp.entry = append(wp.entry, path.Clean(path.Join(d, e)))
			}
		}
		for _, e := range []string{"src/index", "index"} {
			wp.entry = append(wp.entry, path.Join(d, e))
		}
		r.workspaces[pkg.Name] = wp
	}
	return r.workspaces
}

// goMod is a parsed go.mod.
type goMod struct {
	dir      string // repo-relative
	module   string
	requires []string // sorted longest first
}

// nearestGoMod returns the go.mod nearest to dir, walking up to the root.
func (r *ImportResolver) nearestGoMod(dir string) *goMod {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nearestGoModLocked(dir)
}

func (r *ImportResolver) nearestGoModLocked(dir string) *goMod {
	if m, ok := r.gomods[dir]; ok {
		return m
	}
	var mod *goMod
	rel := path.Join(dir, "go.mod")
	if r.exists(rel) {
		m, err := readGoMod(filepath.Join(r.root, filepath.FromSlash(rel)))
		if err != nil {
			r.diag("go_module", fmt.Errorf("%s: %w", rel, err))
		} else {
			m.dir = dir
			mod = m
		}
	}
	if mod == nil && dir != "." && dir != "" {
		mod = r.nearestGoModLocked(path.Dir(dir))
	}
	r.gomods[dir] = mod
	return mod
}

// readGoMod reads the module path and required module paths from a go.mod.
func readGoMod(p string) (*goMod, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	m := &goMod{}
	inRequire := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
		case inRequire && fields[0] == ")":
			inRequire = false
		case inRequire:
			m.requires = append(m.requires, strings.Trim(fields[0], `"`))
		case fields[0] == "module" && len(fields) >= 2:
			m.module = strings.Trim(fields[1], `"`)
		case fields[0] == "require" && len(fields) >= 2 && fields[1] == "(":
			inRequire = true
		case fields[0] == "require" && len(fields) >= 2:
			m.requires = append(m.requires, strings.Trim(fields[1], `"`))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if m.module == "" {
		return nil, fmt.Errorf("no module directive")
	}
	sort.SliceStable(m.requires, func(i, j int) bool {
		if len(m.requires[i]) != len(m.requires[j]) {
			return len(m.requires[i]) > len(m.requires[j])
		}
		return m.requires[i] < m.requires[j]
	})
	return m, nil
}

// compileDatabaseIncludeDirs reads compile_commands.json at the repository
// root and in each top-level subdirectory, in sorted path order, and returns
// the in-repository -I / -iquote / -isystem directories (repo-relative),
// de-duplicated in first-seen order (REQ-409). Unreadable or malformed
// databases are reported through diag and skipped.
func compileDatabaseIncludeDirs(root string, diag func(error)) []string {
	var dbs []string
	if _, err := os.Stat(filepath.Join(root, "compile_commands.json")); err == nil {
		dbs = append(dbs, "compile_commands.json")
	}
	entries, _ := os.ReadDir(root)
	var subs []string
	for _, e := range entries {
		if e.IsDir() && !isAlwaysExcludedDir(e.Name()) && !statepath.IsStateDir(root, filepath.Join(root, e.Name())) {
			if _, err := os.Stat(filepath.Join(root, e.Name(), "compile_commands.json")); err == nil {
				subs = append(subs, e.Name()+"/compile_commands.json")
			}
		}
	}
	sort.Strings(subs)
	dbs = append(dbs, subs...)

	seen := map[string]bool{}
	var out []string
	for _, db := range dbs {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(db)))
		if err != nil {
			diag(fmt.Errorf("%s: %w", db, err))
			continue
		}
		var cmds []struct {
			Directory string   `json:"directory"`
			Arguments []string `json:"arguments"`
			Command   string   `json:"command"`
		}
		if err := json.Unmarshal(b, &cmds); err != nil {
			diag(fmt.Errorf("%s: %w", db, err))
			continue
		}
		for _, c := range cmds {
			args := c.Arguments
			if len(args) == 0 {
				args = splitCommand(c.Command)
			}
			base := c.Directory
			if base == "" {
				base = filepath.Join(root, filepath.Dir(filepath.FromSlash(db)))
			} else if !filepath.IsAbs(base) {
				base = filepath.Join(root, filepath.Dir(filepath.FromSlash(db)), base)
			}
			for _, d := range includeFlagDirs(args) {
				if !filepath.IsAbs(d) {
					d = filepath.Join(base, d)
				}
				rel, ok := relWithin(root, d)
				if !ok || seen[rel] {
					continue
				}
				seen[rel] = true
				out = append(out, rel)
			}
		}
	}
	return out
}

// includeFlagDirs extracts -I, -iquote, and -isystem directories, joined
// ("-Idir") or separate ("-I dir").
func includeFlagDirs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, flag := range []string{"-iquote", "-isystem", "-I"} {
			if a == flag {
				if i+1 < len(args) {
					out = append(out, args[i+1])
					i++
				}
				break
			}
			if strings.HasPrefix(a, flag) {
				out = append(out, strings.TrimPrefix(a, flag))
				break
			}
		}
	}
	return out
}

// splitCommand splits a shell command line into words, honoring single and
// double quotes and backslash escapes.
func splitCommand(cmd string) []string {
	var out []string
	var cur strings.Builder
	inWord := false
	var quote byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == '\\' && i+1 < len(cmd):
			i++
			cur.WriteByte(cmd[i])
			inWord = true
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
}

// relWithin returns p relative to root (slash-separated) when p lies inside
// root. Symlinks are resolved on both sides so /var and /private/var agree.
func relWithin(root, p string) (string, bool) {
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
