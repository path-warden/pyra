package knowledge

import (
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func correctionModel(text string, evidencePath string) Model {
	return Model{Pages: []Page{{ID: "overview", Kind: PageKindOf("overview"), Title: "overview", Facts: []Fact{
		{ID: "f1", Text: text, Evidence: []intelligence.Evidence{{ID: "e1", Path: evidencePath, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}}},
	}}}}
}

// OKF-1S8PK4X03JRA REQ-406: corrections and saved items survive regeneration.
func TestCarryForward_ReappliesCorrectionsAndKeepsSaved(t *testing.T) {
	prev := correctionModel("generated text", "a.go")
	c := Correction{PageID: "overview", FactID: "f1", EvidenceFingerprint: EvidenceFingerprint(prev.Pages[0].Facts[0]), Text: "corrected text"}
	if err := prev.ApplyCorrection(c); err != nil {
		t.Fatal(err)
	}
	prev.Corrections = []Correction{c}
	prev.Saved = []SavedItem{{ID: "saved-1"}}

	next := correctionModel("generated text", "a.go")
	next.CarryForward(prev)
	if got := next.Pages[0].Facts[0].Text; got != "corrected text" {
		t.Fatalf("regenerated fact = %q, want the correction", got)
	}
	if len(next.Corrections) != 1 || len(next.Saved) != 1 {
		t.Fatalf("user state lost: corrections=%v saved=%v", next.Corrections, next.Saved)
	}

	// Changed evidence: the correction stays recorded but is not applied.
	changed := correctionModel("new generated text", "b.go")
	changed.CarryForward(prev)
	if got := changed.Pages[0].Facts[0].Text; got != "new generated text" {
		t.Fatalf("a stale correction must not apply, got %q", got)
	}
	if len(changed.Corrections) != 1 {
		t.Fatal("a stale correction record must be retained")
	}
}

func TestRegenerate_ReappliesCorrections(t *testing.T) {
	s := NewStore(t.TempDir())
	m := correctionModel("generated text", "a.go")
	if err := s.Save(m); err != nil {
		t.Fatal(err)
	}
	c := Correction{PageID: "overview", FactID: "f1", EvidenceFingerprint: EvidenceFingerprint(m.Pages[0].Facts[0]), Text: "corrected text"}
	if err := s.ApplyCorrection(c); err != nil {
		t.Fatal(err)
	}
	if err := s.Regenerate(correctionModel("generated text", "a.go").Pages[0]); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Pages[0].Facts[0].Text != "corrected text" {
		t.Fatalf("regenerated page lost its correction: %q", got.Pages[0].Facts[0].Text)
	}
}
