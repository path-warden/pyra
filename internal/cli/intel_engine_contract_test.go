package cli

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

// engineFixture builds a deterministic git repository for the
// intel-engine-parity contract tests (OKF-27TJ9XVBF6DY):
//
//	seed:        a.go (Entry→Used, Used), b.go (Beta), a_test.go
//	fix commit:  a.go edited ("fix ..."), c.go (Caller→Entry)
//	third:       d.go (Other→Used), f.go (Ping↔Pong cycle)
//	staged:      b.go edited
func engineFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	gitCmd(t, root, "init")
	writeGateFile(t, root, "a.go", "package fixture\n\nfunc Entry() { Used() }\n\nfunc Used() {}\n")
	writeGateFile(t, root, "a_test.go", "package fixture\n\nimport \"testing\"\n\nfunc TestEntry(t *testing.T) { Entry() }\n")
	writeGateFile(t, root, "b.go", "package fixture\n\nfunc Beta() {}\n")
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-m", "seed")
	writeGateFile(t, root, "a.go", "package fixture\n\n// Entry is the entry point.\nfunc Entry() { Used() }\n\nfunc Used() {}\n")
	writeGateFile(t, root, "c.go", "package fixture\n\nfunc Caller() { Entry() }\n")
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-m", "fix entry bug")
	writeGateFile(t, root, "d.go", "package fixture\n\nfunc Other() { Used() }\n")
	writeGateFile(t, root, "f.go", "package fixture\n\nfunc Ping() { Pong() }\n\nfunc Pong() { Ping() }\n")
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-m", "add other and cycle")
	writeGateFile(t, root, "b.go", "package fixture\n\nfunc Beta() { _ = 1 }\n")
	gitCmd(t, root, "add", "b.go")
	return root
}

func gitOutput(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func engineQuery(t *testing.T, root string, req intelligence.QueryRequest) intelligence.QueryResult {
	t.Helper()
	r, err := newIntelRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	req.Operation = intelligence.OperationQuery
	q, err := r.Query(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", req.Mode, err)
	}
	return q
}

// Contract fixture parity-mcp-get_change_risk (REQ-101, REQ-102): the MCP
// change-risk result equals `pyra risk --json` for the same selector.
func TestEngineContract_ChangeRiskEqualsRiskCLI(t *testing.T) {
	root := engineFixture(t)
	head := gitOutput(t, root, "rev-parse", "HEAD")
	base := gitOutput(t, root, "rev-parse", "HEAD~2")
	cases := []struct {
		name string
		arg  string
	}{
		{"staged-default", ""},
		{"commit", head},
		{"range", base + ".." + head},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var args []string
			if tc.arg != "" {
				args = []string{tc.arg}
			}
			cliOut, _ := invokeParityCommand(t, root, []string{"risk"}, args, map[string]string{"store": root}, false)
			q := engineQuery(t, root, intelligence.QueryRequest{Mode: "get_change_risk", Text: tc.arg})
			if got, want := string(q.Data), strings.TrimSpace(cliOut); got != want {
				t.Fatalf("get_change_risk differs from pyra risk --json\n--- cli\n%s\n--- mcp\n%s", want, got)
			}
			if len(q.Items) == 0 || !strings.HasPrefix(q.Items[0].ID, "change-risk:") {
				t.Fatalf("missing headline item: %+v", q.Items)
			}
		})
	}
}

// Contract fixture parity-mcp-get_risk (REQ-201–REQ-205).
func TestEngineContract_TargetRisk(t *testing.T) {
	root := engineFixture(t)
	q := engineQuery(t, root, intelligence.QueryRequest{Mode: "get_risk", Targets: []string{"b.go", "a.go", ".", "missing.go", "../outside"}})
	var risks []intelligence.TargetRisk
	if err := json.Unmarshal(q.Data, &risks); err != nil {
		t.Fatal(err)
	}
	if len(risks) != 5 {
		t.Fatalf("want one entry per target, got %d", len(risks))
	}
	order := []string{"b.go", "a.go", ".", "missing.go", "../outside"}
	for i, want := range order {
		if risks[i].Target != want {
			t.Fatalf("entry %d target = %q, want %q (request order)", i, risks[i].Target, want)
		}
	}
	b, a, dir := risks[0], risks[1], risks[2]
	if !a.Resolved || a.Signals == nil {
		t.Fatalf("a.go unresolved: %+v", a)
	}
	if a.Signals.TestGap != intelligence.TestGapTested || b.Signals.TestGap != intelligence.TestGapUntested {
		t.Errorf("test gap a=%q b=%q", a.Signals.TestGap, b.Signals.TestGap)
	}
	if a.Signals.PriorFixes != 1 {
		t.Errorf("a.go prior fixes = %d, want 1 (one fix commit)", a.Signals.PriorFixes)
	}
	if a.Signals.Dependents < 2 {
		t.Errorf("a.go dependents = %d, want >= 2 (Caller, Other, TestEntry reference its symbols)", a.Signals.Dependents)
	}
	if a.Signals.Owner != "t" || a.Signals.BusFactor != 1 || a.Signals.Hotspot <= 0 {
		t.Errorf("a.go git signals = %+v", a.Signals)
	}
	if !dir.Resolved || dir.Files < 6 || dir.Signals == nil {
		t.Fatalf("directory target not aggregated: %+v", dir)
	}
	if dir.Signals.PriorFixes < a.Signals.PriorFixes {
		t.Errorf("directory prior fixes %d < file prior fixes %d", dir.Signals.PriorFixes, a.Signals.PriorFixes)
	}
	for i, reason := range map[int]string{3: intelligence.UnresolvedNotIndexed, 4: intelligence.UnresolvedOutsideRoot} {
		if risks[i].Resolved || risks[i].UnresolvedReason != reason || risks[i].Signals != nil {
			t.Errorf("target %q = %+v, want unresolved %s with no signals", risks[i].Target, risks[i], reason)
		}
	}
	if strings.Contains(string(q.Data), `"target":"missing.go","resolved":false,"unresolved_reason":"not_indexed","`) {
		t.Errorf("unresolved entry carries extra fields: %s", q.Data)
	}
}

