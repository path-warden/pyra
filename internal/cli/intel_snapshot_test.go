package cli

import (
	"bytes"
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
