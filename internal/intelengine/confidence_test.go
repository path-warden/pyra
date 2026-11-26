package intelengine

import (
	"context"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/intelligence"
)

// confidenceRepo: Entry's call to Dup matches two definitions (name_ambiguous,
// below the default floor); Solo is unique (name_unique); Ext only reaches an
// external package.
func confidenceRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init")
	write(t, root, "go.mod", "module example.com/m\n")
	write(t, root, "a/a.go", "package a\n\nimport \"fmt\"\n\nfunc Entry() { Dup(); Solo() }\n\nfunc Ext() { fmt.Println() }\n")
	write(t, root, "b/b.go", "package b\n\nfunc Dup() {}\n\nfunc Solo() {}\n")
	write(t, root, "c/c.go", "package c\n\nfunc Dup() {}\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "seed")
	return root
}

func ptr(f float64) *float64 { return &f }

// OKF-N3GWW3KZRC56 REQ-302, REQ-303: traversals accept a minimum confidence,
// and the default floor excludes name_ambiguous edges.
func TestBlastRadius_ConfidenceFloor(t *testing.T) {
	e := New(confidenceRepo(t))
	ctx := context.Background()
	def, err := e.BlastRadius(ctx, intelligence.BlastRequest{Target: "b/b.go"})
	if err != nil {
		t.Fatal(err)
	}
	if def.MinConfidence != codegraph.DefaultMinConfidence {
		t.Fatalf("default floor = %.2f", def.MinConfidence)
	}
	// Only Solo's name_unique edge passes the default floor.
	if len(def.Dependents) != 1 || def.Dependents[0].Name != "Entry" || *def.Dependents[0].MinConfidence != codegraph.ConfidenceNameUnique {
		t.Fatalf("default-floor dependents = %+v", def.Dependents)
	}
	dup, _ := e.BlastRadius(ctx, intelligence.BlastRequest{Target: "c/c.go"})
	if len(dup.Dependents) != 0 {
		t.Fatalf("an ambiguous edge passed the default floor: %+v", dup.Dependents)
	}
	all, _ := e.BlastRadius(ctx, intelligence.BlastRequest{Target: "c/c.go", MinConfidence: ptr(0)})
	if len(all.Dependents) != 1 || *all.Dependents[0].MinConfidence != codegraph.ConfidenceNameAmbiguous {
		t.Fatalf("floor 0 dependents = %+v", all.Dependents)
	}
}

func TestDependencyPath_ConfidenceFloorTermination(t *testing.T) {
	e := New(confidenceRepo(t))
	ctx := context.Background()
	cut, err := e.DependencyPath(ctx, intelligence.PathRequest{From: "Entry", To: "c/c.go"})
	if err != nil {
		t.Fatal(err)
	}
	if cut.Found || cut.Termination != intelligence.TerminationConfidenceFloor {
		t.Fatalf("default floor path = %+v", cut)
	}
	open, _ := e.DependencyPath(ctx, intelligence.PathRequest{From: "Entry", To: "c/c.go", MinConfidence: ptr(0.3)})
	if !open.Found || len(open.Path) != 2 || !strings.HasSuffix(open.Path[1], "c/c.go#Dup@3") {
		t.Fatalf("floor 0.3 path = %+v", open)
	}
	ext, _ := e.DependencyPath(ctx, intelligence.PathRequest{From: "Ext", To: "Solo"})
	if ext.Found || ext.Termination != intelligence.TerminationExternal {
		t.Fatalf("external-only path = %+v", ext)
	}
}

func TestExecutionFlows_Terminations(t *testing.T) {
	e := New(confidenceRepo(t))
	ctx := context.Background()
	res, err := e.ExecutionFlows(ctx, intelligence.FlowsRequest{Entries: []string{"Ext", "Solo"}})
	if err != nil {
		t.Fatal(err)
	}
	terms := map[string]intelligence.Termination{}
	for _, f := range res.Flows {
		terms[f.Entry[strings.Index(f.Entry, "#")+1:strings.Index(f.Entry, "@")]] = f.Termination
	}
	if terms["Ext"] != intelligence.TerminationExternal || terms["Solo"] != intelligence.TerminationLeaf {
		t.Fatalf("terminations = %v", terms)
	}
	// Entry → Solo passes; its remaining onward edges (to Dup) are cut.
	cut, _ := e.ExecutionFlows(ctx, intelligence.FlowsRequest{Entries: []string{"Entry"}, MinConfidence: ptr(0.6)})
	if len(cut.Flows) != 1 || cut.Flows[0].Termination != intelligence.TerminationConfidenceFloor || cut.MinConfidence != 0.6 {
		t.Fatalf("floor 0.6 flow = %+v", cut)
	}
}
