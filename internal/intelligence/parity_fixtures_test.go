package intelligence

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestParityFixtures enforces OKF-27TJ9XVBF6DY REQ-503/REQ-504: every
// implemented ledger entry registers a contract test that exists as a Test
// function in the named package directory. `go test ./...` runs those tests, so
// an implemented claim cannot pass without its contract passing.
func TestParityFixtures(t *testing.T) {
	manifest, err := LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
	cache := map[string]map[string]bool{}
	for _, entry := range append(append([]ParityEntry(nil), manifest.CLI...), manifest.MCP...) {
		if entry.Status != ParityStatusImplemented {
			if entry.ContractTest != "" && entry.Status != ParityStatusPartial {
				t.Errorf("%s %q is %s but claims contract test %q", entry.Kind, entry.RepowiseName, entry.Status, entry.ContractTest)
			}
			continue
		}
		dot := strings.LastIndex(entry.ContractTest, ".")
		dir, name := entry.ContractTest[:dot], entry.ContractTest[dot+1:]
		tests, ok := cache[dir]
		if !ok {
			tests = testFuncs(t, filepath.Join(root, filepath.FromSlash(dir)))
			cache[dir] = tests
		}
		if !tests[name] {
			t.Errorf("%s %q (%s) is implemented, but contract test %s does not exist", entry.Kind, entry.RepowiseName, entry.FixtureID, entry.ContractTest)
		}
		if routeSmokeTests[entry.ContractTest] {
			t.Errorf("%s %q names the route smoke test %s; implemented entries need a behavioral contract test", entry.Kind, entry.RepowiseName, entry.ContractTest)
		}
	}
}

// routeSmokeTests only prove that routes run and emit well-formed output. They
// cannot back an implemented claim.
var routeSmokeTests = map[string]bool{
	"internal/cli.TestIntelligenceCLIAnnexBBehavioralContracts":  true,
	"internal/cli.TestIntelligenceCLIAnnexBRoutesExist":          true,
	"internal/mcp.TestIntelligenceToolsExecuteAllAnnexBAdapters": true,
}

func testFuncs(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("contract test package %s: %v", dir, err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				out[fn.Name.Name] = true
			}
		}
	}
	return out
}

func TestParityValidation_StatusRules(t *testing.T) {
	base := func() ParityManifest {
		m, err := LoadParityManifest()
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := base()
	for i := range m.MCP {
		if m.MCP[i].Status == ParityStatusImplemented {
			m.MCP[i].ContractTest = ""
			break
		}
	}
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "contract test") {
		t.Fatalf("implemented entry without contract test must fail validation, got %v", err)
	}
	m = base()
	for i := range m.CLI {
		if m.CLI[i].Status == ParityStatusPartial {
			m.CLI[i].Notes = " "
			break
		}
	}
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "missing behavior") {
		t.Fatalf("partial entry without notes must fail validation, got %v", err)
	}
	m = base()
	m.CLI = m.CLI[:len(m.CLI)-1]
	if err := m.Validate(); err == nil {
		t.Fatal("dropping a post-v0.47 entry must fail the inventory check")
	}
}

// OKF-27TJ9XVBF6DY REQ-505, REQ-506.
func TestParityLedger_PostV047EntriesAndRewiredTools(t *testing.T) {
	m, err := LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, e := range append(append([]ParityEntry(nil), m.CLI...), m.MCP...) {
		status[e.RepowiseName] = e.Status
	}
	for _, name := range []string{"overlap", "doc-drift", "set_finding_status", "workspace scan", "workspace set-default", "workspace diagnostics", "workspace check", "workspace metrics", "hook stats"} {
		if _, ok := status[name]; !ok {
			t.Errorf("post-v0.47 capability %q missing from the ledger", name)
		}
	}
	for _, name := range []string{"get_risk", "get_change_risk", "get_blast_radius", "get_dependency_path", "get_execution_flows"} {
		if status[name] != ParityStatusImplemented {
			t.Errorf("%s status = %q, want implemented", name, status[name])
		}
	}
}
