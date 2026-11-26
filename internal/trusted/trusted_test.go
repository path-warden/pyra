package trusted

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

const (
	strictConfig = "enforcement:\n  blocking: [canon-governed-change]\n"
	weakConfig   = "enforcement:\n  disabled: [canon-governed-change]\n"
)

// repoWithCanon commits a strict configuration and one Canon file, then
// weakens both in the working tree, as an untrusted change would.
func repoWithCanon(t *testing.T) (*testkit.GitRepo, string) {
	t.Helper()
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	ref := r.Commit("trusted", map[string]string{
		".okf/config.yaml": strictConfig,
		"canon/d.md":       "trusted decision\n",
		"canon/sub/e.md":   "trusted nested\n",
		"docs/readme.md":   "not canon\n",
	})
	r.Write(map[string]string{
		".okf/config.yaml": weakConfig,
		"canon/d.md":       "edited by the change\n",
		"canon/new.md":     "added by the change\n",
	})
	return r, ref
}

func resolve(t *testing.T, root string, src Source) Resolved {
	t.Helper()
	res, err := Resolve(root, src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Cleanup() })
	return res
}

func TestWorktreeIsTheDefault(t *testing.T) {
	r, _ := repoWithCanon(t)
	res := resolve(t, r.Root, Source{})
	if res.CanonRoot != r.Root || res.CanonFrom != "worktree" || res.ConfigFrom != "worktree" || res.Isolated {
		t.Fatalf("got %+v, want the working tree", res)
	}
	if len(res.Config.Enforcement.Disabled) != 1 {
		t.Fatalf("want the working tree's configuration, got %+v", res.Config.Enforcement)
	}
}

// TestConfigFileIgnoresTheStoreConfig: with --config, a hostile
// .okf/config.yaml in the store has no effect (REQ-101).
func TestConfigFileIgnoresTheStoreConfig(t *testing.T) {
	r, _ := repoWithCanon(t)
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(strictConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	res := resolve(t, r.Root, Source{ConfigFile: policy})
	if res.ConfigFrom != "file" || len(res.Config.Enforcement.Blocking) != 1 || len(res.Config.Enforcement.Disabled) != 0 {
		t.Fatalf("got %+v from %s, want the --config file's policy only", res.Config.Enforcement, res.ConfigFrom)
	}
	if _, err := Resolve(r.Root, Source{ConfigFile: filepath.Join(t.TempDir(), "missing.yaml")}); err == nil {
		t.Fatal("a missing --config file must be an error, not a fallback")
	}
}

// TestCanonRefReadsTheCommitNotTheTree (REQ-102, REQ-103).
func TestCanonRefReadsTheCommitNotTheTree(t *testing.T) {
	r, ref := repoWithCanon(t)
	res := resolve(t, r.Root, Source{CanonRef: "HEAD"})
	if res.CanonRef != ref || res.CanonFrom != "commit" || !res.Isolated || res.ConfigFrom != "commit" {
		t.Fatalf("got %+v, want Canon and configuration from %s", res, ref)
	}
	if len(res.Config.Enforcement.Blocking) != 1 {
		t.Fatalf("want the commit's strict configuration, got %+v", res.Config.Enforcement)
	}
	for rel, want := range map[string]string{"canon/d.md": "trusted decision\n", "canon/sub/e.md": "trusted nested\n"} {
		got, err := os.ReadFile(filepath.Join(res.CanonRoot, rel))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want the committed content %q", rel, got, err, want)
		}
	}
	for _, absent := range []string{"canon/new.md", "docs/readme.md", ".okf/config.yaml"} {
		if _, err := os.Stat(filepath.Join(res.CanonRoot, absent)); err == nil {
			t.Errorf("%s must not be materialized", absent)
		}
	}
}

func TestCanonRefWithoutConfigUsesTheDefault(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("canon only", map[string]string{"canon/d.md": "x\n"})
	r.Write(map[string]string{".okf/config.yaml": weakConfig})
	res := resolve(t, r.Root, Source{CanonRef: "HEAD"})
	if res.ConfigFrom != "default" || len(res.Config.Enforcement.Disabled) != 0 {
		t.Fatalf("got %+v from %s, want the default configuration, not the working tree's", res.Config.Enforcement, res.ConfigFrom)
	}
}

