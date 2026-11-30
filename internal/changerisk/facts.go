package changerisk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/strictjson"
)

// AnalyzerFactsSchema is the schema of an --analyzer-facts document
// (OKF-GRGF6NN9NVWE REQ-1202, REQ-1203, design 3.11).
const AnalyzerFactsSchema = "pyra.analyzer-facts/v1"

// maxAnalyzerFactsBytes bounds an --analyzer-facts document. A test lowers it.
var maxAnalyzerFactsBytes int64 = 64 << 20

// AnalyzerFacts is a validated analyzer-facts document: the symbols and edges
// an external analyzer found, typically in files that Pyra has no grammar
// for.
type AnalyzerFacts struct {
	Schema   string     `json:"schema"`
	Analyzer string     `json:"analyzer"`
	Files    []FactFile `json:"files"`
}

// FactFile is one file an analyzer read.
type FactFile struct {
	Path     string       `json:"path"`
	Language string       `json:"language"`
	Symbols  []FactSymbol `json:"symbols"`
	Edges    []FactEdge   `json:"edges"`
}

// FactSymbol is a definition in a FactFile.
type FactSymbol struct {
	Name string `json:"name"`
	Line int    `json:"line"`
}

// FactEdge is a reference from a name defined in its file to a name in any
// file. From and To are `<path>#<name>`. Confidence is clamped to the code
// graph's range, from name_ambiguous to local_scope.
type FactEdge struct {
	From       string  `json:"from"`
	To         string  `json:"to"`
	Confidence float64 `json:"confidence"`
}

// Origin is the origin of the document's edges, `external:<analyzer>`.
func (f *AnalyzerFacts) Origin() string { return "external:" + f.Analyzer }

// Covers reports whether the document describes the file at the slash path
// rel.
func (f *AnalyzerFacts) Covers(rel string) bool {
	if f == nil {
		return false
	}
	for _, ff := range f.Files {
		if ff.Path == rel {
			return true
		}
	}
	return false
}

