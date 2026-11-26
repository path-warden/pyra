package deadcode

import (
	"testing"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
)

// OKF-N3GWW3KZRC56 REQ-304: dead-code reachability counts an incoming edge of
// any confidence as a use, so resolving edges never adds candidates.
func TestAnalyze_AmbiguousEdgeStillCountsAsUse(t *testing.T) {
	root := t.TempDir()
	// Run calls helper; two private helpers match, so both edges are
	// name_ambiguous (below the default traversal floor).
	write(t, root, "a/a.go", "package a\n\nfunc Run() { helper() }\n")
	write(t, root, "b/b.go", "package b\n\nfunc helper() {}\n")
	write(t, root, "c/c.go", "package c\n\nfunc helper() {}\n")
	ops := codeintel.NewOps(nil, root)
	g, err := codegraph.Build(ops, []string{root}, codegraph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range g.Order {
		if g.Symbols[id].Name != "Run" {
			continue
		}
		for _, e := range g.Symbols[id].Edges {
			if e.Origin != codegraph.OriginNameAmbiguous || e.Confidence >= codegraph.DefaultMinConfidence {
				t.Fatalf("fixture premise: edge %+v should be ambiguous and below the floor", e)
			}
		}
	}
	rep := Analyze(g, ops, root, nil)
	if c := candByName(rep, "helper"); c != nil {
		t.Fatalf("a helper reached only by ambiguous edges was reported dead: %+v", rep.Candidates)
	}
}
