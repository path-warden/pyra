package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/healthsession"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/mcp"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// plansRepo has a low-cohesion Python class, duplicated Go functions, a loop
// query, and a Canon-free store config.
func plansRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		".okf/config.yaml": config.Render(config.Default()),
		"svc.py": `class Mixed:
    def left(self):
        return self.a + 1

    def left2(self):
        return self.a * 2

    def right(self):
        return self.b - 1

    def right2(self):
        return self.b * 3


def scan(rows, cursor):
    for row in rows:
        cursor.execute("SELECT 1", row)
`,
		"dup.go": "package p\n\nfunc Total(xs []int, k int) int {\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x * k\n\t}\n\treturn t\n}\n\nfunc Sum2(xs []int, k int) int {\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x * k\n\t}\n\treturn t\n}\n",
	})
	return root
}

func healthFlags(t *testing.T, flags map[string]string) func() {
	t.Helper()
	for k, v := range flags {
		if err := healthCmd.Flags().Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	return func() {
		for k := range flags {
			f := healthCmd.Flags().Lookup(k)
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		}
	}
}

func runHealthJSON(t *testing.T, root string, flags map[string]string) string {
	t.Helper()
	flags["json"] = "true"
	reset := healthFlags(t, flags)
	defer reset()
	return captureStdout(t, func() {
		if err := runHealth(healthCmd, []string{root}); err != nil {
			t.Fatal(err)
		}
	})
}

// TestRefactoringTargetsMatchGetHealthPlans proves `pyra health
// --refactoring-targets` and get_health{include:["plans"]} return the same
// plans (OKF-GZQ0FA2VP32F REQ-201, REQ-205).
func TestRefactoringTargetsMatchGetHealthPlans(t *testing.T) {
	testkit.WithNoNetwork(t)
	root := plansRepo(t)
	var cli healthsession.Listing
	if err := json.Unmarshal([]byte(runHealthJSON(t, root, map[string]string{"refactoring-targets": "true"})), &cli); err != nil {
		t.Fatal(err)
	}
	if cli.Total == 0 {
		t.Fatal("expected refactoring plans")
	}
	types := map[string]bool{}
	for _, p := range cli.Plans {
		types[p.Type] = true
	}
	if !types["Extract Class"] || !types["Extract Helper"] {
		t.Errorf("plan types = %v", types)
	}
	server, err := mcp.NewServer(mcp.ServerOptions{BundleDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	text, err := server.CallTool(context.Background(), "get_health", map[string]any{"include": []any{"plans"}})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Plans healthsession.Listing `json:"plans"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Plans, cli) {
		t.Errorf("get_health plans differ from the CLI:\n%+v\n%+v", got.Plans, cli)
	}
	// Text output names plans and states they are advisory.
	reset := healthFlags(t, map[string]string{"refactoring-targets": "true"})
	out := captureStdout(t, func() { _ = runHealth(healthCmd, []string{root}) })
	reset()
	if !strings.Contains(out, "Extract Class") || !strings.Contains(out, "advisory") {
		t.Errorf("text plans:\n%s", out)
	}
}

// TestHealthTriageCommand records a false positive by fingerprint and shows
// it again with --include-triaged (REQ-401–REQ-403).
func TestHealthTriageCommand(t *testing.T) {
	root := plansRepo(t)
	var rep codehealth.Report
	if err := json.Unmarshal([]byte(runHealthJSON(t, root, map[string]string{})), &rep); err != nil {
		t.Fatal(err)
	}
	fp := ""
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Biomarker == "query_in_loop" {
				fp = fd.Fingerprint
			}
		}
	}
	if fp == "" {
		t.Fatal("query_in_loop must carry a fingerprint")
	}
	c := &cobra.Command{RunE: runHealthTriage}
	c.Flags().String("store", ".", "")
	c.Flags().String("status", "", "")
	c.Flags().String("reason", "", "")
	_ = c.Flags().Set("store", root)
	_ = c.Flags().Set("status", "false_positive")
	_ = c.Flags().Set("reason", "rows is always one element")
	captureStdout(t, func() {
		if err := runHealthTriage(c, []string{fp}); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := os.Stat(filepath.Join(root, ".pyra", "intelligence", "triage.json")); err != nil {
		t.Fatal("triage state must be written under .pyra/intelligence")
	}
	hidden := runHealthJSON(t, root, map[string]string{})
	if strings.Contains(hidden, `"query_in_loop"`) || !strings.Contains(hidden, `"triaged_hidden": 1`) {
		t.Errorf("false positive must be hidden by default:\n%s", hidden)
	}
	shown := runHealthJSON(t, root, map[string]string{"include-triaged": "true"})
	if !strings.Contains(shown, `"triage": "false_positive"`) || !strings.Contains(shown, "rows is always one element") {
		t.Errorf("--include-triaged must show it with its reason")
	}
	_ = c.Flags().Set("status", "wontfix")
	if err := runHealthTriage(c, []string{fp}); err == nil {
		t.Error("unknown statuses are rejected")
	}
}

// TestGenerateRefactoringCodeByPlanID proves plan patches over MCP: a
// mechanical plan returns a verified diff, and a non-mechanical plan returns
// steps with patch_available false (REQ-301, REQ-304), leaving files as they
// were (REQ-303).
func TestGenerateRefactoringCodeByPlanID(t *testing.T) {
	root := plansRepo(t)
	gitCmd(t, root, "init")
	gitCmd(t, root, "add", ".")
	before, _ := os.ReadFile(filepath.Join(root, "dup.go"))
	server, err := newStdioServer(root, "", 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	text, err := server.CallTool(context.Background(), "get_health", map[string]any{"include": []any{"plans"}})
	if err != nil {
		t.Fatal(err)
	}
	var listing struct {
		Plans healthsession.Listing `json:"plans"`
	}
	_ = json.Unmarshal([]byte(text), &listing)
	var helperID, classID string
	for _, p := range listing.Plans.Plans {
		switch {
		case p.Type == "Extract Helper" && p.PatchAvailable:
			helperID = p.ID
		case p.Type == "Extract Class":
			classID = p.ID
		}
	}
	if helperID == "" || classID == "" {
		t.Fatalf("plans = %+v", listing.Plans)
	}
	call := func(id string) (intelligence.QueryItem, map[string]any) {
		out, err := server.CallTool(context.Background(), "generate_refactoring_code", map[string]any{"plan_id": id})
		if err != nil {
			t.Fatal(err)
		}
		var env intelligence.ToolEnvelope
		if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Result.Items) != 1 {
			t.Fatalf("envelope: %v\n%s", err, out)
		}
		var data map[string]any
		_ = json.Unmarshal(env.Result.Data, &data)
		return env.Result.Items[0], data["patch"].(map[string]any)
	}
	item, patch := call(helperID)
	if patch["patch_available"] != true || !strings.HasPrefix(item.Summary, "--- a/dup.go") || !strings.Contains(item.Summary, "+\treturn Total(xs, k)") {
		t.Errorf("mechanical plan patch = %+v", patch)
	}
	item, patch = call(classID)
	if patch["patch_available"] != false || patch["reason"] == "" || patch["steps"] == nil || !strings.HasPrefix(item.Summary, "patch_available: false") {
		t.Errorf("non-mechanical plan = %+v", patch)
	}
	if _, patch = call("nope"); patch["patch_available"] != false {
		t.Error("an unknown plan id has no patch")
	}
	after, _ := os.ReadFile(filepath.Join(root, "dup.go"))
	if string(after) != string(before) {
		t.Error("generate_refactoring_code must not modify the working tree")
	}
}

// TestSetFindingStatusOptIn proves the triage tool registers only when
// mcp.tools.add names it, and records state when it does (REQ-406).
func TestSetFindingStatusOptIn(t *testing.T) {
	root := plansRepo(t)
	server, err := newStdioServer(root, "", 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	if server.HasTool("set_finding_status") {
		t.Error("set_finding_status must be opt-in, even under the all profile")
	}
	_ = server.Close()
	cfg := config.Render(config.Default()) + "mcp:\n  tools:\n    add: [set_finding_status]\n"
	if err := os.WriteFile(config.Path(root), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	server, err = newStdioServer(root, "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if !server.HasTool("set_finding_status") {
		t.Fatal("set_finding_status must register when named in mcp.tools.add")
	}
	var rep codehealth.Report
	_ = json.Unmarshal([]byte(runHealthJSON(t, root, map[string]string{})), &rep)
	fp := ""
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Biomarker == "query_in_loop" {
				fp = fd.Fingerprint
			}
		}
	}
	out, err := server.CallTool(context.Background(), "set_finding_status", map[string]any{"fingerprint": fp, "status": "acknowledged", "reason": "known"})
	if err != nil || !strings.Contains(out, `"recorded": true`) {
		t.Fatalf("set_finding_status: %v %s", err, out)
	}
	if _, err := server.CallTool(context.Background(), "set_finding_status", map[string]any{"fingerprint": fp, "status": "bogus", "reason": "x"}); err == nil {
		t.Error("an invalid status is an error")
	}
	if !strings.Contains(runHealthJSON(t, root, map[string]string{}), `"triage": "acknowledged"`) {
		t.Error("the recorded status must show in pyra health")
	}
}

// TestHealthHelpDescribesPerformance pins the help text change of
// OKF-GZQ0FA2VP32F REQ-502: the detectors are described and the
// present-but-empty statement is gone.
func TestHealthHelpDescribesPerformance(t *testing.T) {
	long := healthCmd.Long
	for _, want := range []string{"io_in_loop", "query_in_loop", "regex_compile_in_loop", "string_concat_in_loop", "sequential_await_in_loop", "three code-graph hops", "actionable, expected, or investigate", "--refactoring-targets", "pyra health triage"} {
		if !strings.Contains(long, want) {
			t.Errorf("pyra health --help is missing %q", want)
		}
	}
	if strings.Contains(long, "deferred") {
		t.Error("the help text must no longer say the performance detectors are deferred")
	}
	for _, flag := range []string{"all", "include-triaged", "refactoring-targets"} {
		if healthCmd.Flags().Lookup(flag) == nil {
			t.Errorf("missing --%s", flag)
		}
	}
}

// TestMCPHealthSessionTracksRepositoryState proves a long-running server
// rebuilds its analysis after edits: a deletion that was valid stops being
// offered once the function gains a caller (OKF-GZQ0FA2VP32F REQ-304).
func TestMCPHealthSessionTracksRepositoryState(t *testing.T) {
	root := plansRepo(t)
	writeGateFile(t, root, "orphan.go", "package p\n\nfunc orphan() int {\n\treturn 1\n}\n")
	gitCmd(t, root, "init")
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-m", "seed")
	server, err := newStdioServer(root, "", 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	id := "proposal:go:orphan.go#orphan@3"
	available := func() bool {
		out, err := server.CallTool(context.Background(), "generate_refactoring_code", map[string]any{"plan_id": id})
		if err != nil {
			t.Fatal(err)
		}
		var env intelligence.ToolEnvelope
		_ = json.Unmarshal([]byte(out), &env)
		var data struct {
			Patch struct {
				PatchAvailable bool `json:"patch_available"`
			} `json:"patch"`
		}
		_ = json.Unmarshal(env.Result.Data, &data)
		return data.Patch.PatchAvailable
	}
	if !available() {
		t.Fatal("an unreferenced free function should be deletable")
	}
	writeGateFile(t, root, "caller.go", "package p\n\nfunc Use() int { return orphan() }\n")
	if available() {
		t.Error("after a caller appears, the deletion must no longer be offered (stale session)")
	}
}

func TestGetHealthRejectsUnknownInclude(t *testing.T) {
	root := plansRepo(t)
	server, err := mcp.NewServer(mcp.ServerOptions{BundleDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if _, err := server.CallTool(context.Background(), "get_health", map[string]any{"include": []any{"plan"}}); err == nil || !strings.Contains(err.Error(), "unknown include") {
		t.Errorf("unknown include values must be rejected, got %v", err)
	}
}

// TestProposalRoundTripOverMCP lists deletion proposals from the snapshot,
// then fetches one by its ID as plan_id: the patch is verified and the tree
// is unchanged (OKF-GZQ0FA2VP32F REQ-301–REQ-303).
func TestProposalRoundTripOverMCP(t *testing.T) {
	root := plansRepo(t)
	writeGateFile(t, root, "orphan.go", "package p\n\n// orphan is unused.\nfunc orphan() int {\n\treturn 1\n}\n")
	gitCmd(t, root, "init")
	gitCmd(t, root, "add", ".")
	repo, err := newIntelRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, "orphan.go"))
	server, err := newStdioServer(root, "", 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	list, err := server.CallTool(context.Background(), "generate_refactoring_code", map[string]any{"query": "orphan"})
	if err != nil {
		t.Fatal(err)
	}
	var env intelligence.ToolEnvelope
	if err := json.Unmarshal([]byte(list), &env); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, it := range env.Result.Items {
		if it.Symbol == "orphan" && strings.HasPrefix(it.Summary, "--- a/orphan.go") {
			id = it.ID
		}
	}
	if id == "" {
		t.Fatalf("listing has no verified orphan proposal: %+v", env.Result.Items)
	}
	out, err := server.CallTool(context.Background(), "generate_refactoring_code", map[string]any{"plan_id": id})
	if err != nil {
		t.Fatal(err)
	}
	var got intelligence.ToolEnvelope
	_ = json.Unmarshal([]byte(out), &got)
	if len(got.Result.Items) != 1 || !strings.Contains(got.Result.Items[0].Summary, "-// orphan is unused.") || !strings.Contains(got.Result.Items[0].Summary, "-func orphan() int {") {
		t.Errorf("plan_id patch = %+v", got.Result.Items)
	}
	after, _ := os.ReadFile(filepath.Join(root, "orphan.go"))
	if string(after) != string(before) {
		t.Error("the working tree must not change")
	}
}
