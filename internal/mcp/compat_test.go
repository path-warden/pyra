package mcp

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/indexing"
	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/testkit"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
)

// updateCompatGolden rewrites the MCP compatibility goldens. Run it only when a
// task changes tool output on purpose, and say why in the commit:
//
//	go test ./internal/mcp -run TestMCPCompatGolden -update-compat-golden
var updateCompatGolden = flag.Bool("update-compat-golden", false, "rewrite internal/mcp/testdata/compat-golden")

// volatileMeta matches the _meta fields that measure the run rather than the
// repository. They are zeroed in place, so the rest of the bytes stay pinned.
var volatileMeta = regexp.MustCompile(`"(timing_ms|index_age_seconds)": -?\d+`)

// TestMCPCompatGolden pins the results of the MCP tools that the Sidekick
// integration work touches (get_context, get_change_risk, get_blast_radius) on
// the testkit repositories with full history (OKF-GRGF6NN9NVWE REQ-1104,
// REQ-1601). get_context is pinned on both of its paths: the intelligence path,
// when the server has a repository, and the Canon-first pack, when it does not.
// Each call runs twice, and both results must match (REQ-1604).
func TestMCPCompatGolden(t *testing.T) {
	testkit.HermeticGit(t)
	fixtures := []struct {
		name   string
		build  func(testing.TB) string
		symbol string
	}{
		{"go", testkit.CompatGoRepo, "Put"},
		{"java-gradle", testkit.CompatJavaGradleRepo, "put"},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			root := fx.build(t)
			intel := compatIntelServer(t, root)
			canon := compatCanonServer(t, root)
			calls := []struct {
				golden string
				server *Server
				tool   string
				args   map[string]any
			}{
				{"get_change_risk-staged.json", intel, "get_change_risk", map[string]any{"mode": "staged"}},
				{"get_change_risk-head.json", intel, "get_change_risk", map[string]any{"mode": "commit", "ref": "HEAD"}},
				{"get_blast_radius.json", intel, "get_blast_radius", map[string]any{"target": fx.symbol}},
				{"get_context-intelligence.json", intel, "get_context", map[string]any{"query": "store"}},
				{"get_context-canon.json", canon, "get_context", map[string]any{"query": "store", "token_budget": float64(2000)}},
			}
			for _, c := range calls {
				t.Run(c.golden, func(t *testing.T) {
					call := func() string {
						text := volatileMeta.ReplaceAllString(callCompatTool(t, c.server, c.tool, c.args), `"$1": 0`)
						return string(testkit.RoundLongFloats([]byte(normalizeCompatRoot(root, text))))
					}
					first := call()
					if second := call(); second != first {
						t.Fatalf("%s %v is not deterministic:\n--- first\n%s\n--- second\n%s", c.tool, c.args, first, second)
					}
					compareMCPCompatGolden(t, filepath.Join("testdata", "compat-golden", fx.name, c.golden), []byte(first))
				})
			}
		})
	}
}

// compatIntelServer serves root with an indexed intelligence repository, as
// `pyra serve` does when the repository has been indexed.
func compatIntelServer(t *testing.T, root string) *Server {
	t.Helper()
	repo, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repo.WithAnalyzer(intelengine.New(root))
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: repo, MaxResultChars: 1 << 20, ToolProfile: "all"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// compatCanonServer serves root with no intelligence repository, so
// get_context returns the Canon-first context pack.
func compatCanonServer(t *testing.T, root string) *Server {
	t.Helper()
	s, err := NewServer(ServerOptions{BundleDir: root, MaxResultChars: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// callCompatTool calls a registered tool through its MCP handler and returns
// the text of its result.
func callCompatTool(t *testing.T, s *Server, name string, args map[string]any) string {
	t.Helper()
	tool := s.mcpServer.GetTool(name)
	if tool == nil {
		t.Fatalf("tool %s not registered", name)
	}
	req := mcpapi.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	res, err := tool.Handler(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s returned no content", name)
	}
	text, ok := res.Content[0].(mcpapi.TextContent)
	if !ok {
		t.Fatalf("%s returned %T, want text content", name, res.Content[0])
	}
	if res.IsError {
		t.Fatalf("%s returned an error result: %s", name, text.Text)
	}
	return text.Text
}

// normalizeCompatRoot replaces the per-run temporary root, and the repository
// ID derived from it, so goldens do not depend on the temporary directory.
func normalizeCompatRoot(root, text string) string {
	text = strings.ReplaceAll(text, indexing.RepositoryID(root), "$REPOSITORY_ID")
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		text = strings.ReplaceAll(text, indexing.RepositoryID(real), "$REPOSITORY_ID")
		text = strings.ReplaceAll(text, real, "$ROOT")
	}
	return strings.ReplaceAll(text, root, "$ROOT") + "\n"
}

func compareMCPCompatGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *updateCompatGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run with -update-compat-golden only for an approved output change): %v", path, err)
	}
	if string(want) != string(got) {
		t.Fatalf("output drifted from %s\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}
