package codeintel

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

//go:embed registry
var registryFS embed.FS

// ErrUnsupportedLanguage is returned when a file's language has no provisioned
// grammar/query set. Callers doing directory walks skip such files; single-file
// operations surface it.
var ErrUnsupportedLanguage = errors.New("unsupported language")

// Profile parameterizes extraction per language (ported from grove manifests).
type Profile struct {
	FunctionKinds    []string    `json:"function_kinds"`
	Containers       []NameField `json:"-"`
	IdentifierKinds  []string    `json:"identifier_kinds"`
	ImportResolution string      `json:"import_resolution"`
	// ImportStrategies lists, in order, the import-resolution strategies the
	// graph resolver applies (OKF-N3GWW3KZRC56 Requirement 4). Empty means
	// ImportResolution alone.
	ImportStrategies []string `json:"-"`
	// Receivers are (node kind, field) pairs that locate the receiver of a
	// member reference: the reference's name node sits under a node of that
	// kind, and the field (or "@0", the first named child) is the receiver.
	Receivers []NameField `json:"-"`
	// SelfNames are the implicit-receiver keywords (self, this).
	SelfNames []string `json:"-"`
	// ImplicitThis reports that a bare call inside a method may reach a
	// method of the enclosing type (Java, Kotlin, C++).
	ImplicitThis bool `json:"-"`
	// MethodReceivers reports that the language has methods called through a
	// receiver, so a full-coverage registry entry needs types.scm (REQ-502).
	MethodReceivers bool `json:"-"`
	// Loops are the loop statement node kinds, and LoopCallbacks the method
	// names whose function argument runs once per element (forEach, map,
	// each), used by the performance detectors (OKF-GZQ0FA2VP32F REQ-101).
	Loops         []string `json:"-"`
	LoopCallbacks []string `json:"-"`
}

// NameField is a (node kind, name field) pair used to find container nodes.
type NameField struct {
	Kind  string
	Field string
}

// rawProfile matches grove's on-disk profile JSON where containers are
// [ [kind, field], ... ] pairs.
type rawProfile struct {
	FunctionKinds    []string   `json:"function_kinds"`
	Containers       [][]string `json:"containers"`
	IdentifierKinds  []string   `json:"identifier_kinds"`
	ImportResolution string     `json:"import_resolution"`
	ImportStrategies []string   `json:"import_strategies"`
	Receivers        [][]string `json:"receivers"`
	SelfNames        []string   `json:"self_names"`
	MethodReceivers  bool       `json:"method_receivers"`
	ImplicitThis     bool       `json:"implicit_this"`
	Loops            []string   `json:"loops"`
	LoopCallbacks    []string   `json:"loop_callbacks"`
}

// Language bundles everything needed to operate on one language.
type Language struct {
	Name    string
	Grammar *gts.Language
	Tags    string
	Locals  string // may be empty
	Imports string // may be empty
	Types   string // may be empty: receiver-type bindings (types.scm)
	Profile Profile
}

// langDef holds a language's embedded assets (queries are text; grammar is
// resolved lazily from gotreesitter to keep versions consistent).
type langDef struct {
	name    string
	tags    string
	locals  string
	imports string
	types   string
	profile Profile
	grammar func() *gts.Language
}

// Registry resolves files to their language bundle. It is built once from the
// embedded assets and is safe for concurrent use.
type Registry struct {
	langs map[string]*langDef // keyed by canonical language name
}

var (
	defaultRegistry *Registry
	defaultOnce     sync.Once
)

// DefaultRegistry returns the process-wide registry built from embedded assets.
func DefaultRegistry() *Registry {
	defaultOnce.Do(func() {
		reg, err := loadRegistry()
		if err != nil {
			// Embedded assets are compiled in; a failure is a programming error.
			panic(fmt.Sprintf("codeintel: loading embedded registry: %v", err))
		}
		defaultRegistry = reg
	})
	return defaultRegistry
}

