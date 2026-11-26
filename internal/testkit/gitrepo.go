package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// gitEpoch is the author and committer time of a GitRepo's first commit. Each
// later commit is one hour after the previous one, so commit IDs depend only on
// the sequence of commits a fixture makes.
const gitEpoch = 1767225600 // 2026-01-01T00:00:00Z

// HermeticGit isolates every git process the test starts, including the ones
// Pyra itself starts, from the developer's system and global git configuration
// (commit signing, URL rewrites, diff and log settings). It uses t.Setenv, so a
// test that calls it must not call t.Parallel.
func HermeticGit(t testing.TB) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// GitRepo is a git repository in a temporary directory whose commits are
// deterministic: fixed identities, fixed timestamps, and no inherited git
// configuration. Two GitRepos built by the same sequence of calls have the same
// commit IDs.
type GitRepo struct {
	t       testing.TB
	Root    string // symlink-resolved, so it matches git's --show-toplevel
	commits int
}

// NewGitRepo initializes an empty repository on branch main.
func NewGitRepo(t testing.TB) *GitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	r := &GitRepo{t: t, Root: root}
	r.Git("init", "-q")
	r.Git("symbolic-ref", "HEAD", "refs/heads/main")
	return r
}

// Git runs git in the repository with a hermetic environment and returns its
// standard output with surrounding whitespace trimmed. It fails the test on a
// non-zero exit.
func (r *GitRepo) Git(args ...string) string {
	r.t.Helper()
	out, stderr, err := r.TryGit(args...)
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, stderr)
	}
	return out
}

// TryGit runs git like Git but returns a non-zero exit as an error instead of
// failing the test, for a command the test expects to fail, such as a commit
// that a hook blocks. Its stdout is trimmed; its stderr is returned as is.
func (r *GitRepo) TryGit(args ...string) (stdout, stderr string, err error) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.Root}, args...)...)
	cmd.Env = r.env()
	var errBuf strings.Builder
	cmd.Stderr = &errBuf
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), errBuf.String(), err
}

// Write writes files (repository-relative slash path → content) into the
// working tree without staging them.
func (r *GitRepo) Write(files map[string]string) {
	r.t.Helper()
	WriteTree(r.t, r.Root, files)
}

// Stage writes files and adds them to the index without committing.
func (r *GitRepo) Stage(files map[string]string) {
	r.t.Helper()
	r.Write(files)
	r.Git(append([]string{"add", "--"}, sortedKeys(files)...)...)
}

// Commit writes files, stages every change in the working tree, commits with
// the next fixed timestamp, and returns the new commit's full ID.
func (r *GitRepo) Commit(message string, files map[string]string) string {
	r.t.Helper()
	r.Write(files)
	r.Git("add", "-A")
	r.commits++
	r.Git("commit", "-q", "--no-verify", "-m", message)
	return r.Git("rev-parse", "HEAD")
}

// env is the inherited environment without any GIT_ variable, plus fixed
// identities, the timestamp of the next commit, and no system or global
// configuration.
func (r *GitRepo) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	date := "@" + strconv.Itoa(gitEpoch+3600*r.commits) + " +0000"
	return append(env,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Pyra Fixture", "GIT_AUTHOR_EMAIL=fixture@pyra.invalid",
		"GIT_COMMITTER_NAME=Pyra Fixture", "GIT_COMMITTER_EMAIL=fixture@pyra.invalid",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
	)
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Clone clones the repository into a new temporary directory over file://,
// with extra clone arguments such as "--depth=1" or "--filter=blob:none", and
// returns the clone. A filter needs a real transport, so Clone passes
// --no-local and lets the source serve filters.
func (r *GitRepo) Clone(t testing.TB, args ...string) *GitRepo {
	t.Helper()
	r.Git("config", "uploadpack.allowFilter", "true")
	dst := t.TempDir()
	if real, err := filepath.EvalSymlinks(dst); err == nil {
		dst = real
	}
	dst = filepath.Join(dst, "clone")
	cmd := exec.Command("git", append(append([]string{"-c", "protocol.file.allow=always", "clone", "-q", "--no-local"}, args...), "file://"+r.Root, dst)...)
	cmd.Env = r.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone %v: %v\n%s", args, err, out)
	}
	return &GitRepo{t: t, Root: dst, commits: r.commits}
}

// ObjectCount returns how many objects the repository holds, loose and packed.
// A test compares it before and after a run to prove nothing was fetched.
func (r *GitRepo) ObjectCount() int {
	r.t.Helper()
	total := 0
	for _, line := range strings.Split(r.Git("count-objects", "-v"), "\n") {
		key, value, _ := strings.Cut(line, ": ")
		if key == "count" || key == "in-pack" {
			n, _ := strconv.Atoi(strings.TrimSpace(value))
			total += n
		}
	}
	return total
}

// OpenGitRepo wraps an existing fixture repository, such as one a Compat*
// builder returned, so a test can run git in it or change it.
func OpenGitRepo(t testing.TB, root string) *GitRepo {
	t.Helper()
	return &GitRepo{t: t, Root: root}
}
