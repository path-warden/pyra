package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestHTTPMCPContextManifest (OKF-GRGF6NN9NVWE REQ-1101, REQ-1104): with
// ContextManifest, a tools/call result on the HTTP /mcp face lists its
// sources in _meta.sources; without it, it lists none.
func TestHTTPMCPContextManifest(t *testing.T) {
	root := t.TempDir()
	content := []byte("package a\n")
	if err := os.WriteFile(filepath.Join(root, "a.go"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	for _, manifest := range []bool{false, true} {
		ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret", Root: root, ContextManifest: manifest})
		repo.query = func(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
			return intelligence.QueryResult{
				Operation:  intelligence.OperationQuery,
				Items:      []intelligence.QueryItem{{ID: "risk:a.go", Path: "a.go", Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}},
				Provenance: intelligence.Provenance{Source: "live_analysis", Revision: "live-rev", Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh},
			}, nil
		}
		raw := postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_risk","arguments":{"targets":["a.go"]}}}`)
		ts.Close()
		var called struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &called); err != nil {
			t.Fatal(err)
		}
		var env intelligence.ToolEnvelope
		if err := json.Unmarshal([]byte(called.Result.Content[0].Text), &env); err != nil {
			t.Fatal(err)
		}
		var want []intelligence.SourceRef
		if manifest {
			want = []intelligence.SourceRef{{Kind: intelligence.SourceFile, Path: "a.go", Revision: "live-rev", SHA256: hex.EncodeToString(sum[:])}}
		}
		if !reflect.DeepEqual(env.Meta.Sources, want) {
			t.Errorf("ContextManifest=%v: sources %+v, want %+v", manifest, env.Meta.Sources, want)
		}
	}
}

// TestHTTPIndexToolsContextManifest: get_context, get_health, and
// get_dead_code on the HTTP /mcp face answer from the index without an
// envelope, so with ContextManifest they gain a top-level sources list.
func TestHTTPIndexToolsContextManifest(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	root := t.TempDir()
	content := []byte("package a\n\nfunc Alpha() {}\n")
	if err := os.WriteFile(filepath.Join(root, "a.go"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	backend, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Refresh(context.Background(), intelligence.RefreshRequest{Full: true, Revision: "indexed-rev"}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	for _, tool := range []string{"get_context", "get_health", "get_dead_code"} {
		for _, manifest := range []bool{false, true} {
			ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret", Root: root, ContextManifest: manifest})
			repo.query = func(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
				return intelligence.QueryResult{Operation: intelligence.OperationQuery, Items: []intelligence.QueryItem{{ID: "x", Path: "a.go"}}, Provenance: intelligence.Provenance{Source: "snapshot"}}, nil
			}
			raw := postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":{"query":"Alpha"}}}`)
			ts.Close()
			var called struct {
				Result struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			if err := json.Unmarshal(raw, &called); err != nil {
				t.Fatal(err)
			}
			var got intelligence.SourcedResult
			if err := json.Unmarshal([]byte(called.Result.Content[0].Text), &got); err != nil {
				t.Fatal(err)
			}
			var want []intelligence.SourceRef
			if manifest {
				want = []intelligence.SourceRef{{Kind: intelligence.SourceFile, Path: "a.go", Revision: "indexed-rev", SHA256: hex.EncodeToString(sum[:])}}
			}
			if !reflect.DeepEqual(got.Sources, want) {
				t.Errorf("%s with ContextManifest=%v: sources %+v, want %+v", tool, manifest, got.Sources, want)
			}
		}
	}
}
