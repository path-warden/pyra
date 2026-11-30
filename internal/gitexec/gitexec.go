// Package gitexec is the one way Pyra starts git (OKF-GRGF6NN9NVWE
// Requirement 2). Every git process it starts has system and global git
// configuration disabled; hooks, the file-system monitor, external diff
// drivers, textconv filters, pagers, and credential helpers turned off;
// transport protocols and lazy fetching of missing objects disabled; and an
// environment built from an allowlist instead of inherited.
//
// Pyra reads repositories that an agent or another untrusted author may have
// written, sometimes as a more privileged user than that author. A repository's
// own configuration must not be able to make one of Pyra's reads run a
// command, reach the network, or change what Pyra parses.
//
// The package imports only the standard library, so the Canon authority path
// (internal/canon/...) may use it without gaining a dependency the
// architecture test forbids (REQ-1603).
package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// SafeDirectoryEnv names the environment variable whose value Pyra passes to git
// as `-c safe.directory=<value>`. Global configuration is disabled, so a
// safe.directory entry in ~/.gitconfig no longer applies; a user who runs Pyra
// on a repository owned by another account sets this instead. Git honors
// safe.directory on the command line, and never from the repository.
const SafeDirectoryEnv = "PYRA_GIT_SAFE_DIRECTORY"

// hardening is the configuration placed before every subcommand
// (REQ-202, REQ-203).
//
// The empty diff.external is a backstop for --no-ext-diff, not a duplicate of
// it: with an empty driver configured, a diffing subcommand that is missing from
// diffingSubcommands fails with "cannot run" instead of running the
// repository's driver. TestHostileRepositoryRunsNothing shows both behaviors.
//
// log.showSignature=false keeps git log and git show from running gpg.program
// on a commit that carries a signature, which anyone can write by hand.
// color.ui=never keeps a repository's color setting out of output Pyra
// parses. diff.ignoreSubmodules=all keeps git status and git diff from running
// git inside a submodule, under the submodule's own configuration, whose
// filters the probe in filters.go does not see.
func hardening() []string {
	return []string{
		"--no-pager",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.pager=cat",
		"-c", "diff.external=",
		"-c", "protocol.allow=never",
		"-c", "credential.helper=",
		"-c", "log.showSignature=false",
		"-c", "color.ui=never",
		"-c", "diff.ignoreSubmodules=all",
		"--no-optional-locks",
	}
}

// diffingSubcommands produce diffs, so they also get --no-ext-diff and
// --no-textconv, inserted right after the subcommand.
var diffingSubcommands = map[string]bool{"diff": true, "log": true, "show": true}

// Args returns the argument list Pyra passes to the git binary, without the
// per-repository filter overrides that Runner adds after probing: the
// hardening configuration, then `-C dir` when dir is not empty, then args with
// the diff flags added after a diffing subcommand. args[0] must be the
// subcommand.
func Args(dir string, args ...string) []string {
	return build(dir, nil, args)
}

// build is Args with extra configuration (pairs of "-c", "key=value") placed
// after the hardening, so it overrides the repository's own.
func build(dir string, extra, args []string) []string {
	out := hardening()
	if safe := os.Getenv(SafeDirectoryEnv); safe != "" {
		out = append(out, "-c", "safe.directory="+safe)
	}
	out = append(out, extra...)
	if dir != "" {
		out = append(out, "-C", dir)
	}
	if len(args) == 0 {
		return out
	}
	out = append(out, args[0])
	if diffingSubcommands[args[0]] {
		out = append(out, "--no-ext-diff", "--no-textconv")
	}
	return append(out, args[1:]...)
}

// passthrough names the variables inherited from Pyra's own environment. A git
// hook sets GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, and the object directories
// for the process it starts, so they pass through and `pyra gate --diff` in a
// pre-commit hook reads the index the hook was given (REQ-204).
var passthrough = map[string]bool{
	"PATH": true, "HOME": true, "TMPDIR": true, "LANG": true,
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
}