func TestCanonRefInASubdirectoryStore(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("nested store", map[string]string{
		"canon/top.md":           "repository-level canon\n",
		"pkg/.okf/config.yaml":   "canon_roots: [decisions]\n",
		"pkg/decisions/local.md": "store canon\n",
	})
	res := resolve(t, filepath.Join(r.Root, "pkg"), Source{CanonRef: "HEAD"})
	if got, err := os.ReadFile(filepath.Join(res.CanonRoot, "decisions", "local.md")); err != nil || string(got) != "store canon\n" {
		t.Fatalf("decisions/local.md = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(res.CanonRoot, "canon", "top.md")); err == nil {
		t.Fatal("Canon outside the store was materialized")
	}
}

// TestUnsafeEntriesAreReportedNotLoaded (REQ-104).
func TestUnsafeEntriesAreReportedNotLoaded(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"canon/d.md": "x\n", "outside.md": "secret\n"})
	if err := os.Symlink("../outside.md", filepath.Join(r.Root, "canon", "link.md")); err != nil {
		t.Skip("symlinks unavailable")
	}
	r.Git("add", "canon/link.md")
	r.Git("update-index", "--add", "--cacheinfo", "160000,"+r.Git("rev-parse", "HEAD")+",canon/sub")
	// Commit the index as it is: Commit's `git add -A` would stage the
	// gitlink's removal, because canon/sub does not exist in the working tree.
	r.Git("commit", "-q", "--no-verify", "-m", "unsafe entries")

	res := resolve(t, r.Root, Source{CanonRef: "HEAD"})
	reasons := map[string]string{}
	for _, iss := range res.Unsafe {
		if iss.Code != CodeUnsafeEntry || iss.Severity != "error" {
			t.Errorf("unsafe finding %+v must be a blocking %s", iss, CodeUnsafeEntry)
		}
		reasons[iss.Path] = iss.Message
		if iss.Facts == nil || iss.Facts.File != iss.Path || (iss.Facts.Reason != "symlink" && iss.Facts.Reason != "submodule") {
			t.Errorf("unsafe finding facts = %+v, want the file and a symlink or submodule reason", iss.Facts)
		}
	}
	if !strings.Contains(reasons["canon/link.md"], "symbolic link") || !strings.Contains(reasons["canon/sub"], "submodule") {
		t.Fatalf("unsafe findings = %v, want the symlink and the submodule", reasons)
	}
	for _, rel := range []string{"canon/link.md", "canon/sub"} {
		if _, err := os.Lstat(filepath.Join(res.CanonRoot, rel)); err == nil {
			t.Errorf("%s was materialized", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(res.CanonRoot, "canon", "d.md")); err != nil {
		t.Errorf("the safe file was not materialized: %v", err)
	}
}

// TestTraversalNameStaysInside: a hand-written tree can hold an entry named
// "..". It must be reported, and no file may land outside the temporary
// directory.
func TestTraversalNameStaysInside(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"x": "x\n"})
	evil := writeObject(t, r, "blob", []byte("escaped\n"))
	inner := writeObject(t, r, "tree", treeEntryBytes("100644", "evil.md", evil))
	canon := writeObject(t, r, "tree", treeEntryBytes("40000", "..", inner))
	root := writeObject(t, r, "tree", treeEntryBytes("40000", "canon", canon))
	commit := r.Git("commit-tree", root, "-m", "crafted")

	res, err := Resolve(r.Root, Source{CanonRef: commit})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Cleanup() })
	if _, err := os.Stat(filepath.Join(filepath.Dir(res.CanonRoot), "evil.md")); err == nil {
		t.Fatal("a crafted '..' entry wrote outside the temporary directory")
	}
	if len(res.Unsafe) != 1 || res.Unsafe[0].Path != "canon/../evil.md" || res.Unsafe[0].Code != CodeUnsafeEntry {
		t.Fatalf("unsafe findings = %+v, want one for canon/../evil.md", res.Unsafe)
	}
}

func TestInvalidRevisionsFailWithoutFallback(t *testing.T) {
	r, _ := repoWithCanon(t)
	for _, ref := range []string{"no-such-branch", "-oops", "a b", "HEAD\n"} {
		res, err := Resolve(r.Root, Source{CanonRef: ref})
		if err == nil {
			_ = res.Cleanup()
			t.Errorf("--canon-ref %q: want an error, got %+v", ref, res)
			continue
		}
		if !strings.Contains(err.Error(), strings.TrimSpace(ref)) {
			t.Errorf("--canon-ref %q: error %q does not name the revision", ref, err)
		}
	}
	// A tree or blob is not a commit.
	if _, err := Resolve(r.Root, Source{CanonRef: "HEAD^{tree}"}); err == nil {
		t.Error("a tree must not be accepted as --canon-ref")
	}
}

func TestConfigAtCommitMustBeARegularFile(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"policy.yaml": strictConfig, "canon/d.md": "x\n"})
	if err := os.MkdirAll(filepath.Join(r.Root, ".okf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../policy.yaml", filepath.Join(r.Root, ".okf", "config.yaml")); err != nil {
		t.Skip("symlinks unavailable")
	}
	r.Commit("symlinked config", nil)
	if _, err := Resolve(r.Root, Source{CanonRef: "HEAD"}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v, want a refusal of a symlinked configuration", err)
	}
}

func TestOversizedCanonFileIsRefused(t *testing.T) {
	r, _ := repoWithCanon(t)
	old := maxBlobBytes
	maxBlobBytes = 4
	t.Cleanup(func() { maxBlobBytes = old })
	if _, err := Resolve(r.Root, Source{CanonRef: "HEAD"}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("err = %v, want the size limit", err)
	}
	if left := statepath.Leftovers(); len(left) > 0 {
		t.Fatalf("a failed Resolve left %v behind", left)
	}
}

// TestCleanupInReadOnlyMode: materializing is allowed in read-only mode, and
// Cleanup leaves nothing behind (REQ-702, REQ-705).
func TestCleanupInReadOnlyMode(t *testing.T) {
	r, _ := repoWithCanon(t)
	statepath.SetReadOnly(true)
	t.Cleanup(func() { statepath.SetReadOnly(false) })
	res, err := Resolve(r.Root, Source{CanonRef: "HEAD"})
	if err != nil {
		t.Fatalf("Resolve in read-only mode: %v", err)
	}
	if err := res.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if left := statepath.Leftovers(); len(left) > 0 {
		t.Fatalf("Cleanup left %v", left)
	}
	if err := res.Cleanup(); err != nil {
		t.Fatalf("a second Cleanup: %v", err)
	}
}

func treeEntryBytes(mode, name, objectHex string) []byte {
	raw, _ := hex.DecodeString(objectHex)
	return append([]byte(mode+" "+name+"\x00"), raw...)
}

// writeObject stores data as a loose object of the given type, without the
// checks `git mktree` would apply, and returns its ID.
func writeObject(t *testing.T, r *testkit.GitRepo, kind string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "object")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return r.Git("hash-object", "-t", kind, "-w", "--literally", p)
}
