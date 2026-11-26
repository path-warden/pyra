package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

type rosterRepository struct{}

func (rosterRepository) Refresh(context.Context, intelligence.RefreshRequest) (intelligence.RefreshResult, error) {
	return intelligence.RefreshResult{}, nil
}
func (rosterRepository) Query(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
	return intelligence.QueryResult{}, nil
}
func (rosterRepository) Mutate(context.Context, intelligence.MutateRequest) (intelligence.MutateResult, error) {
	return intelligence.MutateResult{}, nil
}
func (rosterRepository) Status(context.Context, intelligence.StatusRequest) (intelligence.StatusResult, error) {
	return intelligence.StatusResult{}, nil
}

func TestIntelligenceTools_AnnexBRoster(t *testing.T) {
	s := &Server{
		mcpServer:  mcpserver.NewMCPServer("test", "1.0.0"),
		repository: rosterRepository{},
	}
	s.registerTools()
	s.registerHealthTools()
	s.registerDeadCodeTools()
	s.registerIntelligenceTools()

	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.MCP {
		if got := s.mcpServer.GetTool(entry.RepowiseName); entry.Routed() && got == nil {
			t.Errorf("Annex B tool %q is not registered", entry.RepowiseName)
		}
	}
}

func TestIntelligenceToolsExecuteAllAnnexBAdapters(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.go"), []byte("package fixture\nfunc Entry() { Used() }\nfunc Used() {}\nfunc Unused() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repository, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repository.WithAnalyzer(intelengine.New(root))
	if _, err = repository.Refresh(context.Background(), intelligence.RefreshRequest{Full: true, Revision: "fixture"}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: repository, MaxResultChars: 12000, ToolProfile: "all"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	generic := []string{"get_answer", "get_symbol", "search_codebase", "get_risk", "get_change_risk", "get_why", "get_overview", "list_repos", "get_architecture", "get_blast_radius", "get_dependency_path", "get_execution_flows", "generate_refactoring_code", "get_conformance"}
	for _, mode := range generic {
		text := "Entry"
		switch mode {
		case "get_dependency_path":
			text = "Entry Used"
		case "generate_refactoring_code":
			text = "Unused"
		case "get_risk":
			text = "fixture.go"
		case "get_change_risk":
			text = ""
		case "get_blast_radius":
			text = "Used"
		}
		result, callErr := s.handleNamedIntelligenceQuery(context.Background(), mode, text)
		if callErr != nil {
			t.Fatalf("%s: %v", mode, callErr)
		}
		raw, marshalErr := json.Marshal(result)
		if marshalErr != nil || !strings.Contains(string(raw), "evidence") {
			t.Fatalf("%s fixture returned no evidence-bearing content: %s (%v)", mode, raw, marshalErr)
		}
	}
	request := mcpapi.CallToolRequest{}
	request.Params.Arguments = map[string]any{"query": "Entry"}
	for name, call := range map[string]func() (*mcpapi.CallToolResult, error){
		"get_context": func() (*mcpapi.CallToolResult, error) { return s.handleGetContext(context.Background(), request) },
		"get_health": func() (*mcpapi.CallToolResult, error) {
			return s.handleGetHealth(context.Background(), mcpapi.CallToolRequest{})
		},
		"get_dead_code": func() (*mcpapi.CallToolResult, error) {
			return s.handleGetDeadCode(context.Background(), mcpapi.CallToolRequest{})
		},
	} {
		result, callErr := call()
		if callErr != nil {
			t.Fatalf("%s: %v", name, callErr)
		}
		raw, marshalErr := json.Marshal(result)
		if marshalErr != nil || len(raw) == 0 {
			t.Fatalf("%s fixture returned no content: %s (%v)", name, raw, marshalErr)
		}
	}

	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.MCP {
		if entry.Routed() && !IsOptIn(entry.RepowiseName) && !s.HasTool(entry.RepowiseName) {
			t.Errorf("fixture %s did not register adapter %s", entry.FixtureID, entry.RepowiseName)
		}
	}
}
