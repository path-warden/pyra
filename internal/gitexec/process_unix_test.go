//go:build unix

package gitexec

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// slowGit puts a git on PATH that records its process ID in the returned file
// and then sleeps in the same process for 30 seconds.
func slowGit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	script := "#!/bin/sh\necho $$ > '" + pidFile + "'\nexec /bin/sleep 30\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return pidFile
}

// alive reports whether the process whose ID is in pidFile still runs.
func alive(t *testing.T, pidFile string) bool {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the stub never ran: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return syscall.Kill(pid, 0) == nil
}

// TestProcessContextKillsRunningGit (OKF-GRGF6NN9NVWE REQ-1303): when the
// process context ends, a git command that is running is killed, although its
// caller passed no context.
func TestProcessContextKillsRunningGit(t *testing.T) {
	pidFile := slowGit(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	SetProcessContext(ctx)
	t.Cleanup(func() { SetProcessContext(nil) })
	start := time.Now()
	_, err := Runner{Dir: t.TempDir()}.Output("status")
	if err == nil {
		t.Fatal("a killed git command succeeded")
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Errorf("the command returned after %s, want soon after the 2s deadline", elapsed)
	}
	if alive(t, pidFile) {
		t.Error("the git process is still running")
	}
}

// TestProcessContextAlsoHonorsTheCallersContext: a caller's own deadline still
// ends a command while a process context is set.
func TestProcessContextAlsoHonorsTheCallersContext(t *testing.T) {
	pidFile := slowGit(t)
	SetProcessContext(context.Background())
	t.Cleanup(func() { SetProcessContext(nil) })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := (Runner{Dir: t.TempDir()}).OutputContext(ctx, "status"); err == nil {
		t.Fatal("a killed git command succeeded")
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Errorf("the command returned after %s", elapsed)
	}
	if alive(t, pidFile) {
		t.Error("the git process is still running")
	}
}

// TestProcessContextDoesNotWaitForHeldPipes: a killed git whose child still
// holds its output pipe returns within processWaitDelay, not when the child
// exits. The hang is in the filter probe, then, with the probe passed to git,
// in the command itself.
func TestProcessContextDoesNotWaitForHeldPipes(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	for _, hangOn := range []string{"config", "status"} {
		t.Run(hangOn, func(t *testing.T) {
			dir := t.TempDir()
			child := filepath.Join(dir, "child")
			script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = " + hangOn + " ]; then /bin/sleep 30 & echo $! > '" + child + "'; exec /bin/sleep 30; fi\ndone\nexec '" + realGit + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Cleanup(func() {
				if data, err := os.ReadFile(child); err == nil {
					if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
						_ = syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			SetProcessContext(ctx)
			t.Cleanup(func() { SetProcessContext(nil) })
			start := time.Now()
			if _, err := (Runner{Dir: t.TempDir()}).Output("status"); err == nil {
				t.Fatal("a killed git command succeeded")
			}
			if elapsed := time.Since(start); elapsed > 15*time.Second {
				t.Errorf("returned after %s: it waited for the child holding the pipe", elapsed)
			}
			if _, err := os.Stat(child); err != nil {
				t.Fatalf("the stub did not hang on %s: %v", hangOn, err)
			}
		})
	}
}
