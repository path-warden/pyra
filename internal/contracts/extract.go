package contracts

import (
	"context"
	"embed"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

//go:embed queries
var queryFS embed.FS

// query returns the embedded query queries/<lang>/<name>.scm ("" if absent).
func query(lang, name string) string {
	b, err := queryFS.ReadFile("queries/" + lang + "/" + name + ".scm")
	if err != nil {
		return ""
	}
	return string(b)
}

// Extractor extracts contracts from one member's files.
type Extractor interface {
	// Name identifies the extractor in diagnostics.
	Name() string
	// Extract returns the contracts found in files (member-relative paths).
	Extract(repo string, ops *codeintel.Ops, files []string) ([]Contract, error)
}

// Extractors returns the built-in extractors in a fixed order.
func Extractors() []Extractor {
	return []Extractor{openAPIExtractor{}, sourceExtractor{}, djangoExtractor{}}
}

// Result is one member's extraction.
type Result struct {
	Contracts    []Contract   `json:"contracts"`
	Packages     []Package    `json:"packages,omitempty"`
	Dependencies []Dependency `json:"dependencies,omitempty"`
	Diagnostics  []string     `json:"diagnostics,omitempty"`
}

// ExtractMember walks the member rooted at root (gitignore-aware) and runs
// every extractor. Contracts are deduplicated and sorted. An extractor error
// becomes a diagnostic; the others still run.
func ExtractMember(ctx context.Context, repo, root string) (Result, error) {
	ops := codeintel.NewOps(nil, root)
	var files []string
	err := ops.WalkFiles(ctx, "", func(_, rel string) error {
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	sort.Strings(files)
	var res Result
	for _, ex := range Extractors() {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		cs, err := ex.Extract(repo, ops, files)
		if err != nil {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("%s: %v", ex.Name(), err))
			continue
		}
		res.Contracts = append(res.Contracts, cs...)
	}
	pkgs, deps, diags := readPackages(repo, ops, files)
	res.Packages, res.Dependencies = pkgs, deps
	res.Diagnostics = append(res.Diagnostics, diags...)
	res.Contracts = dedupe(res.Contracts)
	if res.Contracts == nil {
		res.Contracts = []Contract{}
	}
	sort.Strings(res.Diagnostics)
	return res, nil
}

// fileCtx is one parsed source file with its literal bindings.
type fileCtx struct {
	repo string
	pf   *codeintel.ParsedFile
	ev   *evaluator
	src  string
	ops  *codeintel.Ops
}

func (f *fileCtx) provider(line int, framework, method, p string, prefixUnknown bool) Contract {
	c := newContract(RoleProvider, f.repo, f.pf.Path(), line, framework, method, p)
	c.PrefixUnknown = prefixUnknown
	return c
}

// consumer builds a consumer from an evaluated URL and method. method "" with
// computed=true records computed_method.
func (f *fileCtx) consumer(line int, framework, method string, computed bool, url value) Contract {
	c := Contract{Role: RoleConsumer, Repo: f.repo, File: f.pf.Path(), Line: line, Framework: framework}
	switch {
	case computed:
		c.Unmatched = UnmatchedComputedMethod
	case !url.ok:
		c.Unmatched = UnmatchedDynamicURL
	}
	c.Method = normalizeMethod(method)
	p, reason := urlPath(url.text)
	if c.Unmatched == "" && reason != "" {
		c.Unmatched = reason
	}
	if c.Unmatched == "" {
		c.Path = NormalizePath(p)
		c.ID = "http::" + c.Method + "::" + c.Path
	} else {
		c.Detail = strings.ReplaceAll(url.text, hole, "…")
		c.ID = "http::" + c.Method + "::?"
	}
	return c
}

// matches runs the named embedded query for the file's language.
func (f *fileCtx) matches(name string) []codeintel.Match {
	q := query(queryLang(f.pf.Lang()), name)
	if q == "" {
		return nil
	}
	ms, err := f.pf.Query(q)
	if err != nil {
		return nil
	}
	return ms
}

func queryLang(lang string) string {
	if lang == "tsx" {
		return "typescript"
	}
	return lang
}

// sourceExtractor runs the framework provider and client consumer extractors
// over every parsed source file.
type sourceExtractor struct{}

func (sourceExtractor) Name() string { return "source" }

func (sourceExtractor) Extract(repo string, ops *codeintel.Ops, files []string) ([]Contract, error) {
	var out []Contract
	for _, rel := range files {
		pf, err := ops.Parse(rel)
		if err != nil {
			continue // unsupported or unreadable: not a source file here
		}
		f := &fileCtx{repo: repo, pf: pf, src: string(pf.Source()), ops: ops}
		f.ev = &evaluator{lang: pf.Lang(), binds: collectBindings(pf.Root(), pf.Lang())}
		switch pf.Lang() {
		case "go":
			out = append(out, goProviders(f)...)
			out = append(out, goConsumers(f)...)
		case "python":
			out = append(out, pythonProviders(f)...)
			out = append(out, pythonConsumers(f)...)
		case "javascript", "typescript", "tsx":
			out = append(out, jsProviders(f)...)
			out = append(out, jsConsumers(f)...)
		case "java":
			out = append(out, springProviders(f)...)
			out = append(out, springConsumers(f)...)
		case "kotlin":
			out = append(out, kotlinSpringProviders(f)...)
		}
	}
	return out, nil
}

// readMemberFile reads a member-relative file, confined to the member root.
func readMemberFile(ops *codeintel.Ops, rel string) ([]byte, error) {
	clean := path.Clean(filepath.ToSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return nil, fmt.Errorf("path %s escapes the member", rel)
	}
	return os.ReadFile(filepath.Join(ops.Root(), filepath.FromSlash(clean)))
}

// imports reports whether the file source mentions any of the module names,
// a cheap framework check that avoids flagging unrelated `.get()` calls.
func (f *fileCtx) imports(names ...string) bool {
	for _, n := range names {
		if strings.Contains(f.src, n) {
			return true
		}
	}
	return false
}
