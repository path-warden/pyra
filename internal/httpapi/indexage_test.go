package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestHTTPMCPMaxIndexAge (OKF-GRGF6NN9NVWE REQ-1102): on the HTTP /mcp face,
// a tool call on an index older than MaxIndexAge is a tool error result with
// code index_too_old, for an intelligence tool and for the index-backed
// get_context alike, and the tool does not run. Without the limit it answers.
func TestHTTPMCPMaxIndexAge(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backend, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(statepath.Intelligence(root, "manifest.json"), old, old); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_risk", "get_context"} {
		for _, limit := range []int64{0, 3600} {
			ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret", Root: root, MaxIndexAge: limit})
			ran := false
			repo.query = func(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
				ran = true
				return intelligence.QueryResult{Operation: intelligence.OperationQuery}, nil
			}
			raw := postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":{"query":"a"}}}`)
			ts.Close()
			var called struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			if err := json.Unmarshal(raw, &called); err != nil {
				t.Fatal(err)
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.Unmarshal([]byte(called.Result.Content[0].Text), &body)
			refused := called.Result.IsError && body.Error.Code == intelligence.CodeIndexTooOld
			if refused != (limit > 0) || ran == refused {
				t.Errorf("%s with MaxIndexAge=%d: refused=%v ran=%v\n%s", tool, limit, refused, ran, raw)
			}
		}
	}
}
