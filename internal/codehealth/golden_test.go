package codehealth

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

var updateGolden = flag.Bool("update", false, "rewrite codehealth goldens")

// goldenFixture is a multi-language repository covering the structural,
// cohesion, duplication, error-handling, and test-file markers, plus loops
// that call I/O, query, and regex sinks (which the performance detectors of
// OKF-GZQ0FA2VP32F must score without disturbing the other dimensions).
func goldenFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	var bad strings.Builder
	bad.WriteString("package p\n\nimport \"os\"\n")
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&bad, "func F%02d() {}\n", i)
	}
	bad.WriteString("\nfunc huge(a int) int {\n")
	for i := 0; i < 80; i++ {
		bad.WriteString("\tif a > 0 { if a > 1 { if a > 2 { if a > 3 { if a > 4 { a++ } } } } }\n")
	}
	bad.WriteString("\treturn a\n}\n\nfunc readAll(paths []string) {\n\tfor _, p := range paths {\n\t\t_, _ = os.ReadFile(p)\n\t}\n}\n")
	writeFile(t, root, "bad.go", bad.String())
	writeFile(t, root, "good.go", "package p\n\nfunc Ok() int { return 1 }\n")
	writeFile(t, root, "svc.py", `import re


class Mixed:
    def left(self):
        return self.a + 1

    def left2(self):
        return self.a * 2

    def right(self):
        return self.b - 1

    def right2(self):
        return self.b * 3


def scan(rows, cursor):
    out = []
    for row in rows:
        cursor.execute("SELECT 1 WHERE id = ?", row)
        pat = re.compile("x+")
        out.append(pat.match(row))
    try:
        pass
    except:
        pass
    return out
`)
	clone := `function shared(items) {
  let total = 0;
  for (const it of items) {
    if (it.a > 1) { total += it.a * 2 + it.b; } else { total -= it.c / 3; }
    if (it.d) { total = total + it.d.length; }
  }
  return total;
}
`
	writeFile(t, root, "web/a.js", clone)
	writeFile(t, root, "web/b.js", strings.Replace(clone, "shared", "shared2", 1))
	writeFile(t, root, "web/a.test.js", "test('x', () => {\n  expect(1).toBe(1);\n});\n")
	return root
}

type goldenRow struct {
	Path            string   `json:"path"`
	Defect          float64  `json:"defect"`
	Maintainability float64  `json:"maintainability"`
	TopMarker       string   `json:"top_marker,omitempty"`
	Suggestion      string   `json:"suggestion,omitempty"`
	Markers         []string `json:"markers,omitempty"`
}

// TestHealthGolden pins, per file, the defect and maintainability scores, the
// non-performance markers, and the REQ-902 refactoring label (OKF-9YDTJPJ59W6X)
// so that later dimensions cannot change them (OKF-GZQ0FA2VP32F REQ-112,
// REQ-206).
func TestHealthGolden(t *testing.T) {
	root := goldenFixture(t)
	rep, err := Analyze(Inputs{Ops: codeintel.NewOps(nil, root), Roots: []string{root}, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	var rows []goldenRow
	for _, f := range rep.Files {
		row := goldenRow{Path: f.Path, Defect: f.Defect, Maintainability: f.Maintainability, TopMarker: f.TopMarker, Suggestion: f.Suggestion}
		seen := map[string]bool{}
		for _, fd := range f.Findings {
			if inDimension(fd.Biomarker, "performance") || seen[fd.Biomarker] {
				continue
			}
			seen[fd.Biomarker] = true
			row.Markers = append(row.Markers, fd.Biomarker)
		}
		sort.Strings(row.Markers)
		rows = append(rows, row)
	}
	got, _ := json.MarshalIndent(map[string]any{"average_health": rep.AverageHealth, "files": rows}, "", "  ")
	got = append(got, '\n')
	path := filepath.Join("testdata", "health_golden.json")
	if *updateGolden {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update): %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("health golden changed:\n%s\nwant:\n%s", got, want)
	}
}
