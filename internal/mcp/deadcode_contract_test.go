package mcp

import (
	"context"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// Contract for the ledger's get_dead_code entry (OKF-1S8PK4X03JRA REQ-706):
// unreachable symbols are reported with a confidence tier and cleanup impact.
func TestMCPContract_DeadCodeTiersAndImpact(t *testing.T) {
	dir := t.TempDir()
	writeGit(t, dir, "index.md", "---\nokf_version: \"0.1\"\n---\n\n# Bundle\n")
	writeGit(t, dir, "app.go", "package p\n\nfunc Used() { helper() }\n\nfunc helper() {}\n\nfunc orphan() {\n\treturn\n}\n")
	s, err := NewServer(ServerOptions{BundleDir: dir, Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleGetDeadCode(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, res)
	cands, _ := m["candidates"].([]any)
	found := false
	for _, c := range cands {
		cm, _ := c.(map[string]any)
		switch cm["name"] {
		case "orphan":
			found = true
			if tier := cm["tier"]; tier != "high" && tier != "medium" && tier != "low" {
				t.Errorf("orphan tier = %v", tier)
			}
			if impact, _ := cm["impact"].(float64); impact < 3 {
				t.Errorf("orphan cleanup impact = %v, want its 3 source lines", cm["impact"])
			}
		case "Used", "helper":
			t.Errorf("reachable symbol %v reported dead", cm["name"])
		}
	}
	if !found {
		t.Fatalf("orphan not reported: %v", m["candidates"])
	}
}
