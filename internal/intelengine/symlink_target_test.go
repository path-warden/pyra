package intelengine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

// Absolute targets addressed through a symlinked root (for example macOS
// /var → /private/var) must resolve; paths that really leave the root must not.
func TestTargetRisk_AbsoluteTargetsThroughSymlinkedRoot(t *testing.T) {
	root := repo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "other.go")
	if err := os.WriteFile(outside, []byte("package q\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	risks, err := New(root).TargetRisk(context.Background(), []string{
		filepath.Join(link, "a.go"),
		filepath.Join(root, "a.go"),
		outside,
		filepath.Join(link, "..", "escape.go"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if !risks[i].Resolved {
			t.Errorf("target %q under the root is unresolved: %+v", risks[i].Target, risks[i])
		}
	}
	for i := 2; i < 4; i++ {
		if risks[i].Resolved || risks[i].UnresolvedReason != intelligence.UnresolvedOutsideRoot {
			t.Errorf("target %q outside the root = %+v", risks[i].Target, risks[i])
		}
	}
}
