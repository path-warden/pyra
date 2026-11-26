package changegate

import (
	"slices"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

func requirementArtifact(id, reqs string) string {
	return "---\nschema_version: 1\nid: " + id + "\ntype: requirement\n---\n\n# Requirements " + id + "\n\n## Problem\n\nA problem.\n\n## Requirements\n\n" + reqs
}

// designArtifact has every section the design type expects, or the classifier
// treats it as unknown and ignores its relationships.
func designArtifact(id, related, body string) string {
	sections := ""
	for _, h := range []string{"User Need", "Design", "Constraints", "Rationale", "Alternatives", "Accessibility", "Style Guidance", "Open Questions"} {
		sections += "## " + h + "\n\nNone.\n\n"
	}
	return "---\nschema_version: 1\nid: " + id + "\ntype: design\n---\n\n# Design " + id + "\n\n## Context\n\n" + body + "\n\n" + sections + "## Related Requirements\n\n- " + related + "\n"
}

// groundingStore holds two requirement artifacts that both define REQ-101, and
// a design that relates to the first one only.
func groundingStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "pkg/x.go", "package pkg\n\nfunc Foo() {}\n")
	writeFile(t, root, "store/a.go", "package store\n")
	writeFile(t, root, "canon/a.md", requirementArtifact("OKF-0000000GRA01",
		"- [REQ-101] The system SHALL put.\n- [REQ-102] The system SHALL get.\n- [REQ-103] The system SHALL list.\n- [REQ-104] The system SHALL store.\n"))
	writeFile(t, root, "canon/b.md", requirementArtifact("OKF-0000000GRB01", "- [REQ-101] The other system SHALL start.\n"))
	writeFile(t, root, "canon/design.md", designArtifact("OKF-0000000GRD01", "OKF-0000000GRA01",
		"REQ-101 is `go:pkg/x.go#Foo@3`.\nREQ-102 was `go:pkg/x.go#Gone@9`.\nREQ-103 is discussed here.\nREQ-104 is in store/a.go.\nREQ-1010 is in store/a.go too."))
	return root
}

func ungrounded(t *testing.T, root, mode, plan string) []string {
	t.Helper()
	var out []string
	for _, iss := range EvaluateGrounding(loadStore(t, root), codeintel.NewOps(nil, root), root, mode, plan) {
		if iss.Code != CodeRequirementUngrounded || iss.Severity != "warning" || iss.Facts == nil {
			t.Errorf("finding %+v must be an advisory %s with facts", iss, CodeRequirementUngrounded)
			continue
		}
		out = append(out, iss.Facts.Artifact+" "+iss.Facts.Requirement)
	}
	return out
}

// TestGroundingAll (REQ-902, REQ-903): a resolving symbol or an existing path
// grounds a requirement; a symbol that no longer resolves, a mention with no
// code, and a longer ID such as REQ-1010 do not; and a line about one
// artifact's REQ-101 does not ground another artifact's REQ-101.
func TestGroundingAll(t *testing.T) {
	got := ungrounded(t, groundingStore(t), GroundingAll, "")
	want := []string{"OKF-0000000GRA01 REQ-102", "OKF-0000000GRA01 REQ-103", "OKF-0000000GRB01 REQ-101"}
	if !slices.Equal(got, want) {
		t.Fatalf("ungrounded = %v, want %v", got, want)
	}
}

// TestGroundingPlan (REQ-901): the scope is the IDs the plan mentions, in the
// requirement artifacts it relates to.
func TestGroundingPlan(t *testing.T) {
	root := groundingStore(t)
	writeFile(t, root, "canon/plan.md", designArtifact("OKF-0000000GRP01", "OKF-0000000GRA01", "This plan implements REQ-101 and REQ-103."))
	if got, want := ungrounded(t, root, GroundingPlan, "OKF-0000000GRP01"), []string{"OKF-0000000GRA01 REQ-103"}; !slices.Equal(got, want) {
		t.Fatalf("ungrounded = %v, want %v", got, want)
	}
	// A plan that relates to no requirement artifact is its own scope.
	writeFile(t, root, "canon/loose.md", designArtifact("OKF-0000000GRP02", "OKF-0000000NONE9", "Implements REQ-777 in `go:pkg/x.go#Foo@3`.\nREQ-778 follows later."))
	if got, want := ungrounded(t, root, GroundingPlan, "OKF-0000000GRP02"), []string{"OKF-0000000GRP02 REQ-778"}; !slices.Equal(got, want) {
		t.Fatalf("a plan with no related requirements: ungrounded = %v, want %v", got, want)
	}
}

// TestGroundingReadsEveryLineAndEveryPathForm (REQ-902 as amended): "a line in
// A" is any line of A's file, including text before the first section, and "a
// file path" includes a slash path without an extension and a backticked name.
// A bare word and a directory do not count.
func TestGroundingReadsEveryLineAndEveryPathForm(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "scripts/run", "#!/bin/sh\n")
	writeFile(t, root, "Makefile", "all:\n")
	writeFile(t, root, "store/a.go", "package store\n")
	writeFile(t, root, "canon/a.md", "---\nschema_version: 1\nid: OKF-0000000GRF01\ntype: requirement\n---\n\n# Requirements\n\n"+
		"REQ-101 is implemented in store/a.go.\n\n"+ // before the first section
		"## Problem\n\nA problem.\n\n"+
		"REQ-102 runs through scripts/run.\nREQ-103 is built by `Makefile`.\nREQ-104 is built by Makefile.\nREQ-105 lives somewhere in store/.\n\n"+
		"## Requirements\n\n- [REQ-101] The system SHALL a.\n- [REQ-102] The system SHALL b.\n- [REQ-103] The system SHALL c.\n- [REQ-104] The system SHALL d.\n- [REQ-105] The system SHALL e.\n")
	got := ungrounded(t, root, GroundingAll, "")
	if want := []string{"OKF-0000000GRF01 REQ-104", "OKF-0000000GRF01 REQ-105"}; !slices.Equal(got, want) {
		t.Fatalf("ungrounded = %v, want %v", got, want)
	}
}