// grammarLoaders maps canonical language names to gotreesitter grammar loaders.
// Only languages with both an embedded query set and a grammar loader here are
// supported. Adding a language means vendoring its assets and adding a loader.
var grammarLoaders = map[string]func() *gts.Language{
	"go":         grammars.GoLanguage,
	"python":     grammars.PythonLanguage,
	"javascript": grammars.JavascriptLanguage,
	"typescript": grammars.TypescriptLanguage,
	"tsx":        grammars.TsxLanguage,
	"java":       grammars.JavaLanguage,
	"rust":       grammars.RustLanguage,
	"c":          grammars.CLanguage,
	"cpp":        grammars.CppLanguage,
	"kotlin":     grammars.KotlinLanguage,
	"bash":       grammars.BashLanguage,
}

func loadRegistry() (*Registry, error) {
	r := &Registry{langs: map[string]*langDef{}}
	entries, err := registryFS.ReadDir("registry")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		loader, ok := grammarLoaders[name]
		if !ok {
			// Assets present but no grammar loader wired: skip rather than fail.
			continue
		}
		def, err := loadLangDef(name)
		if err != nil {
			return nil, fmt.Errorf("language %s: %w", name, err)
		}
		def.grammar = loader
		r.langs[name] = def
	}
	if len(r.langs) == 0 {
		return nil, errors.New("no languages loaded")
	}
	return r, nil
}

func loadLangDef(name string) (*langDef, error) {
	base := "registry/" + name
	tags, err := readAsset(base + "/tags.scm")
	if err != nil {
		return nil, fmt.Errorf("tags.scm required: %w", err)
	}
	locals, _ := readOptional(base + "/locals.scm")
	imports, _ := readOptional(base + "/imports.scm")
	types, _ := readOptional(base + "/types.scm")
	profBytes, err := readAsset(base + "/profile.json")
	if err != nil {
		return nil, fmt.Errorf("profile.json required: %w", err)
	}
	var raw rawProfile
	if err := json.Unmarshal([]byte(profBytes), &raw); err != nil {
		return nil, fmt.Errorf("profile.json: %w", err)
	}
	prof := Profile{
		FunctionKinds:    raw.FunctionKinds,
		IdentifierKinds:  raw.IdentifierKinds,
		ImportResolution: raw.ImportResolution,
		ImportStrategies: raw.ImportStrategies,
		SelfNames:        raw.SelfNames,
		MethodReceivers:  raw.MethodReceivers,
		ImplicitThis:     raw.ImplicitThis,
		Loops:            raw.Loops,
		LoopCallbacks:    raw.LoopCallbacks,
	}
	for _, pair := range raw.Containers {
		if len(pair) == 2 {
			prof.Containers = append(prof.Containers, NameField{Kind: pair[0], Field: pair[1]})
		}
	}
	for _, pair := range raw.Receivers {
		if len(pair) == 2 {
			prof.Receivers = append(prof.Receivers, NameField{Kind: pair[0], Field: pair[1]})
		}
	}
	return &langDef{name: name, tags: tags, locals: locals, imports: imports, types: types, profile: prof}, nil
}

func readAsset(path string) (string, error) {
	b, err := registryFS.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func readOptional(path string) (string, error) {
	b, err := registryFS.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return string(b), nil
}

// ForFile resolves a file path to its language bundle. It uses gotreesitter's
// filename detection to pick the grammar (keeping grammar and query versions
// consistent), then looks up the embedded queries/profile by language name.
// Returns ErrUnsupportedLanguage when the language is not provisioned.
func (r *Registry) ForFile(path string) (*Language, error) {
	return r.ForSource(path, nil)
}

// ForSource is ForFile with the file's content available. A ".h" header is
// claimed by both C and C++; it is C unless its content carries a C++-only
// construct (see isCppHeader), so the choice is a deterministic function of
// the file rather than of grammar registration order. Bash is exactly the
// files that design 3.11 names (see bashFile), not every name gotreesitter
// maps to it.
func (r *Registry) ForSource(path string, src []byte) (*Language, error) {
	name := ""
	switch {
	case strings.EqualFold(filepath.Ext(path), ".h"):
		name = "c"
		if src != nil && isCppHeader(src) {
			name = "cpp"
		}
	case bashFile(path, src):
		name = "bash"
	default:
		entry := grammars.DetectLanguage(filepath.Base(path))
		if entry == nil || entry.Name == "bash" {
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedLanguage, filepath.Ext(path))
		}
		name = entry.Name
	}
	def, ok := r.langs[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedLanguage, name)
	}
	return def.resolve(), nil
}

