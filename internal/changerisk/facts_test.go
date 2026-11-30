package changerisk

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

const validFacts = `{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [
  {"path": "server/x.k", "language": "k",
   "symbols": [{"name": "f", "line": 3}],
   "edges": [{"from": "server/x.k#f", "to": "server/y.k#g", "confidence": 0.8},
             {"from": "server/x.k#f", "to": "pkg/a.go#Run", "confidence": 2},
             {"from": "server/x.k#f", "to": "server/z.k#h", "confidence": -1}]},
  {"path": "server/y.k", "language": "k", "symbols": [{"name": "g", "line": 1}, {"name": "Helper", "line": 2}]}]}`

// TestParseAnalyzerFacts (OKF-GRGF6NN9NVWE REQ-1202, design 3.11): a valid
// document parses, with each confidence clamped to 0.30..0.95.
func TestParseAnalyzerFacts(t *testing.T) {
	f, err := ParseAnalyzerFacts([]byte(validFacts))
	if err != nil {
		t.Fatal(err)
	}
	if f.Origin() != "external:krust" || len(f.Files) != 2 || !f.Covers("server/y.k") || f.Covers("server/z.k") {
		t.Fatalf("facts %+v", f)
	}
	var got []float64
	for _, e := range f.Files[0].Edges {
		got = append(got, e.Confidence)
	}
	if want := []float64{0.8, 0.95, 0.30}; !reflect.DeepEqual(got, want) {
		t.Errorf("confidences %v, want %v", got, want)
	}
	if _, err := ParseAnalyzerFacts([]byte(`{"schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": []}`)); err != nil {
		t.Errorf("an empty file list was refused: %v", err)
	}
}

