package knowledge

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func TestStorePersistsKnowledgeSavedItemsAndCorrections(t *testing.T) {
	root := t.TempDir()
	fact := Fact{
		ID:        "fact-1",
		Text:      "original",
		Authority: intelligence.AuthorityInferred,
		Freshness: intelligence.FreshnessCurrent,
		Evidence:  []intelligence.Evidence{{ID: "e-1", Path: "a.go", Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessCurrent}},
	}
	model := Generate(GenerateOptions{Revision: "r1", Facts: map[PageKind][]Fact{PageOverview: {fact}}})
	if err := model.Save(SavedItem{ID: "saved-1", PageID: "overview", Label: "keep"}); err != nil {
		t.Fatal(err)
	}
	store := NewStore(root)
	if err := store.Save(model); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Revision != "r1" || len(loaded.Saved) != 1 || loaded.Page(PageOverview).Facts[0].Text != "original" {
		t.Fatalf("knowledge did not survive restart: %#v", loaded)
	}
	correction := Correction{PageID: "overview", FactID: "fact-1", EvidenceFingerprint: EvidenceFingerprint(fact), Text: "corrected"}
	if err := NewStore(root).ApplyCorrection(correction); err != nil {
		t.Fatal(err)
	}
	if err := NewStore(root).ApplyCorrection(correction); err != nil {
		t.Fatal("idempotent correction failed:", err)
	}
	loaded, err = NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Page(PageOverview).Facts[0].Text != "corrected" || len(loaded.Corrections) != 1 {
		t.Fatalf("correction was not persisted: %#v", loaded)
	}
	conflict := Correction{PageID: "overview", FactID: "fact-1", EvidenceFingerprint: "stale", Text: "wrong"}
	if err := NewStore(root).ApplyCorrection(conflict); !errors.Is(err, ErrCorrectionConflict) {
		t.Fatalf("expected correction conflict, got %v", err)
	}
	info, err := os.Stat(filepath.Join(store.Root(), "model.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("knowledge mode = %o", info.Mode().Perm())
	}
}

func TestKnowledgeInvalidationRenderingCorruptionAndRemovalIsolation(t *testing.T) {
	root := t.TempDir()
	canon := filepath.Join(root, "canon", "keep.md")
	if err := os.MkdirAll(filepath.Dir(canon), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canon, []byte("accepted"), 0600); err != nil {
		t.Fatal(err)
	}
	page := Page{ID: "overview", Kind: PageOverview, Title: "Overview", Facts: []Fact{{ID: "f", Text: "<fact>", Evidence: []intelligence.Evidence{{Path: "a.go"}}}}}
	model := Model{Pages: []Page{page}}
	store := NewStore(root)
	if err := store.Save(model); err != nil {
		t.Fatal(err)
	}
	if err := store.Invalidate([]string{"a.go"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil || !loaded.Pages[0].Invalidated {
		t.Fatalf("targeted invalidation failed: %#v %v", loaded, err)
	}
	detailed, err := Render(page, RenderOptions{Format: "markdown", Style: StyleDetailed, EscapeHTML: true})
	if err != nil || detailed == "" || detailed == "<fact>" {
		t.Fatalf("render failed: %q %v", detailed, err)
	}
	if err := os.WriteFile(filepath.Join(store.Root(), "model.json"), []byte(`{"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt model accepted: %v", err)
	}
	if err := store.Remove(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(canon); err != nil || string(data) != "accepted" {
		t.Fatalf("Canon was changed: %q %v", data, err)
	}
}
