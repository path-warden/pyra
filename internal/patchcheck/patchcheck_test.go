package patchcheck

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

func treeSum(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			data, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(root, p)
			_, _ = fmt.Fprintf(h, "%s\x00%x\x00", rel, sha256.Sum256(data))
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))
}

// TestDiffsApplyAndVerifyIsReadOnly fuzzes line edits: every generated diff
// passes `git apply --check`, and verification changes nothing, including the
// git index (OKF-GZQ0FA2VP32F REQ-302, REQ-303).
func TestDiffsApplyAndVerifyIsReadOnly(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 60; i++ {
		var lines []string
		for j := rng.Intn(40) + 1; j > 0; j-- {
			lines = append(lines, fmt.Sprintf("line %d", rng.Intn(8)))
		}
		old := strings.Join(lines, "\n")
		if rng.Intn(2) == 0 {
			old += "\n"
		}
		edited := append([]string(nil), lines...)
		for k := rng.Intn(4) + 1; k > 0; k-- {
			at := rng.Intn(len(edited) + 1)
			switch rng.Intn(3) {
			case 0:
				edited = append(edited[:at], append([]string{"new"}, edited[at:]...)...)
			case 1:
				if at < len(edited) {
					edited = append(edited[:at], edited[at+1:]...)
				}
			default:
				if at < len(edited) {
					edited[at] = "changed"
				}
			}
		}
		updated := strings.Join(edited, "\n")
		if rng.Intn(2) == 0 {
			updated += "\n"
		}
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}
		diff := UnifiedDiff("f.txt", old, updated)
		if old == updated {
			if diff != "" {
				t.Fatal("equal content must produce no diff")
			}
			continue
		}
		before := treeSum(t, root)
		if err := Verify(root, diff); err != nil {
			t.Fatalf("case %d: %v\n%s", i, err, diff)
		}
		if treeSum(t, root) != before {
			t.Fatal("Verify modified the working tree or index")
		}
		// Applying for real produces the new content.
		patch := filepath.Join(t.TempDir(), "p.diff")
		_ = os.WriteFile(patch, []byte(diff), 0o644)
		if out, err := exec.Command("git", "-C", root, "apply", patch).CombinedOutput(); err != nil {
			t.Fatalf("case %d apply: %v %s\n%s", i, err, out, diff)
		}
		got, _ := os.ReadFile(filepath.Join(root, "f.txt"))
		if string(got) != updated {
			t.Fatalf("case %d: applied %q, want %q\n%s", i, got, updated, diff)
		}
	}
	if err := Verify(root, "--- a/nope\n+++ b/nope\n@@ -1,1 +1,1 @@\n-x\n+y\n"); err == nil {
		t.Error("a patch against a missing file must fail verification")
	}
}

func TestDeleteLines(t *testing.T) {
	src := "a\n\nfunc f() {\n}\n\nb\n"
	got, err := DeleteLines(src, 3, 4)
	if err != nil || got != "a\n\nb\n" {
		t.Errorf("DeleteLines = %q, %v", got, err)
	}
	if _, err := DeleteLines(src, 5, 9); err == nil {
		t.Error("out-of-range deletion must fail")
	}
}

// TestDeletableIncludesDocComment proves a deleted function takes its doc
// comment with it, but not a comment separated by a blank line.
func TestDeletableIncludesDocComment(t *testing.T) {
	root := t.TempDir()
	src := "package p\n\n// unrelated\n\n// orphan does nothing.\n// It is unused.\nfunc orphan() {\n}\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	start, end, why := DeletableFunction(codeintel.NewOps(nil, root), "a.go", "orphan", 7)
	if why != "" || start != 5 || end != 8 {
		t.Errorf("span = %d-%d (%s), want 5-8", start, end, why)
	}
}
