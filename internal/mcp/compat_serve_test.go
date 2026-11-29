package mcp

import (
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// serveFixture names, for one compatibility fixture, the arguments that the
// pinned tool calls need.
type serveFixture struct {
	name     string
	build    func(testing.TB) string
	symbol   string // a function the fixture's app calls
	caller   string // the app function that calls it
	file     string // the governed store file
	dir      string // its directory
	artifact string // the fixture's Canon decision
	proposal string // the unused symbol, as a refactoring plan ID
}

var serveFixtures = []serveFixture{
	{"go", testkit.CompatGoRepo, "Put", "Run", "store/store.go", "store", "OKF-0000000C0G01", "proposal:go:store/store.go#Delete@11"},
	{"java-gradle", testkit.CompatJavaGradleRepo, "put", "run", "src/main/java/com/acme/store/Store.java", "src/main/java/com/acme/store", "OKF-0000000C0J01", "proposal:java:src/main/java/com/acme/store/Store.java#delete@14"},
}

// serveCall is one pinned tool call. canon selects the server without an
// index, which serves the Canon context pack.
type serveCall struct {
	golden string
	canon  bool
	tool   string
	args   map[string]any
}

// serveCalls are every MCP tool result that --context-manifest,
// --max-index-age, or --untrusted-canon can change.
func serveCalls(fx serveFixture) []serveCall {
	return []serveCall{
		{"get_answer.json", false, "get_answer", map[string]any{"query": "store"}},
		{"get_symbol.json", false, "get_symbol", map[string]any{"query": fx.symbol}},
		{"search_codebase.json", false, "search_codebase", map[string]any{"query": fx.symbol}},
		{"get_risk.json", false, "get_risk", map[string]any{"targets": []any{fx.file, fx.dir}}},
		{"get_why.json", false, "get_why", map[string]any{"query": fx.file}},
		{"get_overview.json", false, "get_overview", map[string]any{}},
		{"list_repos.json", false, "list_repos", map[string]any{}},
		{"get_architecture.json", false, "get_architecture", map[string]any{}},
		{"get_dependency_path.json", false, "get_dependency_path", map[string]any{"from": fx.caller, "to": fx.symbol}},
		{"get_execution_flows.json", false, "get_execution_flows", map[string]any{}},
		{"get_conformance.json", false, "get_conformance", map[string]any{}},
		{"generate_refactoring_code.json", false, "generate_refactoring_code", map[string]any{}},
		{"generate_refactoring_code-plan.json", false, "generate_refactoring_code", map[string]any{"plan_id": fx.proposal}},
		{"get_health.json", false, "get_health", map[string]any{}},
		{"get_dead_code.json", false, "get_dead_code", map[string]any{}},
		{"get_artifact.json", true, "get_artifact", map[string]any{"id": fx.artifact}},
		{"find_decisions.json", true, "find_decisions", map[string]any{"topic": "store"}},
		{"get_related.json", true, "get_related", map[string]any{"id": fx.artifact}},
		{"code_for_artifact.json", true, "code_for_artifact", map[string]any{"id": fx.artifact}},
		{"artifacts_for_symbol.json", true, "artifacts_for_symbol", map[string]any{"id": fx.file}},
	}
}

// TestMCPServeToolsGolden pins, with none of task 14's flags, every MCP tool
// result that the flags can change, on both compatibility fixtures
// (OKF-GRGF6NN9NVWE REQ-1104, task 14.4). The goldens in serve/ were recorded
// from the code before task 14.1 (commit dc6154c), so a pass shows that the
// flags change no result when they are off. Each call runs twice, and both
// results must match (REQ-1604).
func TestMCPServeToolsGolden(t *testing.T) {
	testkit.HermeticGit(t)
	for _, fx := range serveFixtures {
		t.Run(fx.name, func(t *testing.T) {
			root := fx.build(t)
			intel := compatIntelServer(t, root)
			canon := compatCanonServer(t, root)
			for _, c := range serveCalls(fx) {
				t.Run(c.golden, func(t *testing.T) {
					s := intel
					if c.canon {
						s = canon
					}
					call := func() string {
						text := volatileMeta.ReplaceAllString(callCompatTool(t, s, c.tool, c.args), `"$1": 0`)
						return string(testkit.RoundLongFloats([]byte(normalizeCompatRoot(root, text))))
					}
					first := call()
					if second := call(); second != first {
						t.Fatalf("%s %v is not deterministic:\n--- first\n%s\n--- second\n%s", c.tool, c.args, first, second)
					}
					compareMCPCompatGolden(t, filepath.Join("testdata", "compat-golden", fx.name, "serve", c.golden), []byte(first))
				})
			}
		})
	}
}
