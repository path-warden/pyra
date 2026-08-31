package analysis

import (
	"context"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func TestDependencyPathCycleAndNearestCommon(t *testing.T) {
	s := Snapshot{Facts: []Fact{{ID: "1", Kind: "depends", Subject: "a", Object: "b"}, {ID: "2", Kind: "depends", Subject: "b", Object: "a"}, {ID: "3", Kind: "depends", Subject: "x", Object: "b"}}}
	r, err := DependencyPath(context.Background(), s, "a", "x", Limits{MaxDepth: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Paths) != 0 || !reflect.DeepEqual(r.Common, []string{"b"}) {
		t.Fatalf("unexpected result: %#v", r)
	}
}
func TestViewsTruncateAndTieOrder(t *testing.T) {
	s := Snapshot{Facts: []Fact{{ID: "b", Kind: "file", Path: "b"}, {ID: "a", Kind: "file", Path: "a"}}}
	r, err := FileView(context.Background(), s, "", Limits{MaxResults: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Truncated || len(r.Nodes) != 1 || r.Nodes[0].ID != "a" {
		t.Fatalf("unexpected view: %#v", r)
	}
}
func TestConfidenceDowngradeMissingEvidence(t *testing.T) {
	s := Snapshot{Facts: []Fact{{ID: "h", Kind: "health", Subject: "f", Weight: 1}}}
	r, err := Health(context.Background(), s, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Records[0].Label != "medium" || r.Records[0].Confidence != .5 {
		t.Fatalf("unexpected confidence: %#v", r.Records[0])
	}
}
func TestProposalDoesNotMutateSnapshot(t *testing.T) {
	ev := intelligence.Evidence{ID: "e"}
	s := Snapshot{Facts: []Fact{{ID: "1", Subject: "f", Evidence: []intelligence.Evidence{ev}}}}
	before := s.Facts[0].Evidence[0]
	p, err := RefactoringProposal(context.Background(), s, "f")
	if err != nil {
		t.Fatal(err)
	}
	if p.Patch != "" || s.Facts[0].Evidence[0] != before {
		t.Fatalf("proposal mutated input: %#v", p)
	}
}
