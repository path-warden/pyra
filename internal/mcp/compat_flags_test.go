package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/testkit"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
)

// flagServer serves root with opts: with an index, as compatIntelServer
// does, unless canon is set, in which case it serves the Canon context pack,
// as compatCanonServer does.
func flagServer(t *testing.T, root string, canon bool, opts ServerOptions) *Server {
	t.Helper()
	opts.BundleDir, opts.MaxResultChars = root, 1<<20
	if !canon {
		repo, err := intelligence.NewRepository(root)
		if err != nil {
			t.Fatal(err)
		}
		repo.WithAnalyzer(intelengine.New(root))
		if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
			t.Fatal(err)
		}
		opts.Repository, opts.ToolProfile = repo, "all"
	}
	s, err := NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func textOf(res *mcpapi.CallToolResult) string {
	text, _ := res.Content[0].(mcpapi.TextContent)
	return text.Text
}

// TestMCPServeFlagsGolden pins the output of each of task 14's flags, and of
// all three together, on both compatibility fixtures (OKF-GRGF6NN9NVWE
// REQ-1101 to REQ-1103, task 14.4): the sources of a tool that answers from
// the index, of one that analyzes the working tree, and of both get_context
// paths; the trust label and the notice; and an index_too_old refusal of an
// index that a later edit made stale. A consumer reads these shapes, so a
// change to them shows here. Each call runs twice (REQ-1604).
func TestMCPServeFlagsGolden(t *testing.T) {
	testkit.HermeticGit(t)
	manifest := ServerOptions{ContextManifest: true}
	untrusted := ServerOptions{UntrustedCanon: true}
	all := ServerOptions{ContextManifest: true, UntrustedCanon: true, MaxIndexAge: 3600}
	for _, fx := range serveFixtures {
		t.Run(fx.name, func(t *testing.T) {
			root := fx.build(t)
			servers := map[string]*Server{}
			server := func(canon bool, opts ServerOptions) *Server {
				key := fmt.Sprint(canon, opts.ContextManifest, opts.UntrustedCanon, opts.MaxIndexAge)
				if servers[key] == nil {
					servers[key] = flagServer(t, root, canon, opts)
				}
				return servers[key]
			}
			pin := func(golden string, s *Server, tool string, args map[string]any, refused bool) {
				t.Run(golden, func(t *testing.T) {
					call := func() string {
						res := callResult(t, s, tool, args)
						if res.IsError != refused || len(res.Content) == 0 {
							t.Fatalf("%s: isError=%v, want %v: %+v", tool, res.IsError, refused, res.Content)
						}
						text := volatileMeta.ReplaceAllString(textOf(res), `"$1": 0`)
						return string(testkit.RoundLongFloats([]byte(normalizeCompatRoot(root, text))))
					}
					first := call()
					if second := call(); second != first {
						t.Fatalf("%s is not deterministic:\n--- first\n%s\n--- second\n%s", tool, first, second)
					}
					compareMCPCompatGolden(t, filepath.Join("testdata", "compat-golden", fx.name, "flags", golden), []byte(first))
				})
			}
			for _, c := range []struct {
				golden string
				canon  bool
				opts   ServerOptions
				tool   string
				args   map[string]any
			}{
				{"manifest-search_codebase.json", false, manifest, "search_codebase", map[string]any{"query": fx.symbol}},
				{"manifest-get_blast_radius.json", false, manifest, "get_blast_radius", map[string]any{"target": fx.symbol}},
				{"manifest-get_context-intelligence.json", false, manifest, "get_context", map[string]any{"query": "store"}},
				{"manifest-get_context-canon.json", true, manifest, "get_context", map[string]any{"query": "store", "token_budget": float64(2000)}},
				{"untrusted-get_context-canon.json", true, untrusted, "get_context", map[string]any{"query": "store", "token_budget": float64(2000)}},
				{"untrusted-get_artifact.json", true, untrusted, "get_artifact", map[string]any{"id": fx.artifact}},
				{"all-get_context-canon.json", true, all, "get_context", map[string]any{"query": "store", "token_budget": float64(2000)}},
				{"all-search_codebase.json", false, all, "search_codebase", map[string]any{"query": fx.symbol}},
			} {
				pin(c.golden, server(c.canon, c.opts), c.tool, c.args, false)
			}

			// An edit after indexing makes the index stale, so the limit
			// refuses the call.
			f, err := os.OpenFile(filepath.Join(root, filepath.FromSlash(fx.file)), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = f.WriteString("\n// edited after indexing\n")
			_ = f.Close()
			pin("all-index_too_old.json", server(false, all), "search_codebase", map[string]any{"query": fx.symbol}, true)
		})
	}
}
