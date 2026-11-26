package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var analyzerBackedModes = []string{"risk", "get_risk", "get_change_risk", "blast_radius", "get_blast_radius", "callers", "dependency_path", "get_dependency_path", "execution_flows", "get_execution_flows"}

// OKF-27TJ9XVBF6DY REQ-405/REQ-406: without an analyzer the engine-backed modes
// report a typed unavailable error instead of placeholder scoring.
func TestAnalyzerModes_UnavailableWithoutAnalyzer(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a.go", "package p\nfunc A() { B() }\nfunc B() {}\n")
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Refresh(context.Background(), RefreshRequest{Full: true, Revision: "fixed"}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range analyzerBackedModes {
		q, err := r.Query(context.Background(), QueryRequest{Mode: mode, Text: "A B"})
		var ie *Error
		if !errors.As(err, &ie) || ie.Code != "unavailable" {
			t.Fatalf("%s: err = %v, want typed unavailable", mode, err)
		}
		if !strings.Contains(ie.Message, "analyzer") {
			t.Errorf("%s: unavailable error must name the missing input, got %q", mode, ie.Message)
		}
		if len(q.Items) != 0 || len(q.Data) != 0 {
			t.Errorf("%s: unavailable result must carry no placeholder data: %+v", mode, q)
		}
	}
}

// OKF-27TJ9XVBF6DY REQ-406: analyzer-backed modes need no snapshot, so a
// repository that was never indexed still reaches the engines.
func TestAnalyzerModes_DoNotRequireSnapshot(t *testing.T) {
	r, err := NewRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fa := &fakeAnalyzer{}
	r.WithAnalyzer(fa)
	if _, err := r.Query(context.Background(), QueryRequest{Mode: "get_risk", Text: "x.go"}); err != nil {
		t.Fatalf("get_risk without a snapshot: %v", err)
	}
	if len(fa.targets) != 1 || fa.targets[0] != "x.go" {
		t.Fatalf("targets = %v", fa.targets)
	}
}

type fakeAnalyzer struct {
	sel     ChangeSelector
	targets []string
	blast   BlastRequest
	from    string
	to      string
	entries []string
	depth   int

	pathFloor  *float64
	flowsFloor *float64
}

func (f *fakeAnalyzer) ChangeRisk(_ context.Context, sel ChangeSelector) (json.RawMessage, error) {
	f.sel = sel
	return json.RawMessage(`{"score":4.2,"priority":"Elevated","percentile":91,"rank_known":true,"ref":"staged","directives":[{"code":"risk-missing-tests","message":"a.go changed without a test","file":"a.go"}]}`), nil
}
func (f *fakeAnalyzer) TargetRisk(_ context.Context, targets []string) ([]TargetRisk, error) {
	f.targets = targets
	out := make([]TargetRisk, 0, len(targets))
	for _, t := range targets {
		if t == "missing" {
			out = append(out, TargetRisk{Target: t, UnresolvedReason: UnresolvedNotIndexed})
			continue
		}
		out = append(out, TargetRisk{Target: t, Resolved: true, Signals: &RiskSignal{Hotspot: 2.5, Owner: "dev", BusFactor: 1, Dependents: 3, PriorFixes: 1, TestGap: TestGapUntested}})
	}
	return out, nil
}
func (f *fakeAnalyzer) BlastRadius(_ context.Context, req BlastRequest) (BlastResult, error) {
	f.blast = req
	return BlastResult{Target: req.Target, Resolved: true, Depth: 2, Dependents: []Hop{{ID: "go:b.go#B@1", Name: "B", File: "b.go", Hops: 1}, {ID: "go:c_test.go#TestC@1", Name: "TestC", File: "c_test.go", Hops: 2}}}, nil
}
func (f *fakeAnalyzer) DependencyPath(_ context.Context, req PathRequest) (PathResult, error) {
	from, to := req.From, req.To
	f.from, f.to, f.pathFloor = from, to, req.MinConfidence
	return PathResult{From: from, To: to, Found: true, Path: []string{"a", "b"}, Termination: TerminationReachedTarget}, nil
}
func (f *fakeAnalyzer) ExecutionFlows(_ context.Context, req FlowsRequest) (FlowsResult, error) {
	f.entries, f.depth, f.flowsFloor = req.Entries, req.Depth, req.MinConfidence
	return FlowsResult{Flows: []Flow{{Entry: "main", Nodes: []string{"main", "run"}, Score: .4, Termination: TerminationLeaf}}}, nil
}

func TestAnalyzerModes_ProjectEngineResults(t *testing.T) {
	r, err := NewRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fa := &fakeAnalyzer{}
	r.WithAnalyzer(fa)
	ctx := context.Background()

	// Change risk: text uses the `pyra risk` selector syntax; Data is the raw report.
	q, err := r.Query(ctx, QueryRequest{Mode: "get_change_risk", Text: "main..feature"})
	if err != nil {
		t.Fatal(err)
	}
	if fa.sel != (ChangeSelector{Mode: ChangeModeRange, Base: "main", Head: "feature"}) {
		t.Fatalf("selector = %+v", fa.sel)
	}
	if !strings.Contains(string(q.Data), `"priority":"Elevated"`) {
		t.Fatalf("data is not the engine report: %s", q.Data)
	}
	if len(q.Items) != 2 || q.Items[0].ID != "change-risk:staged" || q.Items[1].Title != "risk-missing-tests" || q.Items[1].Path != "a.go" {
		t.Fatalf("change-risk items = %+v", q.Items)
	}
	if q.Provenance.Source != "live_analysis" {
		t.Fatalf("provenance = %+v", q.Provenance)
	}
	for _, it := range q.Items {
		if len(it.Evidence) != 1 || it.Authority != AuthorityInferred {
			t.Fatalf("uncited item %+v", it)
		}
	}

	// An explicit selector wins over text.
	if _, err = r.Query(ctx, QueryRequest{Mode: "get_change_risk", Text: "ignored", Selector: &ChangeSelector{Mode: ChangeModeCommit, Ref: "abc"}}); err != nil {
		t.Fatal(err)
	}
	if fa.sel.Ref != "abc" {
		t.Fatalf("explicit selector ignored: %+v", fa.sel)
	}

	// Target risk keeps request order and marks unresolved targets.
	q, err = r.Query(ctx, QueryRequest{Mode: "get_risk", Targets: []string{"z.go", "missing", "a.go"}})
	if err != nil {
		t.Fatal(err)
	}
	var risks []TargetRisk
	if err := json.Unmarshal(q.Data, &risks); err != nil {
		t.Fatal(err)
	}
	if len(risks) != 3 || risks[0].Target != "z.go" || risks[1].Target != "missing" || risks[2].Target != "a.go" {
		t.Fatalf("risk order = %+v", risks)
	}
	if !strings.Contains(string(q.Data), `"target":"missing","resolved":false,"unresolved_reason":"not_indexed"}`) {
		t.Fatalf("unresolved target must carry no signals: %s", q.Data)
	}
	if q.Items[1].Summary != "unresolved: not_indexed" {
		t.Fatalf("unresolved item = %+v", q.Items[1])
	}

	// Blast radius keeps hop order and passes depth.
	q, err = r.Query(ctx, QueryRequest{Mode: "callers", Text: "A", Limits: Limits{MaxDepth: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if fa.blast != (BlastRequest{Target: "A", Depth: 3}) {
		t.Fatalf("blast request = %+v", fa.blast)
	}
	if len(q.Items) != 2 || q.Items[0].Path != "b.go" || q.Items[1].Symbol != "TestC" {
		t.Fatalf("blast items = %+v", q.Items)
	}

	// Dependency path: From/To win, else the first two text fields.
	if _, err = r.Query(ctx, QueryRequest{Mode: "get_dependency_path", Text: "A B"}); err != nil {
		t.Fatal(err)
	}
	if fa.from != "A" || fa.to != "B" {
		t.Fatalf("path endpoints = %q %q", fa.from, fa.to)
	}
	q, err = r.Query(ctx, QueryRequest{Mode: "get_dependency_path", From: "X", To: "Y", Text: "A B"})
	if err != nil {
		t.Fatal(err)
	}
	if fa.from != "X" || fa.to != "Y" || len(q.Items) != 2 {
		t.Fatalf("explicit endpoints ignored: %q %q items=%d", fa.from, fa.to, len(q.Items))
	}

	// Flows pass entries and depth, and page limits truncate without reordering.
	q, err = r.Query(ctx, QueryRequest{Mode: "execution_flows", Targets: []string{"main"}, Limits: Limits{MaxDepth: 5}, Page: Page{Limit: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fa.entries) != 1 || fa.depth != 5 || len(q.Items) != 1 || q.Items[0].ID != "flow:main" {
		t.Fatalf("flows: entries=%v depth=%d items=%+v", fa.entries, fa.depth, q.Items)
	}
}

func TestParseChangeSelector(t *testing.T) {
	cases := map[string]ChangeSelector{
		"":           {Mode: ChangeModeStaged},
		"  ":         {Mode: ChangeModeStaged},
		"abc123":     {Mode: ChangeModeCommit, Ref: "abc123"},
		"main..HEAD": {Mode: ChangeModeRange, Base: "main", Head: "HEAD"},
	}
	for in, want := range cases {
		if got := ParseChangeSelector(in); got != want {
			t.Errorf("ParseChangeSelector(%q) = %+v, want %+v", in, got, want)
		}
	}
}
