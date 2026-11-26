package intelligence

import (
	"context"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitint"
)

// OKF-N3GWW3KZRC56 REQ-504, REQ-507: status reports a coverage tier and file
// count per language present, and files in unparsed languages still reach git
// intelligence and the snapshot without failing the index.
func TestStatusLanguageCoverageAndUnparsedFiles(t *testing.T) {
	root := t.TempDir()
	gitRun(t, root, "init")
	for name, body := range map[string]string{
		"a.go":        "package a\n\nfunc A() {}\n",
		"b.kt":        "fun b() {}\n",
		"c.c":         "int c(void) { return 0; }\n",
		"d.h":         "int d(void);\n",
		"e.hpp":       "class E {};\n",
		"lib/x.rb":    "def x; end\n",
		"lib/y.rb":    "def y; end\n",
		"README.md":   "# readme\n",
		"script.java": "class S {}\n",
	} {
		writeRepoFile(t, root, name, body)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "seed")
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Refresh(context.Background(), RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	st, err := r.Status(context.Background(), StatusRequest{Operation: OperationStatus, Detail: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []codeintel.LanguageCoverage{
		{Language: "c", Tier: codeintel.TierFull, Files: 2},
		{Language: "cpp", Tier: codeintel.TierFull, Files: 1},
		{Language: "go", Tier: codeintel.TierFull, Files: 1},
		{Language: "java", Tier: codeintel.TierFull, Files: 1},
		{Language: "kotlin", Tier: codeintel.TierFull, Files: 1},
		{Language: "ruby", Tier: codeintel.TierUnparsed, Files: 2},
	}
	if !reflect.DeepEqual(st.Languages, want) {
		t.Fatalf("languages = %+v\nwant %+v", st.Languages, want)
	}
	snap, err := r.store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]bool{}
	for _, f := range snap.Files {
		indexed[f.Path] = true
	}
	if !indexed["lib/x.rb"] || !indexed["lib/y.rb"] {
		t.Errorf("unparsed files missing from the snapshot: %v", indexed)
	}
	h, ok := gitint.New(root, gitint.DefaultWindow)
	if !ok || h.File("lib/x.rb") == nil {
		t.Errorf("unparsed file missing from git intelligence")
	}
}