// bashFile reports whether a file is Bash (OKF-GRGF6NN9NVWE REQ-1201, design
// 3.11): its extension is .sh or .bash, or it has no extension and its first
// line runs /bin/sh, /bin/bash, or `/usr/bin/env bash`. Other names that
// gotreesitter maps to Bash (gradlew, .zshrc, .ksh, profile) are not Bash
// here unless their first line says so.
func bashFile(path string, src []byte) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".sh", ".bash":
		return true
	case "":
		return src != nil && shellShebang(src)
	}
	return false
}

// shellShebang reports whether src begins with `#!/bin/sh`, `#!/bin/bash`, or
// `#!/usr/bin/env bash`, with any arguments after the interpreter.
func shellShebang(src []byte) bool {
	line := src
	if i := bytes.IndexByte(src, '\n'); i >= 0 {
		line = src[:i]
	}
	rest, ok := strings.CutPrefix(strings.TrimSuffix(string(line), "\r"), "#!")
	if !ok {
		return false
	}
	f := strings.Fields(rest)
	switch {
	case len(f) >= 1 && (f[0] == "/bin/sh" || f[0] == "/bin/bash"):
		return true
	case len(f) >= 2 && f[0] == "/usr/bin/env" && f[1] == "bash":
		return true
	}
	return false
}

// headBytes is how much of an extensionless file is read to find its shebang
// line.
const headBytes = 256

// needsHead reports whether path's language depends on its first line: it
// has no extension, so only a shebang can make it Bash.
func needsHead(path string) bool { return filepath.Ext(path) == "" }

// readHead returns up to the first headBytes bytes of the file at path.
func readHead(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, headBytes)
	n, _ := io.ReadFull(f, buf)
	return buf[:n]
}

// cppHeaderMarkers are tokens that occur in C++ headers but not in C.
var cppHeaderMarkers = []string{"class ", "namespace ", "template<", "template <", "public:", "private:", "protected:", "std::", "#include <iostream>", "virtual "}

func isCppHeader(src []byte) bool {
	s := string(src)
	for _, m := range cppHeaderMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// Language coverage tiers (OKF-N3GWW3KZRC56 REQ-504).
const (
	// TierFull: tags, imports, a code-health metrics profile, and a
	// receiver-type query when the language has method receivers.
	TierFull = "full"
	// TierPartial: tags and a profile, missing imports, metrics, or types.
	TierPartial = "partial"
	// TierUnparsed: no registry entry; files reach git intelligence only.
	TierUnparsed = "unparsed"
)

// CoverageTier reports how completely the registry covers lang.
func (r *Registry) CoverageTier(lang string) string {
	d, ok := r.langs[lang]
	if !ok {
		return TierUnparsed
	}
	_, metrics := metricsProfiles[lang]
	hasTypes := !d.profile.MethodReceivers || strings.TrimSpace(d.types) != ""
	if strings.TrimSpace(d.imports) != "" && metrics && hasTypes {
		return TierFull
	}
	return TierPartial
}

// CoverageTier reports the default registry's coverage tier for lang.
func CoverageTier(lang string) string { return DefaultRegistry().CoverageTier(lang) }

func (d *langDef) resolve() *Language {
	return &Language{
		Name:    d.name,
		Grammar: d.grammar(),
		Tags:    d.tags,
		Locals:  d.locals,
		Imports: d.imports,
		Types:   d.types,
		Profile: d.profile,
	}
}

// SupportedLanguages returns the sorted names of provisioned languages.
func (r *Registry) SupportedLanguages() []string {
	names := make([]string, 0, len(r.langs))
	for n := range r.langs {
		names = append(names, n)
	}
	// simple insertion sort to avoid importing sort for a tiny slice
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j-1] > names[j]; j-- {
			names[j-1], names[j] = names[j], names[j-1]
		}
	}
	return names
}

// isGeneratedDecl reports TypeScript declaration files excluded from directory
// walks (matching grove's is_generated_decl).
func isGeneratedDecl(path string) bool {
	for _, suf := range []string{".d.ts", ".d.cts", ".d.mts"} {
		if strings.HasSuffix(path, suf) {
			return true
		}
	}
	return false
}
