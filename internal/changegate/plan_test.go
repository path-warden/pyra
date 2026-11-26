package changegate

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const planID = "OKF-0000000PLN01"

func planStore(t *testing.T, body string) (root string) {
	t.Helper()
	root = t.TempDir()
	canonDecision(t, root, "canon/plan.md", planID, body)
	writeFile(t, root, "pkg/x.go", "package pkg\n\nfunc Foo() {}\n")
	return root
}

func outside(t *testing.T, root string, check PlanCheck, files ...string) (out []string, codes []string) {
	t.Helper()
	for _, iss := range EvaluatePlan(loadStore(t, root), check, files) {
		codes = append(codes, iss.Code)
		if iss.Code == CodeChangeOutsidePlan {
			out = append(out, iss.Path)
			if iss.Severity != "error" || iss.Facts == nil || iss.Facts.Artifact != planID || iss.Facts.File != iss.Path {
				t.Errorf("finding %+v must be blocking and name the plan and the file", iss)
			}
		}
	}
	return out, codes
}

// TestPlanScope (REQ-801): a file the plan names by path, by symbol ID, or by a
// directory prefix is inside it; everything else is reported.
func TestPlanScope(t *testing.T) {
	root := planStore(t, "Change store/a.go, `go:pkg/x.go#Foo@3`, and everything in `src/a/`. See https://example.com/src/ab/ for the background. Also edit docs/c.md.\nKeep tools/d.go.bak as it is.")
	got, _ := outside(t, root, PlanCheck{ID: planID},
		"store/a.go", "pkg/x.go", "src/a/x.go", "src/a/deep/y.go", "docs/c.md",
		"src/ab/x.go", "store/b.go", "src/a", "tools/d.go")
	want := []string{"src/ab/x.go", "store/b.go", "src/a", "tools/d.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("outside the plan = %v, want %v (src/a/ must not match src/ab/, a URL is not a mention, a sentence-ending period still names a file, and d.go.bak does not name d.go)", got, want)
	}
}

// TestPlanUnavailable (REQ-803): a missing or draft plan is one blocking
// finding, and plan scope is not evaluated.
func TestPlanUnavailable(t *testing.T) {
	root := planStore(t, "Change store/a.go.")
	for name, tc := range map[string]struct {
		root, id, reason string
	}{
		"missing": {root, "OKF-0000000NONE1", "missing"},
		"draft": {func() string {
			r := t.TempDir()
			canonDecision(t, r, "canon/plan.md", planID, "Change store/a.go.")
			p := filepath.Join(r, "canon", "plan.md")
			data, _ := os.ReadFile(p)
			writeFile(t, r, "canon/plan.md", strings.Replace(string(data), "Accepted", "Draft", 1))
			return r
		}(), planID, "status"},
	} {
		issues := EvaluatePlan(loadStore(t, tc.root), PlanCheck{ID: tc.id}, []string{"store/b.go"})
		if len(issues) != 1 || issues[0].Code != CodePlanUnavailable || issues[0].Severity != "error" || issues[0].Facts.Reason != tc.reason {
			t.Errorf("%s: issues = %+v, want one blocking %s with reason %q", name, issues, CodePlanUnavailable, tc.reason)
		}
	}
}

// TestPlanDigest (REQ-802).
func TestPlanDigest(t *testing.T) {
	root := planStore(t, "Change store/a.go.")
	data, err := os.ReadFile(filepath.Join(root, "canon", "plan.md"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	approved := hex.EncodeToString(sum[:])
	if _, codes := outside(t, root, PlanCheck{ID: planID, SHA256: strings.ToUpper(approved)}, "store/a.go"); len(codes) != 0 {
		t.Errorf("the approved digest, in any case, must pass: %v", codes)
	}
	if _, codes := outside(t, root, PlanCheck{ID: planID, SHA256: strings.Repeat("0", 64)}, "store/a.go"); !slices.Equal(codes, []string{CodePlanDigestMismatch}) {
		t.Errorf("codes = %v, want only %s", codes, CodePlanDigestMismatch)
	}
}
