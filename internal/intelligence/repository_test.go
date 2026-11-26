package intelligence

import (
	"context"
	"github.com/chasedputnam/pyra/internal/indexing"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z")
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatalf("git %v: %v (%s)", args, e, b)
	}
}
func writeRepoFile(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, name)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}

func TestRepositoryRefreshPopulatesFactsAndReferenceGraph(t *testing.T) {
	root := t.TempDir()
	gitRun(t, root, "init")
	writeRepoFile(t, root, "main.go", "package main\nfunc Add(a int) int { return a }\nfunc Use() int { return Add(1) }\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "initial")
	r, e := NewRepository(root)
	if e != nil {
		t.Fatal(e)
	}
	res, e := r.Refresh(context.Background(), RefreshRequest{Full: true})
	if e != nil {
		t.Fatal(e)
	}
	if res.Updated != 1 {
		t.Fatalf("updated=%d", res.Updated)
	}
	snap, e := r.store.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.Files) != 1 || snap.Files[0].Source == "" || snap.Files[0].Metrics["functions"] < 2 {
		t.Fatalf("missing source/metrics: %+v", snap.Files)
	}
	if len(snap.Symbols) < 2 {
		t.Fatalf("missing symbols: %+v", snap.Symbols)
	}
	if snap.Git["available"] != true {
		t.Fatalf("missing git facts: %+v", snap.Git)
	}
	if len(snap.Graph) == 0 {
		t.Fatal("reference graph empty")
	}
}

func TestRepositoryIncrementalDeleteReuseAndEdges(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a.go", "package p\nfunc A(){ B() }\n")
	writeRepoFile(t, root, "b.go", "package p\nfunc B() {}\n")
	r, _ := NewRepository(root)
	if _, e := r.Refresh(context.Background(), RefreshRequest{Full: true, Revision: "one"}); e != nil {
		t.Fatal(e)
	}
	before, _ := r.store.Read(context.Background())
	var oldB indexing.FileFact
	for _, f := range before.Files {
		if f.Path == "b.go" {
			oldB = f
		}
	}
	if len(before.Graph) == 0 {
		t.Fatal("initial reference edge missing")
	}
	writeRepoFile(t, root, "a.go", "package p\nfunc A2(){ B() }\n")
	writeRepoFile(t, root, "c.go", "package p\nfunc C() {}\n")
	if _, e := r.Refresh(context.Background(), RefreshRequest{Paths: []string{"a.go", "c.go"}, Revision: "two"}); e != nil {
		t.Fatal(e)
	}
	after, e := r.store.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, f := range after.Files {
		if f.Path == "b.go" {
			found = true
			if f.Digest != oldB.Digest {
				t.Fatal("unaffected file changed")
			}
		}
	}
	if !found {
		t.Fatal("unaffected file missing")
	}
	if e := os.Remove(filepath.Join(root, "b.go")); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Refresh(context.Background(), RefreshRequest{Paths: []string{"b.go"}, Revision: "three"}); e != nil {
		t.Fatal(e)
	}
	after, e = r.store.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	for _, f := range after.Files {
		if f.Path == "b.go" {
			t.Fatal("deleted file retained")
		}
	}
	for _, s := range after.Symbols {
		if s.Name == "B" && s.Definition {
			t.Fatal("deleted definition retained")
		}
	}
	if len(after.Graph) != 0 {
		t.Fatalf("deleted edge retained: %+v", after.Graph)
	}
}

func TestRepositoryRootSymlinkAndAuthorityUntouched(t *testing.T) {
	real := t.TempDir()
	writeRepoFile(t, real, "x.go", "package x\nfunc X() {}\n")
	writeRepoFile(t, real, ".okf/keep", "authority")
	writeRepoFile(t, real, "canon/keep", "canonical")
	a, _ := os.ReadFile(filepath.Join(real, ".okf/keep"))
	c, _ := os.ReadFile(filepath.Join(real, "canon/keep"))
	link := filepath.Join(t.TempDir(), "link")
	if e := os.Symlink(real, link); e != nil {
		t.Fatal(e)
	}
	r, e := NewRepository(link)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = r.Refresh(context.Background(), RefreshRequest{Full: true}); e != nil {
		t.Fatal(e)
	}
	aa, _ := os.ReadFile(filepath.Join(real, ".okf/keep"))
	cc, _ := os.ReadFile(filepath.Join(real, "canon/keep"))
	if string(a) != string(aa) || string(c) != string(cc) {
		t.Fatal("authority or canonical files changed")
	}
}

