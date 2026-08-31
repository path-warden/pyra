package safepath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteRejectsSymlinkLeafAndParent(t *testing.T) {
	root := t.TempDir()
	external := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(external, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	leaf := filepath.Join(root, "leaf")
	if err := os.Symlink(external, leaf); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(root, leaf, []byte("overwrite"), 0o600, 0o700); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("leaf symlink error = %v, want ErrUnsafePath", err)
	}

	externalDir := t.TempDir()
	parent := filepath.Join(root, "linked")
	if err := os.Symlink(externalDir, parent); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(root, filepath.Join(parent, "created"), []byte("escape"), 0o600, 0o700); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("parent symlink error = %v, want ErrUnsafePath", err)
	}

	got, err := os.ReadFile(external)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep" {
		t.Fatalf("external file changed to %q", got)
	}
	if _, err := os.Stat(filepath.Join(externalDir, "created")); !os.IsNotExist(err) {
		t.Fatalf("external file unexpectedly created: %v", err)
	}
}
