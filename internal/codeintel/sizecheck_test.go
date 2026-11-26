//go:build sizecheck

package codeintel

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// sizeBudget is the allowed growth over the committed baseline (REQ-506).
const sizeBudget = 1.35

// TestBinarySizeBudget builds pyra with the `make build` tags and fails when
// the binary exceeds the committed baseline by more than 35 percent. Run it
// with `make size-check`.
func TestBinarySizeBudget(t *testing.T) {
	root := repoRoot(t)
	baseline := readSizeBaseline(t, filepath.Join(root, "internal", "codeintel", "testdata", "size_baseline.txt"))
	tags, _ := makefileGrammarTags(t)
	all := []string{"grammar_subset"}
	for _, l := range tags {
		all = append(all, "grammar_subset_"+l)
	}
	out := filepath.Join(t.TempDir(), "pyra")
	cmd := exec.Command("go", "build", "-tags", strings.Join(all, " "), "-o", out, "./cmd/pyra")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	limit := int64(float64(baseline) * sizeBudget)
	t.Logf("binary %d bytes; baseline %d; limit %d (%+.1f%%)", st.Size(), baseline, limit, 100*(float64(st.Size())/float64(baseline)-1))
	if st.Size() > limit {
		t.Fatalf("binary %d bytes exceeds the size budget %d (baseline %d + 35%%)", st.Size(), limit, baseline)
	}
}

func readSizeBaseline(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		n, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			t.Fatalf("size baseline: %v", err)
		}
		return n
	}
	t.Fatal("size baseline: no value")
	return 0
}