// windowsPassthrough names the variables a Windows process needs to start at
// all. Windows variable names are case-insensitive, so they are compared in
// upper case.
var windowsPassthrough = map[string]bool{
	"SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true,
	"TEMP": true, "TMP": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true,
}

// fixed is set on every git process, whatever the inherited environment holds
// (REQ-201, REQ-203).
func fixed() []string {
	return []string{
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_OPTIONAL_LOCKS=0",
	}
}

// Environ returns the environment for a git process: the allowlisted variables
// from the current environment, then the fixed settings, then extra
// (NAME=VALUE pairs, which override both).
func Environ(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if ok && keep(name) {
			env = append(env, kv)
		}
	}
	env = append(env, fixed()...)
	return append(env, extra...)
}

func keep(name string) bool {
	if passthrough[name] || strings.HasPrefix(name, "LC_") {
		return true
	}
	return runtime.GOOS == "windows" && (passthrough[strings.ToUpper(name)] || windowsPassthrough[strings.ToUpper(name)])
}

// Runner runs git for one repository.
type Runner struct {
	// Dir is passed to git as -C. Empty means the process working directory.
	Dir string
	// Env holds extra NAME=VALUE pairs for every process this runner starts,
	// such as GIT_INDEX_FILE for a temporary index. They override the
	// hardened environment, so a caller must never fill them from repository
	// content.
	Env []string
	// Config holds extra "key=value" settings passed as -c after the
	// hardening, such as an output setting a caller pins. They must never
	// come from repository content either.
	Config []string
}

// Command returns an unstarted git command with the hardened arguments,
// the repository's filter overrides, and the hardened environment, for a
// caller that needs stdin, stderr, or streaming. Prefer Output. It returns an
// error, and no command, when the repository defines a filter that cannot be
// overridden (see filters.go).
func (r Runner) Command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	ctx, bounded := withProcess(ctx)
	overrides, err := r.filterOverrides(ctx)
	if err != nil {
		return nil, err
	}
	for _, kv := range r.Config {
		overrides = append(overrides, "-c", kv)
	}
	cmd := exec.CommandContext(ctx, "git", build(r.Dir, overrides, args)...)
	cmd.Env = Environ(r.Env...)
	if bounded {
		cmd.WaitDelay = processWaitDelay
	}
	return cmd, nil
}

// Output runs git and returns its standard output.
func (r Runner) Output(args ...string) ([]byte, error) {
	return r.OutputContext(context.Background(), args...)
}

// OutputContext runs git under ctx and returns its standard output. A failure
// is an *Error, which unwraps to the underlying *exec.ExitError.
func (r Runner) OutputContext(ctx context.Context, args ...string) ([]byte, error) {
	cmd, err := r.Command(ctx, args...)
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return out, wrap(args, err)
	}
	return out, nil
}

// Available reports whether a git binary is on PATH.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// Error is a failed git command.
type Error struct {
	Args   []string // the caller's arguments, without the hardening
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("git %s: %v", strings.Join(e.Args, " "), e.Err)
	if s := strings.TrimSpace(e.Stderr); s != "" {
		msg += ": " + s
	}
	if strings.Contains(e.Stderr, "dubious ownership") {
		msg += fmt.Sprintf(" (Pyra runs git without your global git configuration, so a safe.directory entry there does not apply; set %s to the repository path instead)", SafeDirectoryEnv)
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

func wrap(args []string, err error) error {
	e := &Error{Args: append([]string(nil), args...), Err: err}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		e.Stderr = string(exit.Stderr)
	}
	return e
}

// IsMissingObjects reports whether err is a git read that failed because the
// repository lacks objects it needs, as a partial clone does once lazy fetching
// is disabled (REQ-203). Pyra never fills the gap from the network.
func IsMissingObjects(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	for _, sign := range []string{"could not fetch", "lazy fetching disabled", "unable to read", "missing blob", "bad object"} {
		if strings.Contains(e.Stderr, sign) {
			return true
		}
	}
	return false
}

// ExitCode returns the exit status of a git command that ran and failed, and
// -1 for any other error. Some commands answer a question through it, such as
// `merge-base --is-ancestor`, which exits 1 for "no".
func ExitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
