package codegraph

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// updateCompatGolden rewrites testdata/compat. The goldens were captured before
// graph edge resolution (OKF-N3GWW3KZRC56) and must never be rewritten to absorb
// an `Out` change: stamping labels edges, it never adds or removes them (C2).
var updateCompatGolden = flag.Bool("update-compat-golden", false, "rewrite internal/codegraph/testdata/compat")

// outAdjacency renders every Out edge as "from -> to", in sorted symbol order.
func outAdjacency(g *Graph) string {
	var b strings.Builder
	for _, id := range g.Order {
		for _, to := range g.Symbols[id].Out {
			b.WriteString(id + " -> " + to + "\n")
		}
	}
	return b.String()
}

// TestOutAdjacencyGolden pins the Out adjacency of every existing codegraph
// fixture (OKF-N3GWW3KZRC56 REQ-203, REQ-304–REQ-306).
func TestOutAdjacencyGolden(t *testing.T) {
	fixtures := map[string]func(t *testing.T) (string, *codeintel.Ops){
		"basic": fixtureRepo,
		"polyglot": func(t *testing.T) (string, *codeintel.Ops) {
			root := t.TempDir()
			testkit.WriteTree(t, root, testkit.PolyglotGraphFixture())
			return root, codeintel.NewOps(nil, root)
		},
	}
	for name, setup := range fixtures {
		t.Run(name, func(t *testing.T) {
			root, ops := setup(t)
			g, err := Build(ops, []string{root}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			compareCompatGolden(t, filepath.Join("testdata", "compat", name+".out"), outAdjacency(g))
		})
	}
}

func compareCompatGolden(t *testing.T, path, got string) {
	t.Helper()
	compareCompatGoldenFlag(t, path, got, *updateCompatGolden)
}

func compareCompatGoldenFlag(t *testing.T, path, got string, update bool) {
	t.Helper()
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s: %v", path, err)
	}
	if string(want) != got {
		t.Fatalf("output drifted from %s\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}
