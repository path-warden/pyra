package intelligence

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func freshnessGit(t *testing.T, root string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// A freshly published snapshot must report fresh even though publishing
// creates the untracked .pyra/ directory (OKF-27TJ9XVBF6DY REQ-403). Real
// working-tree changes must still make it stale.
func TestStatus_FreshAfterFirstIndexStaleAfterRealChange(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	freshnessGit(t, root, "init")
	freshnessGit(t, root, "add", ".")
	freshnessGit(t, root, "commit", "-m", "seed")

	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Refresh(context.Background(), RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	st, err := r.Status(context.Background(), StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Freshness != FreshnessFresh {
		t.Fatalf("fresh index reported %s: %v", st.Freshness, st.Warnings)
	}

	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ = r.Status(context.Background(), StatusRequest{}); st.Freshness != FreshnessStale {
		t.Fatalf("an untracked source file must make the index stale, got %s", st.Freshness)
	}
}
