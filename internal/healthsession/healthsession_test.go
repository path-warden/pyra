package healthsession

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestStateKeyTracksContent proves the key changes when an already-modified
// file is edited again and when the triage file changes, not only when the
// set of changed files does (OKF-GZQ0FA2VP32F REQ-304).
func TestStateKeyTracksContent(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(rel, content string, age time.Duration) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		_ = os.Chtimes(p, at, at)
	}
	write("a.go", "package p\n", time.Hour)
	run("init", "-q")
	run("add", ".")
	run("commit", "-q", "-m", "seed")
	write("a.go", "package p\n\nfunc A() {}\n", 30*time.Minute)
	k1 := StateKey(root)
	if k1 != StateKey(root) {
		t.Fatal("the key must be stable for an unchanged tree")
	}
	write("a.go", "package p\n\nfunc A() {}\nfunc B() {}\n", 0)
	k2 := StateKey(root)
	if k2 == k1 {
		t.Error("editing an already-modified file must change the key")
	}
	write(".pyra/intelligence/triage.json", "{}", 0)
	if StateKey(root) == k2 {
		t.Error("a triage change must change the key")
	}
}
