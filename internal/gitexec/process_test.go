package gitexec

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

// TestProcessContextStopsNewGit: after the process context ends, a git
// command fails without starting, and a command started after the context is
// removed runs as before.
func TestProcessContextStopsNewGit(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	SetProcessContext(ctx)
	t.Cleanup(func() { SetProcessContext(nil) })
	if _, err := (Runner{Dir: dir}).Output("rev-parse", "--git-dir"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	cmd, err := Runner{Dir: dir}.Command(context.Background(), "rev-parse", "--git-dir")
	if err == nil {
		if err = cmd.Run(); !errors.Is(err, context.Canceled) {
			t.Errorf("Command after the process context ended: err = %v, want context.Canceled", err)
		}
	}
	SetProcessContext(nil)
	if _, err := (Runner{Dir: dir}).Output("rev-parse", "--git-dir"); err != nil {
		t.Errorf("with the process context removed: %v", err)
	}
}
