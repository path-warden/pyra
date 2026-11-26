package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A workspace root reached through a symlink (for example macOS /var →
// /private/var) must accept members and manifests addressed through that
// symlink, while symlinks that escape the root are still rejected.
func TestSymlinkedRootAcceptsMembersAndRejectsEscapes(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(real, "member"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(real, "escape")); err != nil {
		t.Fatal(err)
	}

	m, err := NewManifest(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Add("member", filepath.Join(link, "member")); err != nil {
		t.Fatalf("member addressed through the symlinked root rejected: %v", err)
	}
	if err := m.Save(filepath.Join(link, ".pyra", "intelligence", "workspace.json")); err != nil {
		t.Fatalf("manifest addressed through the symlinked root rejected: %v", err)
	}
	if err := m.Add("escape", filepath.Join(link, "escape")); !errors.Is(err, ErrSymlink) && !errors.Is(err, ErrPathEscape) {
		t.Fatalf("escaping symlink accepted: %v", err)
	}
	if err := m.Add("outside", outside); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("path outside the root accepted: %v", err)
	}
}
