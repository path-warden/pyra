package refactor

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

func fixtureRepo(t *testing.T) map[string]string {
	t.Helper()
	var god strings.Builder
	god.WriteString("package p\n\n")
	// Two connected groups (a*, b*) plus loose helpers: 24 top-level defs.
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&god, "func a%d() { a%d() }\n", i, (i+1)%6)
	}
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&god, "func b%d() { b%d() }\n", i, (i+1)%6)
	}
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&god, "func loose%02d() {}\n", i)
	}
	return map[string]string{
		"god.go": god.String(),
		"dup.go": `package p

func Total(xs []int, k int) int {
	t := 0
	for _, x := range xs {
		t += x * k
	}
	return t
}

func Sum2(xs []int, k int) int {
	t := 0
	for _, x := range xs {
		t += x * k
	}
	return t
}
`,
		"svc.py": `class Mixed:
    def left(self):
        return self.a + 1

    def left2(self):
        return self.a * 2

    def right(self):
        return self.b - 1

    def right2(self):
        return self.b * 3
`,
		"cyc_a.go":  "package p\n\nfunc Ping(n int) int {\n\tif n == 0 {\n\t\treturn 0\n\t}\n\treturn Pong(n - 1)\n}\n",
		"cyc_b.go":  "package p\n\nfunc Pong(n int) int {\n\tif n == 0 {\n\t\treturn 1\n\t}\n\treturn Ping(n - 1)\n}\n",
		"unused.go": "package p\n\nfunc used() int { return 1 }\n\nfunc orphan() int {\n\treturn used()\n}\n",
	}
}

func setup(t *testing.T) (Inputs, codehealth.Report) {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, fixtureRepo(t))
	if _, err := exec.LookPath("git"); err == nil {
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}} {
			if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
	}
	ops := codeintel.NewOps(nil, root)
	g, err := codegraph.Build(ops, []string{root}, codegraph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := codehealth.Analyze(codehealth.Inputs{Ops: ops, Graph: g, Roots: []string{root}, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	return Inputs{Root: root, Ops: ops, Graph: g}, rep
}

func byType(plans []Plan, typ string) []Plan {
	var out []Plan
	for _, p := range plans {
		if p.Type == typ {
			out = append(out, p)
		}
	}
	return out
}

// TestPlanGenerators covers each plan type's content (OKF-GZQ0FA2VP32F
// REQ-201–REQ-203).
func TestPlanGenerators(t *testing.T) {
	testkit.WithNoNetwork(t)
	in, rep := setup(t)
	plans := Plans(rep, in)

	ec := byType(plans, TypeExtractClass)
	if len(ec) != 1 || ec[0].File != "svc.py" || len(ec[0].Steps) != 1 {
		t.Fatalf("Extract Class plans = %+v", ec)
	}
	step := ec[0].Steps[0]
	if got := strings.Join(step.Symbols, ",") + "|" + strings.Join(step.Fields, ","); got != "Mixed.right,Mixed.right2|b" && got != "Mixed.left,Mixed.left2|a" {
		t.Errorf("Extract Class moves %s", got)
	}
	if ec[0].EffortLines != 4 || ec[0].Benefit <= 0 || strings.Join(ec[0].Resolves, ",") != "low_cohesion" {
		t.Errorf("Extract Class effort/benefit = %d/%v %v", ec[0].EffortLines, ec[0].Benefit, ec[0].Resolves)
	}

	eh := byType(plans, TypeExtractHelper)
	var dup *Plan
	for i := range eh {
		if eh[i].File == "dup.go" && eh[i].Steps[0].Action == "delegate_to_helper" {
			dup = &eh[i]
		}
	}
	if dup == nil || dup.Steps[0].Target != "Total" || strings.Join(dup.Steps[0].Symbols, ",") != "Sum2" || !dup.PatchAvailable {
		t.Fatalf("expected a patchable Extract Helper for Sum2 → Total, got %+v", eh)
	}

	sf := byType(plans, TypeSplitFile)
	if len(sf) != 1 || len(sf[0].Steps) != 1 || len(sf[0].Steps[0].Symbols) != 6 || !strings.HasPrefix(sf[0].Steps[0].Target, "god_") {
		t.Fatalf("Split File plans = %+v", sf)
	}
	if sf[0].PatchAvailable || sf[0].PatchReason == "" {
		t.Error("Split File is not mechanical")
	}

	bc := byType(plans, TypeBreakCycle)
	if len(bc) != 1 || len(bc[0].Steps[0].Edges) != 1 || bc[0].CutSearch != "exact" {
		t.Fatalf("Break Cycle plans = %+v", bc)
	}
	if len(bc[0].Blast.ExternalCallers) != 1 {
		t.Errorf("the cycle's other file calls into it: blast = %+v", bc[0].Blast)
	}
	for _, p := range plans {
		if len(p.ID) != 12 || p.Summary == "" || p.Blast.ExternalCallers == nil || p.Blast.CoChange == nil {
			t.Errorf("incomplete plan %+v", p)
		}
	}
}

// TestPlansDeterministicAndRanked proves stable IDs, byte-identical output,
// and rank order with ID tie-breaks (REQ-203, REQ-204, REQ-604).
func TestPlansDeterministicAndRanked(t *testing.T) {
	in, rep := setup(t)
	testkit.AssertDeterministic(t, func() []byte {
		b, _ := json.Marshal(Plans(rep, in))
		return b
	})
	plans := Plans(rep, in)
	for i := 1; i < len(plans); i++ {
		a, b := plans[i-1], plans[i]
		if a.Rank < b.Rank || (a.Rank == b.Rank && a.ID > b.ID) {
			t.Errorf("plans out of order at %d: %v/%s then %v/%s", i, a.Rank, a.ID, b.Rank, b.ID)
		}
	}
	for _, p := range plans {
		if want := round4(p.Benefit * 1 / float64(max(p.EffortLines, 1))); p.Rank < want {
			t.Errorf("%s rank %v below benefit/effort %v", p.ID, p.Rank, want)
		}
	}
}

func treeSum(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			data, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(root, p)
			_, _ = fmt.Fprintf(h, "%s\x00%x\x00", rel, sha256.Sum256(data))
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))
}

