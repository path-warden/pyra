package httpapi

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/indexing"
	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// updateCompatGolden rewrites the HTTP compatibility goldens. Run it only
// when a task changes tool output on purpose, and say why in the commit:
//
//	go test ./internal/httpapi -run TestHTTPCompatGolden -update-compat-golden
var updateCompatGolden = flag.Bool("update-compat-golden", false, "rewrite internal/httpapi/testdata/compat-golden")

// volatileMeta matches the _meta fields that measure the run.
var volatileMeta = regexp.MustCompile(`"(timing_ms|index_age_seconds)":-?\d+`)

// TestHTTPCompatGolden pins every tools/call result of the HTTP /mcp face on
// the Go compatibility fixture, with none of task 14's flags
// (OKF-GRGF6NN9NVWE REQ-1104, task 14.4). The goldens were recorded from the
// code before task 14.1 (commit dc6154c), so a pass shows that the flags
// change no result when they are off. Each call runs twice (REQ-1604).
func TestHTTPCompatGolden(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	repo, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repo.WithAnalyzer(intelengine.New(root))
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Config{Repository: repo, Root: root, AuthToken: "secret", Logger: log.New(io.Discard, "", 0),
		OpenRepository: func(r string) (intelligence.Repository, error) { return intelligence.NewRepository(r) }})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"get_answer", map[string]any{"query": "store"}},
		{"get_context", map[string]any{"query": "store"}},
		{"get_symbol", map[string]any{"query": "Put"}},
		{"search_codebase", map[string]any{"query": "Put"}},
		{"get_risk", map[string]any{"targets": []any{"store/store.go", "store"}}},
		{"get_change_risk", map[string]any{"mode": "staged"}},
		{"get_why", map[string]any{"query": "store/store.go"}},
		{"get_overview", map[string]any{}},
		{"get_dead_code", map[string]any{}},
		{"get_health", map[string]any{}},
		{"list_repos", map[string]any{}},
		{"get_architecture", map[string]any{}},
		{"get_blast_radius", map[string]any{"target": "Put"}},
		{"get_dependency_path", map[string]any{"from": "Run", "to": "Put"}},
		{"get_execution_flows", map[string]any{}},
		{"generate_refactoring_code", map[string]any{}},
		{"get_conformance", map[string]any{}},
	} {
		t.Run(c.tool, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": c.tool, "arguments": c.args}})
			call := func() string {
				var answer struct {
					Result struct {
						Content []struct {
							Text string `json:"text"`
						} `json:"content"`
					} `json:"result"`
				}
				raw := postJSON(t, ts.Client(), ts.URL+"/mcp", string(body))
				if err := json.Unmarshal(raw, &answer); err != nil || len(answer.Result.Content) != 1 {
					t.Fatalf("%s: answer %s (%v)", c.tool, raw, err)
				}
				text := volatileMeta.ReplaceAllString(answer.Result.Content[0].Text, `"$1":0`)
				return string(testkit.RoundLongFloats([]byte(normalizeRoot(root, text))))
			}
			first := call()
			if second := call(); second != first {
				t.Fatalf("%s is not deterministic:\n--- first\n%s\n--- second\n%s", c.tool, first, second)
			}
			compareGolden(t, filepath.Join("testdata", "compat-golden", "go", c.tool+".json"), []byte(first))
		})
	}
}

// normalizeRoot replaces the per-run temporary root and the repository ID
// derived from it.
func normalizeRoot(root, text string) string {
	text = strings.ReplaceAll(text, indexing.RepositoryID(root), "$REPOSITORY_ID")
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		text = strings.ReplaceAll(text, indexing.RepositoryID(real), "$REPOSITORY_ID")
		text = strings.ReplaceAll(text, real, "$ROOT")
	}
	return strings.ReplaceAll(text, root, "$ROOT") + "\n"
}

func compareGolden(t *testing.T, path string, got []byte) {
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
