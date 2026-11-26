package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// runIntel runs one intel command line in process, with every intel flag and
// the persistent flags reset first, and returns its output and error.
func runIntel(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var reset func(*cobra.Command)
	reset = func(c *cobra.Command) {
		resetFlags(t, c)
		for _, sub := range c.Commands() {
			reset(sub)
		}
	}
	reset(intelligenceRoot)
	resetFlags(t, rootCmd)
	// --read-only sets a process-wide switch, which later tests must not see.
	defer statepath.SetReadOnly(false)
	rootCmd.SetArgs(args)
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	return out, err
}

func exitCode(err error) int {
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	if err != nil {
		return 1
	}
	return 0
}

// TestSnapshotExport (OKF-GRGF6NN9NVWE REQ-1001): export under --read-only,
// with the state outside the repository, writes only --out, and its files are
// the state directory's, byte for byte.
func TestSnapshotExport(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	r := testkit.NewGitRepo(t)
	head := r.Commit("seed", map[string]string{"a.go": "package a\n\nfunc A() { B() }\n\nfunc B() {}\n"})
	if _, err := runIntel(t, "intel", "init", "--root", r.Root); err != nil {
		t.Fatal(err)
	}
	before := r.Git("status", "--porcelain", "--ignored")

	out := filepath.Join(t.TempDir(), "snap")
	stdout, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root, "--out", out, "--json", "--read-only")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	var res snapshotResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if res.Operation != "snapshot_export" || res.Revision != head || res.Out != out || !strings.HasPrefix(res.Segment, "segment-") || len(res.Checksum) != 64 {
		t.Errorf("result = %+v, want revision %s", res, head)
	}
	state := statepath.Intelligence(r.Root)
	for _, name := range []string{"manifest.json", res.Segment} {
		want, _ := os.ReadFile(filepath.Join(state, name))
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs from the state directory's copy (%v)", name, err)
		}
	}
	if after := r.Git("status", "--porcelain", "--ignored"); after != before {
		t.Errorf("export changed the repository:\n%s", after)
	}

	// A second export to the same, now non-empty, directory is refused.
	if _, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root, "--out", out); exitCode(err) != 2 {
		t.Errorf("export to a non-empty directory: exit %d (%v), want 2", exitCode(err), err)
	}
	// So is a missing --out.
	if _, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root); exitCode(err) != 2 {
		t.Errorf("export without --out: exit %d (%v), want 2", exitCode(err), err)
	}
}

// TestSnapshotExportRefusesADirtySnapshot: an index built from uncommitted
// changes has no commit to check an import's ancestry against.
func TestSnapshotExportRefusesADirtySnapshot(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"a.go": "package a\n"})
	r.Write(map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	if _, err := runIntel(t, "intel", "init", "--root", r.Root); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "snap")
	_, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root, "--out", out)
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "not a commit") {
		t.Fatalf("export of a dirty snapshot: exit %d (%v), want 2", exitCode(err), err)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Error("a refused export created --out")
	}
}

// TestSnapshotExportWithoutAnIndex exits 2.
func TestSnapshotExportWithoutAnIndex(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"a.go": "package a\n"})
	if _, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root, "--out", filepath.Join(t.TempDir(), "snap")); exitCode(err) != 2 {
		t.Fatalf("export without an index: exit %d (%v), want 2", exitCode(err), err)
	}
}

// exportAt indexes r and exports the snapshot, returning its directory.
func exportAt(t *testing.T, r *testkit.GitRepo) string {
	t.Helper()
	if _, err := runIntel(t, "intel", "reindex", "--root", r.Root); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "snap")
	if _, err := runIntel(t, "intel", "snapshot", "export", "--root", r.Root, "--out", out); err != nil {
		t.Fatal(err)
	}
	return out
}

func stateBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	dir := statepath.Intelligence(root)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out[e.Name()] = string(b)
	}
	return out
}

const snapshotSource = "package a\n\nfunc Alpha() { Beta() }\n\nfunc Beta() {}\n"