// TestPatches proves mechanical patches apply cleanly, leave the tree and
// index untouched, and non-mechanical plans report why (REQ-301–REQ-304).
func TestPatches(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	testkit.WithNoNetwork(t)
	in, rep := setup(t)
	plans := Plans(rep, in)
	before := treeSum(t, in.Root)

	var dup Plan
	for _, p := range byType(plans, TypeExtractHelper) {
		if p.dup != nil {
			dup = p
		}
	}
	res := Patch(in, dup)
	if !res.PatchAvailable || !strings.Contains(res.Diff, "+\treturn Total(xs, k)") || !strings.HasPrefix(res.Diff, "--- a/dup.go\n+++ b/dup.go\n") {
		t.Fatalf("Extract Helper patch = %+v", res)
	}
	sf := byType(plans, TypeSplitFile)[0]
	if r := Patch(in, sf); r.PatchAvailable || r.Reason == "" || len(r.Steps) == 0 {
		t.Errorf("Split File must return its steps with a reason, got %+v", r)
	}

	var orphan string
	for id, n := range in.Graph.Symbols {
		if n.Name == "orphan" {
			orphan = id
		}
	}
	del := DeletePatch(in, orphan)
	if !del.PatchAvailable || !strings.Contains(del.Diff, "-func orphan() int {") {
		t.Fatalf("unused-symbol deletion = %+v", del)
	}
	for id, n := range in.Graph.Symbols {
		if n.Name == "used" {
			if r := DeletePatch(in, id); r.PatchAvailable {
				t.Error("a referenced symbol must not be deleted")
			}
		}
	}
	if treeSum(t, in.Root) != before {
		t.Fatal("patch generation modified the working tree or index")
	}

	// The returned diff really applies.
	patch := filepath.Join(t.TempDir(), "p.diff")
	_ = os.WriteFile(patch, []byte(res.Diff), 0o644)
	if out, err := exec.Command("git", "-C", in.Root, "apply", patch).CombinedOutput(); err != nil {
		t.Fatalf("apply: %v %s", err, out)
	}
	got, _ := os.ReadFile(filepath.Join(in.Root, "dup.go"))
	if !strings.Contains(string(got), "func Sum2(xs []int, k int) int {\n\treturn Total(xs, k)\n}") {
		t.Errorf("applied result:\n%s", got)
	}

	// A plan whose file changed no longer verifies.
	if err := os.WriteFile(filepath.Join(in.Root, "dup.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := Patch(in, dup); r.PatchAvailable {
		t.Error("a stale plan must not produce a patch")
	}
}

// TestBreakCycleBoundAndMoveMethod uses synthetic graphs: an SCC over 12
// symbols is skipped, and a method that uses another type more than its own
// gets a Move Method plan.
func TestBreakCycleBoundAndMoveMethod(t *testing.T) {
	g := &codegraph.Graph{Symbols: map[string]*codegraph.SymbolNode{}, In: map[string][]string{}, Files: map[string][]string{}}
	add := func(id, file, name, parent string, out ...string) {
		n := &codegraph.SymbolNode{ID: id, Name: name, Kind: "method", File: file, Lang: "go", Parent: parent, Out: out}
		for _, o := range out {
			n.Edges = append(n.Edges, codegraph.Edge{To: o, Kind: codegraph.KindCalls, Origin: codegraph.OriginReceiverTyped, Confidence: 0.85})
			g.In[o] = append(g.In[o], id)
		}
		g.Symbols[id] = n
		g.Order = append(g.Order, id)
		g.Files[file] = append(g.Files[file], id)
	}
	for i := 0; i < 13; i++ {
		add(fmt.Sprintf("go:f%02d.go#n%02d@1", i, i), fmt.Sprintf("f%02d.go", i), fmt.Sprintf("n%02d", i), "", fmt.Sprintf("go:f%02d.go#n%02d@1", (i+1)%13, (i+1)%13))
	}
	add("go:m.go#Use@1", "m.go", "Use", "Own", "go:t.go#A@1", "go:t.go#B@2", "go:m.go#Self@3")
	add("go:m.go#Self@3", "m.go", "Self", "Own")
	add("go:t.go#A@1", "t.go", "A", "Other")
	add("go:t.go#B@2", "t.go", "B", "Other")
	plans := Plans(codehealth.Report{}, Inputs{Graph: g})
	bc := byType(plans, TypeBreakCycle)
	if len(bc) != 1 || bc[0].CutSearch != "skipped" || len(bc[0].Steps[0].Edges) != 0 {
		t.Errorf("a 13-symbol SCC must skip the cut search: %+v", bc)
	}
	mm := byType(plans, TypeMoveMethod)
	if len(mm) != 1 || mm[0].Steps[0].Target != "Other" || mm[0].Steps[0].Symbols[0] != "go:m.go#Use@1" {
		t.Errorf("Move Method plans = %+v", mm)
	}
}

func TestMinCutIsMinimal(t *testing.T) {
	g := &codegraph.Graph{Symbols: map[string]*codegraph.SymbolNode{}}
	edge := func(from, to string, c float64) {
		n := g.Symbols[from]
		if n == nil {
			n = &codegraph.SymbolNode{ID: from}
			g.Symbols[from] = n
		}
		n.Out = append(n.Out, to)
		n.Edges = append(n.Edges, codegraph.Edge{To: to, Kind: codegraph.KindCalls, Confidence: c})
	}
	edge("a", "b", 0.9)
	edge("b", "c", 0.9)
	edge("c", "a", 0.55)
	edge("b", "a", 0.6)
	edge("c", "b", 0.3) // below the confidence floor: never part of a cycle
	for _, id := range []string{"a", "b", "c"} {
		if g.Symbols[id] == nil {
			g.Symbols[id] = &codegraph.SymbolNode{ID: id}
		}
	}
	cut, cost := minCut(g, []string{"a", "b", "c"})
	// Cutting a>b (0.9) breaks both cycles; b>a plus c>a would cost 1.15.
	if len(cut) != 1 || cut[0] != [2]string{"a", "b"} || cost != 0.9 {
		t.Errorf("cut = %v cost %v, want {a>b} at 0.9", cut, cost)
	}
	if sccs := confidentSCCs(g, codegraph.DefaultMinConfidence); len(sccs) != 1 || strings.Join(sccs[0], ",") != "a,b,c" {
		t.Errorf("confident SCCs = %v", sccs)
	}
	weak := &codegraph.Graph{Symbols: map[string]*codegraph.SymbolNode{
		"x": {ID: "x", Out: []string{"y"}, Edges: []codegraph.Edge{{To: "y", Kind: codegraph.KindCalls, Confidence: 0.3}}},
		"y": {ID: "y", Out: []string{"x"}, Edges: []codegraph.Edge{{To: "x", Kind: codegraph.KindCalls, Confidence: 0.3}}},
	}}
	if sccs := confidentSCCs(weak, codegraph.DefaultMinConfidence); len(sccs) != 0 {
		t.Errorf("a cycle of name_ambiguous edges must not count: %v", sccs)
	}
}

// TestUnsafeRewritesAndDeletionsRefused covers the review regressions: Go
// methods are never grouped as free functions, sync and async duplicates are
// never merged, and deletion refuses methods, runtime protocol methods,
// overrides, and decorated functions (OKF-GZQ0FA2VP32F REQ-301, REQ-304).
func TestUnsafeRewritesAndDeletionsRefused(t *testing.T) {
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		"m.go":   "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (a *A) Size(k int) int {\n\tt := k\n\tt *= 2\n\treturn t\n}\n\nfunc (b *B) Size(k int) int {\n\tt := k\n\tt *= 2\n\treturn t\n}\n",
		"a.py":   "def first(x):\n    y = x + 1\n    y = y * 2\n    return y\n\n\nasync def second(x):\n    y = x + 1\n    y = y * 2\n    return y\n\n\nclass K:\n    def __init__(self):\n        self.v = 1\n\n    def __repr__(self):\n        return 'K'\n\n\n@app.route('/x')\ndef handler():\n    return 1\n",
		"a.js":   "async function one(x) {\n  let y = x + 1;\n  y = y * 2;\n  return y;\n}\n\nfunction two(x) {\n  let y = x + 1;\n  y = y * 2;\n  return y;\n}\n",
		"T.java": "class T {\n  @Override\n  public String toString() {\n    return \"t\";\n  }\n}\n",
	})
	ops := codeintel.NewOps(nil, root)
	g, err := codegraph.Build(ops, []string{root}, codegraph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	in := Inputs{Root: root, Ops: ops, Graph: g}
	if dups := duplicateFunctions(in, []string{"a.js", "a.py", "m.go"}); len(dups) != 0 {
		for _, d := range dups {
			t.Errorf("unsafe duplicate group in %s: %s ← %v", d.file, d.first.name, d.dups)
		}
	}
	checked := map[string]bool{}
	for id, n := range g.Symbols {
		switch n.Name {
		case "__init__", "__repr__", "toString", "handler", "Size":
			checked[n.Name] = true
			if r := DeletePatch(in, id); r.PatchAvailable {
				t.Errorf("%s must not be deletable (%s)", n.Name, id)
			} else if r.Reason == "" {
				t.Errorf("%s: a refusal needs a reason", n.Name)
			}
		}
	}
	if len(checked) != 5 {
		t.Errorf("the fixture must exercise all five refusals, checked %v", checked)
	}
}
