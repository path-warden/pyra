//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestRequireTimeoutThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1303): a run that
// takes longer than --timeout stops the git process it is waiting on and
// exits with status 2, with no verdict and nothing left behind. A git stub
// passes every call to git except diff, which records its process ID and
// sleeps, so the deadline falls after the trusted Canon was materialized.
func TestRequireTimeoutThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	r := testkit.NewGitRepo(t)
	base := r.Commit("seed", map[string]string{"canon/.keep": "", "a.go": "package a\n"})
	head := r.Commit("change", map[string]string{"a.go": "package a // b\n"})
	dir := t.TempDir()
	stubs := filepath.Join(dir, "bin")
	pidFile := filepath.Join(dir, "pid")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = diff ]; then echo $$ > '" + pidFile + "'; exec /bin/sleep 60; fi\ndone\nexec '" + realGit + "' \"$@\"\n"
	if err := os.MkdirAll(stubs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubs, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(dir, "payload.json")
	body := `{"schema": "pyra.require/v1", "repo": "` + r.Root + `", "base": "` + base + `", "head": "` + head + `", "canon_ref": "` + base + `"}`
	if err := os.WriteFile(payload, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stdout.String(), stderr.String()
	}

	start := time.Now()
	code, out, errOut := run("require", "--payload", payload, "--timeout", "10s")
	elapsed := time.Since(start)
	if code != 2 || out != "" || !strings.Contains(errOut, "timed out after 10s") {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 2, no verdict, and the timeout", code, out, errOut)
	}
	if elapsed > 40*time.Second {
		t.Errorf("require took %s with a 10s timeout", elapsed)
	}
	if strings.Contains(errOut, "not removed") {
		t.Errorf("the timed-out run left temporary paths:\n%s", errOut)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the slow git diff never ran: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the slow git process outlived require")
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--timeout", "0s"}, "--timeout must be more than zero"},
		{[]string{"--timeout", "-1s"}, "--timeout must be more than zero"},
		{[]string{"--timeout", "soon"}, `invalid argument "soon"`},
		{[]string{"--no-such-flag"}, "unknown flag"},
		{[]string{"extra-argument"}, "takes no arguments"},
	} {
		if code, out, errOut := run(append([]string{"require", "--payload", payload}, c.args...)...); code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want 2, nothing, and %q", c.args, code, out, errOut, c.want)
		}
	}
}