// LoadAnalyzerFacts reads and validates the analyzer-facts document at file.
func LoadAnalyzerFacts(file string) (*AnalyzerFacts, error) {
	fh, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxAnalyzerFactsBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxAnalyzerFactsBytes {
		return nil, fmt.Errorf("%s: larger than %d bytes", file, maxAnalyzerFactsBytes)
	}
	facts, err := ParseAnalyzerFacts(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return facts, nil
}

// ParseAnalyzerFacts validates data strictly against the pyra.analyzer-facts/v1
// schema and returns the document, with each edge's confidence clamped. Keys
// are matched exactly: an unknown, duplicate, or differently cased key, a
// missing or mistyped field, and data after the document are refused
// (REQ-1203).
func ParseAnalyzerFacts(data []byte) (*AnalyzerFacts, error) {
	var f AnalyzerFacts
	if err := strictjson.Decode(data, docShape, "document", &f); err != nil {
		return nil, err
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

var analyzerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (f *AnalyzerFacts) validate() error {
	if f.Schema != AnalyzerFactsSchema {
		return fmt.Errorf("schema is %q, want %q", f.Schema, AnalyzerFactsSchema)
	}
	if !analyzerName.MatchString(f.Analyzer) {
		return fmt.Errorf("analyzer %q is not 1 to 64 letters, digits, '.', '_', or '-'", f.Analyzer)
	}
	seen := map[string]bool{}
	for i := range f.Files {
		ff := &f.Files[i]
		at := fmt.Sprintf("files[%d]", i)
		if err := checkFactPath(ff.Path); err != nil {
			return fmt.Errorf("%s.path: %w", at, err)
		}
		if seen[ff.Path] {
			return fmt.Errorf("%s.path: %s is listed twice", at, ff.Path)
		}
		seen[ff.Path] = true
		if strings.TrimSpace(ff.Language) == "" {
			return fmt.Errorf("%s.language is empty", at)
		}
		for j, s := range ff.Symbols {
			if strings.TrimSpace(s.Name) == "" {
				return fmt.Errorf("%s.symbols[%d].name is empty", at, j)
			}
			if s.Line < 1 {
				return fmt.Errorf("%s.symbols[%d].line is %d, want 1 or more", at, j, s.Line)
			}
		}
		for j := range ff.Edges {
			e := &ff.Edges[j]
			fromPath, _, err := splitFactRef(e.From)
			if err != nil {
				return fmt.Errorf("%s.edges[%d].from: %w", at, j, err)
			}
			if fromPath != ff.Path {
				return fmt.Errorf("%s.edges[%d].from: %s is not in %s", at, j, e.From, ff.Path)
			}
			if _, _, err := splitFactRef(e.To); err != nil {
				return fmt.Errorf("%s.edges[%d].to: %w", at, j, err)
			}
			e.Confidence = min(max(e.Confidence, codegraph.ConfidenceNameAmbiguous), codegraph.ConfidenceLocalScope)
		}
	}
	return nil
}

// checkFactPath accepts a clean, relative, slash-separated repository path.
func checkFactPath(p string) error {
	switch {
	case p == "":
		return errors.New("empty")
	case strings.ContainsAny(p, "\\\x00"):
		return fmt.Errorf("%q has a backslash or NUL", p)
	case path.IsAbs(p):
		return fmt.Errorf("%q is absolute", p)
	case path.Clean(p) != p || p == ".":
		return fmt.Errorf("%q is not a clean path", p)
	case p == ".." || strings.HasPrefix(p, "../"):
		return fmt.Errorf("%q leaves the repository", p)
	}
	return nil
}

// splitFactRef splits `<path>#<name>` at its last '#'.
func splitFactRef(ref string) (string, string, error) {
	i := strings.LastIndexByte(ref, '#')
	if i < 0 {
		return "", "", fmt.Errorf("%q is not <path>#<name>", ref)
	}
	p, name := ref[:i], ref[i+1:]
	if err := checkFactPath(p); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", "", fmt.Errorf("%q has no name", ref)
	}
	return p, name, nil
}

var (
	symbolShape = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{"name": {Kind: strictjson.String}, "line": {Kind: strictjson.Number}}, Required: []string{"name", "line"}}
	edgeShape   = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{"from": {Kind: strictjson.String}, "to": {Kind: strictjson.String}, "confidence": {Kind: strictjson.Number}}, Required: []string{"from", "to", "confidence"}}
	fileShape   = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
		"path":     {Kind: strictjson.String},
		"language": {Kind: strictjson.String},
		"symbols":  {Kind: strictjson.Array, Elem: symbolShape},
		"edges":    {Kind: strictjson.Array, Elem: edgeShape},
	}, Required: []string{"path", "language"}}
	docShape = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
		"schema":   {Kind: strictjson.String},
		"analyzer": {Kind: strictjson.String},
		"files":    {Kind: strictjson.Array, Elem: fileShape},
	}, Required: []string{"schema", "analyzer", "files"}}
)

// withFacts merges facts into g by name, as a grammar's definitions and
// references are (design 3.11): each symbol is a definition of its file, and
// each edge makes its target name a definition of the target file and a
// reference of the source file. The graph records names, not edges, so an
// edge's origin and confidence do not reach it. A nil g, from a walk that
// could not run, becomes a graph of the facts alone.
func (g *codeGraph) withFacts(f *AnalyzerFacts) *codeGraph {
	if f == nil {
		return g
	}
	if g == nil {
		g = &codeGraph{defs: map[string]map[string]bool{}, refs: map[string]map[string]bool{}, refByName: map[string]map[string]bool{}}
	}
	add := func(m map[string]map[string]bool, k, v string) {
		if m[k] == nil {
			m[k] = map[string]bool{}
		}
		m[k][v] = true
	}
	for _, ff := range f.Files {
		for _, s := range ff.Symbols {
			add(g.defs, ff.Path, s.Name)
		}
		for _, e := range ff.Edges {
			toPath, toName, _ := splitFactRef(e.To)
			add(g.defs, toPath, toName)
			add(g.refs, ff.Path, toName)
			add(g.refByName, toName, ff.Path)
		}
	}
	return g
}
