package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestBundleHead: the fixture is checked out at the bundle's HEAD, whatever
// other refs the bundle holds, and a bundle without a HEAD is refused.
func TestBundleHead(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if got, err := bundleHead(a + " refs/heads/main\n" + b + " HEAD\n"); err != nil || got != b {
		t.Errorf("bundleHead = %q, %v; want %s", got, err, b)
	}
	if _, err := bundleHead(a + " refs/heads/main\n"); err == nil || !strings.Contains(err.Error(), "no HEAD") {
		t.Errorf("a bundle without HEAD: err = %v", err)
	}
	if _, err := bundleHead(a + " refs/heads/HEAD\n"); err == nil {
		t.Error("a branch named HEAD was taken for the bundle's HEAD")
	}
}

// TestUnpackFixture: the patch reaches the working tree as well as the index,
// because the code graph reads the tree.
func TestUnpackFixture(t *testing.T) {
	testkit.HermeticGit(t)
	tmp := t.TempDir()
	root, err := unpackFixture(tmp, filepath.Join("..", "..", "testdata", "selftest", "missing-test"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "store", "a.go")); err != nil || !strings.Contains(string(data), "return 2") {
		t.Errorf("working tree store/a.go = %q, %v; want the patched version", data, err)
	}
	if staged, err := (gitexec.Runner{Dir: root}).Output("diff", "--cached", "--name-only"); err != nil || strings.TrimSpace(string(staged)) != "store/a.go" {
		t.Errorf("staged = %q, %v; want store/a.go", staged, err)
	}
	if unstaged, err := (gitexec.Runner{Dir: root}).Output("diff", "--name-only"); err != nil || len(strings.TrimSpace(string(unstaged))) != 0 {
		t.Errorf("unstaged = %q, %v; want nothing", unstaged, err)
	}
}