// TestSnapshotImportIntoAClone (REQ-1002): an import into another clone gives
// the same query results as a fresh index of that clone, because the import
// takes the clone's repository ID.
func TestSnapshotImportIntoAClone(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	src := testkit.NewGitRepo(t)
	head := src.Commit("seed", map[string]string{"a/a.go": snapshotSource})
	dir := exportAt(t, src)
	clone := src.Clone(t)

	stdout, err := runIntel(t, "intel", "snapshot", "import", dir, "--root", clone.Root, "--json")
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	var res snapshotResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if res.Operation != "snapshot_import" || res.Revision != head || res.Out != dir {
		t.Errorf("result = %+v", res)
	}
	imported, err := runIntel(t, "intel", "search", "Alpha", "--root", clone.Root, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runIntel(t, "intel", "reindex", "--root", clone.Root); err != nil {
		t.Fatal(err)
	}
	fresh, err := runIntel(t, "intel", "search", "Alpha", "--root", clone.Root, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if imported != fresh || !strings.Contains(fresh, "Alpha") {
		t.Errorf("search after import differs from a fresh index:\n%s\n---\n%s", imported, fresh)
	}
}

// TestSnapshotImportRefusals (REQ-1003): each refusal exits 2 and leaves the
// state directory unchanged.
func TestSnapshotImportRefusals(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())

	t.Run("not an ancestor", func(t *testing.T) {
		r := testkit.NewGitRepo(t)
		r.Commit("seed", map[string]string{"a/a.go": snapshotSource})
		r.Git("checkout", "-q", "-b", "side")
		r.Commit("side", map[string]string{"b.go": "package a\n"})
		dir := exportAt(t, r)
		r.Git("checkout", "-q", "-")
		refuseImport(t, r.Root, dir, "not an ancestor of HEAD")
	})

	t.Run("missing from a shallow clone", func(t *testing.T) {
		r := testkit.NewGitRepo(t)
		r.Commit("seed", map[string]string{"a/a.go": snapshotSource})
		dir := exportAt(t, r)
		r.Commit("two", map[string]string{"b.go": "package a\n"})
		r.Commit("three", map[string]string{"c.go": "package a\n"})
		shallow := r.Clone(t, "--depth=1")
		refuseImport(t, shallow.Root, dir, "not in this clone; this clone is shallow")
	})

	t.Run("another tool version", func(t *testing.T) {
		r := testkit.NewGitRepo(t)
		r.Commit("seed", map[string]string{"a/a.go": snapshotSource})
		dir := exportAt(t, r)
		retool(t, dir, "pyra-intelligence/0")
		refuseImport(t, r.Root, dir, `built by "pyra-intelligence/0"`)
	})

	t.Run("read-only", func(t *testing.T) {
		r := testkit.NewGitRepo(t)
		r.Commit("seed", map[string]string{"a/a.go": snapshotSource})
		dir := exportAt(t, r)
		refuseImport(t, r.Root, dir, "read-only mode", "--read-only")
	})
}

func refuseImport(t *testing.T, root, dir, want string, extra ...string) {
	t.Helper()
	before := stateBytes(t, root)
	_, err := runIntel(t, append([]string{"intel", "snapshot", "import", dir, "--root", root}, extra...)...)
	if exitCode(err) != 2 || !strings.Contains(err.Error(), want) {
		t.Fatalf("import: exit %d (%v), want 2 with %q", exitCode(err), err, want)
	}
	if after := stateBytes(t, root); len(after) != len(before) || func() bool {
		for k, v := range before {
			if after[k] != v {
				return true
			}
		}
		return false
	}() {
		t.Error("a refused import changed the state directory")
	}
}

// retool rewrites the snapshot in dir as if another tool version built it,
// with consistent checksums, so only the tool check can refuse it.
func retool(t *testing.T, dir, tool string) {
	t.Helper()
	mb, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	var m map[string]any
	_ = json.Unmarshal(mb, &m)
	segs := m["segments"].([]any)
	seg := segs[0].(map[string]any)
	old := filepath.Join(dir, seg["name"].(string))
	sb, _ := os.ReadFile(old)
	var snap map[string]any
	_ = json.Unmarshal(sb, &snap)
	snap["tool"] = tool
	data, _ := json.Marshal(snap)
	sum := sha256.Sum256(data)
	c := hex.EncodeToString(sum[:])
	_ = os.Remove(old)
	name := "segment-" + c[:16] + ".json"
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	seg["name"], seg["checksum"], seg["bytes"] = name, c, len(data)
	m["tool"], m["checksum"] = tool, c
	mb, _ = json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), mb, 0o600); err != nil {
		t.Fatal(err)
	}
}
