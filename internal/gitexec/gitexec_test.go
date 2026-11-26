package gitexec

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestArgsPrefixHardeningAndDir(t *testing.T) {
	t.Setenv(SafeDirectoryEnv, "")
	got := strings.Join(Args("/repo", "rev-parse", "HEAD"), " ")
	want := "--no-pager -c core.fsmonitor=false -c core.hooksPath=" + os.DevNull + " -c core.pager=cat -c diff.external= " +
		"-c protocol.allow=never -c credential.helper= -c log.showSignature=false -c color.ui=never " +
		"-c diff.ignoreSubmodules=all --no-optional-locks -C /repo rev-parse HEAD"
	if got != want {
		t.Fatalf("Args:\n got %s\nwant %s", got, want)
	}
}

func TestArgsAddDiffFlagsAfterDiffingSubcommands(t *testing.T) {
	for _, sub := range []string{"diff", "log", "show"} {
		got := Args("", sub, "--name-only", "HEAD")
		tail := strings.Join(got[len(got)-5:], " ")
		if want := sub + " --no-ext-diff --no-textconv --name-only HEAD"; tail != want {
			t.Errorf("%s: tail = %q, want %q", sub, tail, want)
		}
	}
	got := Args("", "status", "--porcelain")
	if strings.Contains(strings.Join(got, " "), "--no-textconv") {
		t.Errorf("status must not get diff flags: %v", got)
	}
	if strings.Contains(strings.Join(Args("", "rev-parse"), " "), "-C") {
		t.Error("an empty Dir must not add -C")
	}
}

func TestArgsSafeDirectoryFromEnvironment(t *testing.T) {
	t.Setenv(SafeDirectoryEnv, "/srv/repo")
	if got := strings.Join(Args("/srv/repo", "status"), " "); !strings.Contains(got, "-c safe.directory=/srv/repo -C /srv/repo status") {
		t.Fatalf("Args = %s, want safe.directory before -C", got)
	}
}

func TestEnvironAllowlistsAndFixes(t *testing.T) {
	t.Setenv("GIT_INDEX_FILE", "/tmp/hook-index")
	t.Setenv("GIT_DIR", "/repo/.git")
	t.Setenv("LC_ALL", "C")
	t.Setenv("GIT_EXTERNAL_DIFF", "/evil")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor=/evil'")
	t.Setenv("GIT_SSH_COMMAND", "/evil")
	t.Setenv("PYRA_SECRET_TOKEN", "x")
	t.Setenv("GIT_CONFIG_GLOBAL", "/home/me/.gitconfig")
	env := map[string]string{}
	for _, kv := range Environ("GIT_INDEX_FILE=/tmp/override") {
		name, value, _ := strings.Cut(kv, "=")
		env[name] = value // later entries win, as they do for exec
	}
	for name, want := range map[string]string{
		"GIT_DIR": "/repo/.git", "LC_ALL": "C",
		"GIT_INDEX_FILE":      "/tmp/override",
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_TERMINAL_PROMPT": "0", "GIT_NO_LAZY_FETCH": "1", "GIT_OPTIONAL_LOCKS": "0",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	for _, dropped := range []string{"GIT_EXTERNAL_DIFF", "GIT_CONFIG_PARAMETERS", "GIT_SSH_COMMAND", "PYRA_SECRET_TOKEN"} {
		if _, ok := env[dropped]; ok {
			t.Errorf("%s must not reach git", dropped)
		}
	}
}

func TestEnvironPassesHookIndexThrough(t *testing.T) {
	t.Setenv("GIT_INDEX_FILE", "/repo/.git/next-index.lock")
	found := false
	for _, kv := range Environ() {
		if kv == "GIT_INDEX_FILE=/repo/.git/next-index.lock" {
			found = true
		}
	}
	if !found {
		t.Fatal("GIT_INDEX_FILE from a hook must pass through unchanged (REQ-204)")
	}
}

func TestOutputReturnsErrorWithStderrAndHint(t *testing.T) {
	if !Available() {
		t.Skip("git not available")
	}
	_, err := Runner{Dir: t.TempDir()}.Output("rev-parse", "HEAD")
	var gerr *Error
	if !errors.As(err, &gerr) {
		t.Fatalf("err = %T %v, want *gitexec.Error", err, err)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal("*gitexec.Error must unwrap to *exec.ExitError")
	}
	if gerr.Stderr == "" || !strings.Contains(err.Error(), "git rev-parse HEAD") {
		t.Fatalf("error lacks the command or stderr: %v", err)
	}
	hinted := (&Error{Args: []string{"status"}, Stderr: "fatal: detected dubious ownership in repository", Err: errors.New("exit status 128")}).Error()
	if !strings.Contains(hinted, SafeDirectoryEnv) {
		t.Fatalf("dubious-ownership error must name %s: %s", SafeDirectoryEnv, hinted)
	}
}

// TestImportsOnlyTheStandardLibrary keeps the package usable from the Canon
// authority path (REQ-1603).
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}",
		"github.com/chasedputnam/pyra/internal/gitexec").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep != "github.com/chasedputnam/pyra/internal/gitexec" {
			t.Errorf("gitexec must import only the standard library, found %s", dep)
		}
	}
}
