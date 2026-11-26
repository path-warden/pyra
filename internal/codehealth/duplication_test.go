package codehealth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

func TestClones_PlantedDuplicateFound(t *testing.T) {
	root := t.TempDir()
	// Two files with an identical, sizeable block.
	block := "\tx := 0\n\tfor i := 0; i < 100; i++ {\n\t\tx = x + i*2 - 1\n\t\tif x > 50 {\n\t\t\tx = x / 2\n\t\t}\n\t}\n"
	writeFile(t, root, "a.go", "package p\n\nfunc A() {\n"+block+"}\n")
	writeFile(t, root, "b.go", "package p\n\nfunc B() {\n"+block+"}\n")
	ops := codeintel.NewOps(nil, root)

	contexts, _ := buildContexts(&Inputs{Ops: ops, Roots: []string{root}, Root: root})
	clones := detectClones(&Inputs{Root: root}, contexts)
	if len(clones["a.go"]) == 0 || len(clones["b.go"]) == 0 {
		t.Fatalf("planted clone not found: %v", clones)
	}
	if clones["a.go"][0].Biomarker != "dry_violation" {
		t.Errorf("expected dry_violation, got %s", clones["a.go"][0].Biomarker)
	}
}

func TestClones_NoFalsePositiveBelowWindow(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.go", "package p\n\nfunc A() int { return 1 }\n")
	writeFile(t, root, "b.go", "package p\n\nfunc B() int { return 2 }\n")
	ops := codeintel.NewOps(nil, root)
	contexts, _ := buildContexts(&Inputs{Ops: ops, Roots: []string{root}, Root: root})
	if clones := detectClones(&Inputs{Root: root}, contexts); len(clones) != 0 {
		t.Errorf("short distinct files should not clone: %v", clones)
	}
}

func TestErrorHandling_Detected(t *testing.T) {
	fc, _ := metricsCtx(t, "e.go", "package p\n\nfunc f() {\n\t_ = risky()\n}\n\nfunc risky() error { return nil }\n", 0)
	got := errorHandling(fc, nil)
	if len(got) != 1 || got[0].Biomarker != "error_handling" {
		t.Errorf("expected error_handling, got %v", got)
	}
	if !strings.Contains(got[0].Details, "ignored_error") {
		t.Errorf("details should name the pattern: %q", got[0].Details)
	}
}

func TestLargeAssertionBlock_TestFileOnly(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc TestBig(t *T) {\n")
	for i := 0; i < 55; i++ {
		b.WriteString("\tassert(x)\n")
	}
	b.WriteString("}\n")
	// In a test file → fires.
	fc, _ := metricsCtx(t, "x_test.go", b.String(), 0)
	if len(largeAssertionBlock(fc, nil)) == 0 {
		t.Error("large assertion block should fire in a test file")
	}
	// Same content in a non-test file → does not fire.
	fc2, _ := metricsCtx(t, "x.go", b.String(), 0)
	if len(largeAssertionBlock(fc2, nil)) != 0 {
		t.Error("large_assertion_block should only fire in test files")
	}
}

func TestErrorHandling_ReportsEveryOffendingFunction(t *testing.T) {
	fc, _ := metricsCtx(t, "e.go",
		"package p\n\nfunc a() { _ = risky() }\n\nfunc b() { _ = risky() }\n\nfunc risky() error { return nil }\n", 0)
	got := errorHandling(fc, nil)
	if len(got) != 2 {
		t.Errorf("both offending functions should be reported, got %d: %+v", len(got), got)
	}
}

// TestCloneOccurrencesSpans proves the span-retaining pass tokenizes exactly
// like the dry_violation detector and reports cross-file and same-file pairs
// with line spans (OKF-GZQ0FA2VP32F REQ-202).
func TestCloneOccurrencesSpans(t *testing.T) {
	root := goldenFixture(t)
	src, _ := os.ReadFile(filepath.Join(root, "web/a.js"))
	toks, lines := positionedTokens(string(src))
	if strings.Join(toks, " ") != strings.Join(normalizeTokens(string(src)), " ") || len(lines) != len(toks) {
		t.Fatal("positionedTokens must match normalizeTokens")
	}
	pairs := CloneOccurrences(root, []string{"web/a.js", "web/b.js"})
	if len(pairs) != 1 {
		t.Fatalf("pairs = %+v", pairs)
	}
	p := pairs[0]
	if p.A.File != "web/a.js" || p.B.File != "web/b.js" || p.A.Start != 1 || p.A.End != 8 || p.B.End != 8 || p.Exact {
		t.Errorf("pair = %+v", p)
	}
	writeFile(t, root, "same.go", "package p\n\nfunc a(xs []int) int {\n\tt := 0\n\tfor _, x := range xs { if x > 1 { t += x * 2 } else { t -= x } }\n\treturn t\n}\n\nfunc b(xs []int) int {\n\tt := 0\n\tfor _, x := range xs { if x > 1 { t += x * 2 } else { t -= x } }\n\treturn t\n}\n")
	same := CloneOccurrences(root, []string{"same.go"})
	if len(same) != 1 || same[0].A.File != "same.go" || same[0].B.File != "same.go" || same[0].A.End >= same[0].B.Start {
		t.Errorf("same-file pairs = %+v", same)
	}
}

// TestCloneOccurrencesBoundedOnPeriodicFiles proves a highly repetitive file
// yields a bounded number of pairs, quickly.
func TestCloneOccurrencesBoundedOnPeriodicFiles(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("package p\n\nvar table = []row{\n")
	for i := 0; i < 8000; i++ {
		b.WriteString("\t{name: \"x\", size: 1, kind: 2, flag: true},\n")
	}
	b.WriteString("}\n")
	writeFile(t, root, "table.go", b.String())
	started := time.Now()
	pairs := CloneOccurrences(root, []string{"table.go"})
	if len(pairs) > maxPairsPerFilePair {
		t.Errorf("pairs = %d, want at most %d", len(pairs), maxPairsPerFilePair)
	}
	if d := time.Since(started); d > 5*time.Second {
		t.Errorf("clone pairing took %s", d)
	}
}