func TestRepositoryFreshnessDirtyAndWatcherCancellation(t *testing.T) {
	root := t.TempDir()
	gitRun(t, root, "init")
	writeRepoFile(t, root, "x.go", "package x\nfunc X() {}\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "initial")
	r, _ := NewRepository(root)
	if _, e := r.Refresh(context.Background(), RefreshRequest{Full: true}); e != nil {
		t.Fatal(e)
	}
	writeRepoFile(t, root, "x.go", "package x\nfunc Y() {}\n")
	st, e := r.Status(context.Background(), StatusRequest{})
	if e != nil {
		t.Fatal(e)
	}
	if st.Freshness != FreshnessStale {
		t.Fatalf("dirty repository freshness=%v", st.Freshness)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := r.Watch(ctx, time.Millisecond); e == nil || !strings.Contains(e.Error(), "canceled") {
		t.Fatalf("watch cancellation=%v", e)
	}
}
func TestRepositoryQueryModesAreBoundedAndReadOnly(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "a.go", "package p\nfunc A() {\n\tB()\n}\nfunc B() {}\n")
	r, e := NewRepository(root)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = r.Refresh(context.Background(), RefreshRequest{Full: true, Revision: "fixed"}); e != nil {
		t.Fatal(e)
	}
	before, e := r.store.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	modes := []string{"get_answer", "get_symbol", "search_codebase", "get_why", "get_overview", "list_repos", "get_architecture", "generate_refactoring_code", "get_conformance", "get_context", "get_health", "get_dead_code", "costs"}
	for _, mode := range modes {
		text := "A"
		q, e := r.Query(context.Background(), QueryRequest{Mode: mode, Text: text, Page: Page{Limit: 2}, Limits: Limits{MaxDepth: 8}})
		if e != nil {
			t.Fatalf("%s: %v", mode, e)
		}
		if q.Provenance.Revision != "fixed" {
			t.Fatalf("%s lost provenance", mode)
		}
		if len(q.Items) == 0 {
			t.Fatalf("%s returned no structured result", mode)
		}
		for _, item := range q.Items {
			if len(item.Evidence) == 0 || item.Authority == "" || item.Freshness == "" {
				t.Fatalf("%s returned uncited item: %+v", mode, item)
			}
		}
		switch mode {
		case "get_answer":
			if !strings.Contains(q.Items[0].Summary, "retrieval_quality=") || len(q.Items[0].Evidence) == 0 {
				t.Fatalf("answer is not synthesized and cited: %+v", q.Items[0])
			}
		case "generate_refactoring_code":
			if !strings.HasPrefix(q.Items[0].Summary, "--- a/") || !strings.Contains(q.Items[0].Summary, "\n+++ b/") {
				t.Fatalf("refactoring result is not a unified diff: %q", q.Items[0].Summary)
			}
		case "list_repos":
			if !strings.HasPrefix(q.Items[0].ID, "repository:") {
				t.Fatalf("repository list item = %+v", q.Items[0])
			}
		}
	}
	after, e := r.store.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(before.Files) != len(after.Files) || len(before.Graph) != len(after.Graph) {
		t.Fatal("query mutated snapshot")
	}
	if _, e := r.Query(context.Background(), QueryRequest{Mode: "not-a-mode"}); e == nil {
		t.Fatal("unsupported mode accepted")
	}
}

// TestRefactoringListingRefusesUnsafeDeletions proves the snapshot deletion
// listing proposes only free functions: methods, runtime protocol methods,
// and decorated functions are never offered (OKF-GZQ0FA2VP32F REQ-301,
// REQ-304).
func TestRefactoringListingRefusesUnsafeDeletions(t *testing.T) {
	root := t.TempDir()
	src := "class Point:\n    def __repr__(self):\n        return 'p'\n\n    def area(self):\n        return 0\n\n\n@app.route('/x')\ndef handler():\n    return 1\n\n\ndef orphan():\n    return 2\n"
	if err := os.WriteFile(filepath.Join(root, "a.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Refresh(context.Background(), RefreshRequest{Full: true, Revision: "fixed"}); err != nil {
		t.Fatal(err)
	}
	q, err := r.Query(context.Background(), QueryRequest{Mode: "generate_refactoring_code", Page: Page{Limit: 50}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range q.Items {
		names = append(names, it.Symbol)
	}
	if strings.Join(names, ",") != "orphan" {
		t.Errorf("only the free function may be proposed for deletion, got %v", names)
	}
}
