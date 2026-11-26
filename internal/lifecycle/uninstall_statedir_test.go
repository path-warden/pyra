package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// TestUninstallRemovesStateFromStateDir: with PYRA_STATE_DIR set, the state
// lives outside the repository, and uninstall removes it from there
// (OKF-GRGF6NN9NVWE REQ-701), touching nothing in the repository.
func TestUninstallRemovesStateFromStateDir(t *testing.T) {
	repo := t.TempDir()
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	state := statepath.Intelligence(repo, "manifest.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	inRepo := filepath.Join(repo, "keep.txt")
	if err := os.WriteFile(inRepo, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanUninstall(repo)
	if err != nil {
		t.Fatal(err)
	}
	if real, _ := filepath.EvalSymlinks(statepath.Dir(repo)); plan.Root != real {
		t.Fatalf("plan root = %s, want the state directory %s", plan.Root, real)
	}
	if err := plan.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state survived uninstall: %v", err)
	}
	if _, err := os.Stat(inRepo); err != nil {
		t.Fatalf("uninstall touched the repository: %v", err)
	}
}

// TestUninstallWithStateDirAndNoStateIsEmpty: a repository that never wrote
// state under PYRA_STATE_DIR plans nothing.
func TestUninstallWithStateDirAndNoStateIsEmpty(t *testing.T) {
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	plan, err := PlanUninstall(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Remove) != 0 || len(plan.Retained) != 0 {
		t.Fatalf("plan = %+v, want nothing to remove", plan)
	}
}
