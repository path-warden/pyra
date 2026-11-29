package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
)

// limitedServer indexes root and serves it under --max-index-age maxAge.
func limitedServer(t *testing.T, root string, maxAge int64) *Server {
	t.Helper()
	repo, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repo.WithAnalyzer(intelengine.New(root))
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: repo, MaxResultChars: 1 << 20, ToolProfile: "all", MaxIndexAge: maxAge})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func ageIndex(t *testing.T, root string, d time.Duration) {
	t.Helper()
	old := time.Now().Add(-d)
	if err := os.Chtimes(statepath.Intelligence(root, "manifest.json"), old, old); err != nil {
		t.Fatal(err)
	}
}

// callResult calls a tool through its MCP handler and returns the result.
func callResult(t *testing.T, s *Server, name string, args map[string]any) *mcpapi.CallToolResult {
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
	return res
}

// refusedBody decodes an index_too_old error result.
type refusedBody struct {
	Error struct {
		Code               string `json:"code"`
		Message            string `json:"message"`
		MaxIndexAgeSeconds int64  `json:"max_index_age_seconds"`
	} `json:"error"`
	Meta intelligence.IndexFreshness `json:"_meta"`
}

func refused(t *testing.T, res *mcpapi.CallToolResult) (refusedBody, bool) {
	t.Helper()
	var body refusedBody
	if !res.IsError || len(res.Content) == 0 {
		return body, false
	}
	text, _ := res.Content[0].(mcpapi.TextContent)
	if err := json.Unmarshal([]byte(text.Text), &body); err != nil {
		t.Fatalf("error result is not the index_too_old body: %v\n%s", err, text.Text)
	}
	return body, body.Error.Code == intelligence.CodeIndexTooOld
}

// limitedCalls are the intelligence calls the limit covers: tools that read
// the index, tools that analyze the working tree, the index-backed legacy
// tools, and a refactoring patch.
var limitedCalls = []struct {
	tool string
	args map[string]any
}{
	{"search_codebase", map[string]any{"query": "Put"}},
	{"get_blast_radius", map[string]any{"target": "Put"}},
	{"get_change_risk", map[string]any{"mode": "staged"}},
	{"get_context", map[string]any{"query": "store"}},
	{"get_health", map[string]any{}},
	{"get_dead_code", map[string]any{}},
	{"generate_refactoring_code", map[string]any{"plan_id": "proposal:go:store/store.go#Delete@11"}},
}

// TestMaxIndexAgeRefusesEveryIntelligenceTool (OKF-GRGF6NN9NVWE REQ-1102):
// under --max-index-age, every intelligence tool answers while the index is
// current, and returns an index_too_old error result instead of data once the
// index is older than the limit or no longer matches the working tree.
func TestMaxIndexAgeRefusesEveryIntelligenceTool(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := limitedServer(t, root, 3600)
	for _, c := range limitedCalls {
		if body, ok := refused(t, callResult(t, s, c.tool, c.args)); ok {
			t.Errorf("%s refused a current index: %+v", c.tool, body)
		}
	}

	ageIndex(t, root, 2*time.Hour)
	for _, c := range limitedCalls {
		body, ok := refused(t, callResult(t, s, c.tool, c.args))
		if !ok || body.Error.MaxIndexAgeSeconds != 3600 || body.Meta.IndexAgeSeconds < 7200 || !strings.Contains(body.Error.Message, "seconds old") {
			t.Errorf("%s on an old index: refused=%v %+v", c.tool, ok, body)
		}
	}

	// A fresh age does not help an index of another revision.
	ageIndex(t, root, 0)
	f, err := os.OpenFile(filepath.Join(root, "app", "app.go"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n// edited after indexing\n")
	_ = f.Close()
	for _, c := range limitedCalls {
		body, ok := refused(t, callResult(t, s, c.tool, c.args))
		if !ok || !body.Meta.Stale || !strings.Contains(body.Error.Message, "not the working tree") {
			t.Errorf("%s on a stale index: refused=%v %+v", c.tool, ok, body)
		}
	}
}

// TestMaxIndexAgeOffByDefault (REQ-1104): without the limit, an old and stale
// index still answers, and the Canon pack, which reads no index, answers
// under the limit.
func TestMaxIndexAgeOffByDefault(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := limitedServer(t, root, 0)
	ageIndex(t, root, 2*time.Hour)
	for _, c := range limitedCalls {
		if res := callResult(t, s, c.tool, c.args); res.IsError {
			t.Errorf("%s refused without a limit: %+v", c.tool, res.Content)
		}
	}
	canon, err := NewServer(ServerOptions{BundleDir: root, MaxResultChars: 1 << 20, MaxIndexAge: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = canon.Close() })
	// Without an intelligence repository there is no index to check: the
	// Canon pack and the bundle's own health and dead-code tools answer.
	for _, tool := range []string{"get_context", "get_health", "get_dead_code"} {
		res := callResult(t, canon, tool, map[string]any{"query": "store"})
		for _, c := range res.Content {
			if text, ok := c.(mcpapi.TextContent); ok && strings.Contains(text.Text, intelligence.CodeIndexTooOld) {
				t.Errorf("%s was refused on a server without an index: %s", tool, text.Text)
			}
		}
	}
}