// Contract fixture parity-mcp-get_blast_radius (REQ-301–REQ-303).
func TestEngineContract_BlastRadius(t *testing.T) {
	root := engineFixture(t)
	decode := func(depth int) intelligence.BlastResult {
		q := engineQuery(t, root, intelligence.QueryRequest{Mode: "get_blast_radius", Text: "Used", Limits: intelligence.Limits{MaxDepth: depth}})
		var res intelligence.BlastResult
		if err := json.Unmarshal(q.Data, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	def := decode(0)
	if def.Depth != intelligence.DefaultBlastDepth || !def.Resolved {
		t.Fatalf("default blast = %+v", def)
	}
	hops := map[string]int{}
	for i, h := range def.Dependents {
		hops[h.Name] = h.Hops
		if i > 0 && (def.Dependents[i-1].Hops > h.Hops || (def.Dependents[i-1].Hops == h.Hops && def.Dependents[i-1].ID > h.ID)) {
			t.Fatalf("dependents not sorted by (hops, id): %+v", def.Dependents)
		}
		if h.MinConfidence == nil || *h.MinConfidence < def.MinConfidence {
			t.Fatalf("dependent %+v must carry a min_confidence at or above the floor %.2f", h, def.MinConfidence)
		}
	}
	if hops["Entry"] != 1 || hops["Other"] != 1 || hops["Caller"] != 2 || hops["TestEntry"] != 2 {
		t.Fatalf("hop distances = %v", hops)
	}
	if one := decode(1); len(one.Dependents) != 2 {
		t.Fatalf("depth 1 should reach only direct callers: %+v", one.Dependents)
	}
	if capped := decode(9); capped.Depth != intelligence.MaxBlastDepth {
		t.Fatalf("depth 9 must clamp to %d, got %d", intelligence.MaxBlastDepth, capped.Depth)
	}
	q := engineQuery(t, root, intelligence.QueryRequest{Mode: "get_blast_radius", Text: "NoSuchSymbol"})
	var unresolved intelligence.BlastResult
	_ = json.Unmarshal(q.Data, &unresolved)
	if unresolved.Resolved || unresolved.UnresolvedReason != intelligence.UnresolvedUnknownSymbol || len(unresolved.Dependents) != 0 {
		t.Fatalf("unknown target = %+v", unresolved)
	}
}

// Contract fixture parity-mcp-get_dependency_path (REQ-304, REQ-306).
func TestEngineContract_DependencyPath(t *testing.T) {
	root := engineFixture(t)
	var direct intelligence.PathResult
	_ = json.Unmarshal(engineQuery(t, root, intelligence.QueryRequest{Mode: "get_dependency_path", Text: "Caller Used"}).Data, &direct)
	if !direct.Found || direct.Termination != intelligence.TerminationReachedTarget || len(direct.Path) != 3 ||
		!strings.Contains(direct.Path[0], "#Caller@") || !strings.Contains(direct.Path[1], "#Entry@") || !strings.Contains(direct.Path[2], "#Used@") {
		t.Fatalf("direct path = %+v", direct)
	}
	var common intelligence.PathResult
	_ = json.Unmarshal(engineQuery(t, root, intelligence.QueryRequest{Mode: "get_dependency_path", From: "Other", To: "Entry"}).Data, &common)
	if common.Found || len(common.Path) != 0 || !strings.Contains(common.NearestCommon, "#Used@") || common.Termination != intelligence.TerminationLeaf {
		t.Fatalf("nearest-common fallback = %+v", common)
	}
	r, err := newIntelRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Query(context.Background(), intelligence.QueryRequest{Mode: "get_dependency_path", Text: "Nope Used"}); err == nil {
		t.Fatal("an unresolved endpoint must be a typed error")
	}
}

// Contract fixture parity-mcp-get_execution_flows (REQ-305, REQ-306).
func TestEngineContract_ExecutionFlows(t *testing.T) {
	root := engineFixture(t)
	flows := func(req intelligence.QueryRequest) []intelligence.Flow {
		req.Mode = "get_execution_flows"
		var res intelligence.FlowsResult
		if err := json.Unmarshal(engineQuery(t, root, req).Data, &res); err != nil {
			t.Fatal(err)
		}
		return res.Flows
	}
	all := flows(intelligence.QueryRequest{})
	if len(all) == 0 {
		t.Fatal("no flows from detected entry points")
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Score < all[i].Score {
			t.Fatalf("flows not ranked by score: %+v", all)
		}
	}
	terms := map[string]intelligence.Termination{}
	for _, f := range flows(intelligence.QueryRequest{Targets: []string{"Caller", "Ping", "Used"}}) {
		terms[f.Entry[strings.Index(f.Entry, "#")+1:strings.Index(f.Entry, "@")]] = f.Termination
	}
	if terms["Caller"] != intelligence.TerminationLeaf || terms["Ping"] != intelligence.TerminationCycle || terms["Used"] != intelligence.TerminationLeaf {
		t.Fatalf("terminations = %v", terms)
	}
	limited := flows(intelligence.QueryRequest{Targets: []string{"Caller"}, Limits: intelligence.Limits{MaxDepth: 1}})
	if len(limited) != 1 || limited[0].Termination != intelligence.TerminationDepthLimit || len(limited[0].Nodes) != 2 {
		t.Fatalf("depth-limited flow = %+v", limited)
	}
}
