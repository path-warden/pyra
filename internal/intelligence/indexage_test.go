package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// agedIndex commits and indexes a small repository and returns its backend.
func agedIndex(t *testing.T) (*RepositoryBackend, string) {
	t.Helper()
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	repo := testkit.NewGitRepo(t)
	repo.Commit("seed", map[string]string{"a/a.go": "package a\n\nfunc Alpha() {}\n"})
	r, err := NewRepository(repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, r, RefreshRequest{Full: true})
	return r, repo.Root
}

// age sets the index's manifest back by d.
func age(t *testing.T, root string, d time.Duration) {
	t.Helper()
	old := time.Now().Add(-d)
	if err := os.Chtimes(statepath.Intelligence(root, "manifest.json"), old, old); err != nil {
		t.Fatal(err)
	}
}

func refusal(t *testing.T, err error) *IndexTooOldError {
	t.Helper()
	var e *IndexTooOldError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want an *IndexTooOldError", err)
	}
	return e
}

// TestCheckIndexAge (OKF-GRGF6NN9NVWE REQ-1102): a current index passes; a
// missing index, an index of another revision than the working tree, and an
// index older than the limit are refused; no limit checks nothing.
func TestCheckIndexAge(t *testing.T) {
	ctx := context.Background()
	r, root := agedIndex(t)
	if err := CheckIndexAge(ctx, r, root, 3600); err != nil {
		t.Fatalf("a current index was refused: %v", err)
	}

	age(t, root, 2*time.Hour)
	e := refusal(t, CheckIndexAge(ctx, r, root, 3600))
	if !strings.Contains(e.Message, "more than --max-index-age 3600") || e.Freshness.IndexAgeSeconds < 7200 || e.MaxAgeSeconds != 3600 {
		t.Errorf("age refusal = %+v", e)
	}
	if err := CheckIndexAge(ctx, r, root, 3*3600); err != nil {
		t.Errorf("a limit above the age refused: %v", err)
	}
	if err := CheckIndexAge(ctx, r, root, 0); err != nil {
		t.Errorf("no limit refused: %v", err)
	}

	writeTree(t, root, map[string]string{"a/a.go": "package a\n\nfunc Alpha() { Beta() }\n"})
	e = refusal(t, CheckIndexAge(ctx, r, root, 3*3600))
	if !e.Freshness.Stale || !strings.Contains(e.Message, "not the working tree") || e.Freshness.IndexedRevision == "" || e.Freshness.LiveHead == "" {
		t.Errorf("stale refusal = %+v", e)
	}

	if err := r.store.Remove(); err != nil {
		t.Fatal(err)
	}
	e = refusal(t, CheckIndexAge(ctx, r, root, 3600))
	if !strings.Contains(e.Message, "no index") {
		t.Errorf("missing-index refusal = %+v", e)
	}
}

// TestIndexTooOldBody: the error result carries the code, the message, the
// limit, and the index's freshness.
func TestIndexTooOldBody(t *testing.T) {
	e := &IndexTooOldError{Message: "m", MaxAgeSeconds: 60, Freshness: IndexFreshness{IndexedRevision: "r", LiveHead: "h", Stale: true, IndexAgeSeconds: 61}}
	b, err := json.Marshal(e.Body())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"error":{"code":"index_too_old","message":"m","max_index_age_seconds":60},"_meta":{"indexed_revision":"r","live_head":"h","stale":true,"index_age_seconds":61}}`
	if string(b) != want {
		t.Errorf("body %s\nwant %s", b, want)
	}
}

// countingRepo records whether a tool ran.
type countingRepo struct {
	Repository
	queries int
}

func (c *countingRepo) Query(ctx context.Context, q QueryRequest) (QueryResult, error) {
	c.queries++
	return c.Repository.Query(ctx, q)
}

// TestCallToolWithRefusesBeforeTheTool: a refused call never runs the tool,
// and a call under a limit it meets reports the same freshness as one with no
// limit.
func TestCallToolWithRefusesBeforeTheTool(t *testing.T) {
	ctx := context.Background()
	r, root := agedIndex(t)
	repo := &countingRepo{Repository: r}
	spec, _ := ToolSpecByName("search_codebase")
	args := map[string]any{"query": "Alpha"}

	limited, err := CallToolWith(ctx, repo, root, spec, args, CallOptions{MaxIndexAge: 3600})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := CallTool(ctx, repo, root, spec, args)
	if err != nil {
		t.Fatal(err)
	}
	if limited.Meta.IndexedRevision != plain.Meta.IndexedRevision || limited.Meta.LiveHead != plain.Meta.LiveHead || limited.Meta.Stale != plain.Meta.Stale || limited.Meta.IndexedRevision == "" {
		t.Errorf("freshness under the limit %+v, without it %+v", limited.Meta, plain.Meta)
	}

	age(t, root, 2*time.Hour)
	repo.queries = 0
	_, err = CallToolWith(ctx, repo, root, spec, args, CallOptions{MaxIndexAge: 3600})
	_ = refusal(t, err)
	if repo.queries != 0 {
		t.Errorf("the refused call ran the tool %d time(s)", repo.queries)
	}
	if _, err := CallTool(ctx, repo, root, spec, args); err != nil {
		t.Errorf("without a limit, an old index was refused: %v", err)
	}
}