// TestParseAnalyzerFactsRefusesInvalid (REQ-1203): every way a document can
// fail the schema is refused, with a message that names the place.
func TestParseAnalyzerFactsRefusesInvalid(t *testing.T) {
	file := func(fields string) string {
		return `{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [{` + fields + `}]}`
	}
	for _, c := range []struct {
		name, doc, want string
	}{
		{"not JSON", `{`, "document"},
		{"not an object", `[]`, "want an object"},
		{"data after the document", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": []} {}`, "data after"},
		{"unknown top-level field", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": [], "extra": 1}`, `unknown field "extra"`},
		{"unknown nested field", file(`"path": "a.k", "language": "k", "symbols": [{"name": "f", "line": 1, "column": 2}]`), `files[0].symbols[0]: unknown field "column"`},
		{"differently cased key", `{"Schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": []}`, `unknown field "Schema"`},
		{"duplicate key", `{"schema": "pyra.analyzer-facts/v1", "schema": "x", "analyzer": "a", "files": []}`, `"schema" appears twice`},
		{"missing field", `{"schema": "pyra.analyzer-facts/v1", "files": []}`, `missing field "analyzer"`},
		{"missing nested field", file(`"path": "a.k"`), `files[0]: missing field "language"`},
		{"mistyped field", file(`"path": "a.k", "language": "k", "symbols": [{"name": "f", "line": "3"}]`), "files[0].symbols[0].line: want a number"},
		{"files not a list", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": {}}`, "document.files: want an array"},
		{"fractional line", file(`"path": "a.k", "language": "k", "symbols": [{"name": "f", "line": 1.5}]`), "line"},
		{"wrong schema", `{"schema": "pyra.analyzer-facts/v2", "analyzer": "a", "files": []}`, "schema is"},
		{"empty analyzer", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "", "files": []}`, "analyzer"},
		{"analyzer with a space", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "k rust", "files": []}`, "analyzer"},
		{"absolute path", file(`"path": "/etc/x.k", "language": "k"`), "absolute"},
		{"path leaving the repository", file(`"path": "../x.k", "language": "k"`), "leaves the repository"},
		{"unclean path", file(`"path": "a//x.k", "language": "k"`), "not a clean path"},
		{"backslash path", file(`"path": "a\\x.k", "language": "k"`), "backslash"},
		{"empty language", file(`"path": "a.k", "language": " "`), "language is empty"},
		{"line zero", file(`"path": "a.k", "language": "k", "symbols": [{"name": "f", "line": 0}]`), "want 1 or more"},
		{"empty symbol name", file(`"path": "a.k", "language": "k", "symbols": [{"name": "", "line": 1}]`), "name is empty"},
		{"edge from another file", file(`"path": "a.k", "language": "k", "edges": [{"from": "b.k#f", "to": "c.k#g", "confidence": 0.5}]`), "is not in a.k"},
		{"edge target without a name", file(`"path": "a.k", "language": "k", "edges": [{"from": "a.k#f", "to": "c.k", "confidence": 0.5}]`), "not <path>#<name>"},
		{"edge target outside the repository", file(`"path": "a.k", "language": "k", "edges": [{"from": "a.k#f", "to": "../c.k#g", "confidence": 0.5}]`), "leaves the repository"},
		{"edge without a confidence", file(`"path": "a.k", "language": "k", "edges": [{"from": "a.k#f", "to": "c.k#g"}]`), `missing field "confidence"`},
		{"file listed twice", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "a", "files": [{"path": "a.k", "language": "k"}, {"path": "a.k", "language": "k"}]}`, "listed twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseAnalyzerFacts([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one containing %q", err, c.want)
			}
		})
	}
}

// TestLoadAnalyzerFacts names the file in its error.
func TestLoadAnalyzerFacts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "facts.json")
	if err := os.WriteFile(p, []byte(`{"schema": "x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAnalyzerFacts(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want one naming %s", err, p)
	}
	if _, err := LoadAnalyzerFacts(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("a missing file was accepted")
	}
	old := maxAnalyzerFactsBytes
	t.Cleanup(func() { maxAnalyzerFactsBytes = old })
	maxAnalyzerFactsBytes = 16
	big := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(big, []byte(validFacts), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAnalyzerFacts(big); err == nil || !strings.Contains(err.Error(), "larger than 16 bytes") {
		t.Errorf("an oversized document: err = %v", err)
	}
}

// TestFactsReachWillBreak (REQ-1202, design 3.11 as agreed): the facts'
// edges make dependents for risk-will-break, into a file without a grammar
// and into a parsed one, and link files for the co-change suppression;
// without facts, neither happens.
func TestFactsReachWillBreak(t *testing.T) {
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		"server/x.k": "f: { g[] }\n",
		"server/y.k": "g: { 1 }\n",
		"pkg/a.go":   "package pkg\n\nfunc Run() {}\n",
		"pkg/b.go":   "package pkg\n\nfunc B() { Helper() }\n",
	})
	facts, err := ParseAnalyzerFacts([]byte(validFacts))
	if err != nil {
		t.Fatal(err)
	}
	dependents := func(g *codeGraph, changed string) []string {
		var out []string
		for _, f := range willBreakDirectives(g, []string{changed}, map[string]bool{changed: true}) {
			out = append(out, f.Dependents...)
		}
		return out
	}
	plain := buildCodeGraph(codeintel.NewOps(nil, root), root)
	if got := dependents(plain, "server/y.k"); len(got) != 0 || plain.importLinked("server/x.k", "server/y.k") {
		t.Fatalf("without facts: dependents %v, linked %v", got, plain.importLinked("server/x.k", "server/y.k"))
	}
	g := buildCodeGraph(codeintel.NewOps(nil, root), root).withFacts(facts)
	// A fact symbol is a definition too: pkg/b.go calls the Helper that
	// server/y.k defines.
	for changed, want := range map[string][]string{
		"server/y.k": {"pkg/b.go", "server/x.k"},
		"pkg/a.go":   {"server/x.k"},
		"server/z.k": {"server/x.k"},
	} {
		if got := dependents(g, changed); !reflect.DeepEqual(got, want) {
			t.Errorf("dependents of %s = %v, want %v", changed, got, want)
		}
	}
	if !g.importLinked("server/x.k", "server/y.k") {
		t.Error("files a fact edge links are not linked for the co-change suppression")
	}
	if got := dependents((*codeGraph)(nil).withFacts(facts), "server/y.k"); !reflect.DeepEqual(got, []string{"server/x.k"}) {
		t.Errorf("with no code walk, dependents = %v, want the facts' [server/x.k]", got)
	}
}
