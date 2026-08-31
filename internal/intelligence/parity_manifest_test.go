package intelligence

import (
	"os"
	"path/filepath"
	"testing"
)

func validParityManifest(t *testing.T) ParityManifest {
	t.Helper()
	manifest, err := LoadParityManifest()
	if err != nil {
		t.Fatalf("LoadParityManifest() error = %v", err)
	}
	return manifest
}

func TestParityManifestValidExactInventory(t *testing.T) {
	manifest := validParityManifest(t)
	if got, want := len(manifest.CLI), 41; got != want {
		t.Fatalf("CLI entries = %d, want %d", got, want)
	}
	if got, want := len(manifest.MCP), 17; got != want {
		t.Fatalf("MCP entries = %d, want %d", got, want)
	}
	for _, entry := range append(append([]ParityEntry(nil), manifest.CLI...), manifest.MCP...) {
		if entry.Status != ParityStatusImplemented {
			t.Errorf("%s status = %q, want %q", entry.FixtureID, entry.Status, ParityStatusImplemented)
		}
	}
}

func TestGeneratedParityDocumentationIsCurrent(t *testing.T) {
	generated, err := RenderParityMarkdown()
	if err != nil {
		t.Fatal(err)
	}
	document, err := os.ReadFile(filepath.Join("..", "..", "docs", "repowise-parity.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(document) != generated {
		t.Fatal("docs/repowise-parity.md is stale; regenerate with go run ./cmd/paritydocs")
	}
}

func TestParityManifestRejectsRepresentativeInvalidEntries(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ParityManifest)
	}{
		{"capability mismatch", func(m *ParityManifest) { m.CLI[0].Capability = "different" }},
		{"missing capability", func(m *ParityManifest) { m.CLI[0].RepowiseName = "" }},
		{"duplicate capability", func(m *ParityManifest) { m.CLI[1].RepowiseName = m.CLI[0].RepowiseName }},
		{"unknown kind", func(m *ParityManifest) { m.MCP[0].Kind = "http" }},
		{"invalid phase", func(m *ParityManifest) { m.CLI[0].OwnerPhase = 10 }},
		{"missing requirement", func(m *ParityManifest) { m.MCP[0].RequirementIDs = nil }},
		{"missing fixture", func(m *ParityManifest) { m.CLI[0].FixtureID = "" }},
		{"unknown status", func(m *ParityManifest) { m.MCP[0].Status = "complete" }},
		{"wrong inventory", func(m *ParityManifest) { m.CLI = m.CLI[:len(m.CLI)-1] }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest := validParityManifest(t)
			test.mutate(&manifest)
			if err := manifest.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want rejection")
			}
		})
	}
}
