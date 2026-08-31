package mcp

import (
	"context"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/mark3labs/mcp-go/mcp"
)

// registerIntelligenceTools adds only read/refresh operations. In particular,
// no MCP tool exposes Repository.Mutate, keeping Canon mutation out of this face.
func (s *Server) registerIntelligenceTools() {
	// These names are the stable Annex B registry. Existing legacy tools
	// get_context and get_health are deliberately reused, not duplicated.
	names := []string{"get_answer", "get_symbol", "search_codebase", "get_risk", "get_change_risk", "get_why", "get_overview", "list_repos", "get_architecture", "get_blast_radius", "get_dependency_path", "get_execution_flows", "generate_refactoring_code", "get_conformance"}
	for _, name := range names {
		toolName := name
		s.mcpServer.AddTool(mcp.NewTool(toolName, mcp.WithDescription("Query repository intelligence: "+toolName), mcp.WithString("text"), mcp.WithString("query")), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			a := argsOf(req)
			text := getArgString(a, "text")
			if text == "" {
				text = getArgString(a, "query")
			}
			return s.handleNamedIntelligenceQuery(ctx, toolName, text)
		})
	}
}

func (s *Server) handleNamedIntelligenceQuery(ctx context.Context, mode, text string) (*mcp.CallToolResult, error) {
	v, err := s.repository.Query(ctx, intelligence.QueryRequest{Operation: intelligence.OperationQuery, Mode: mode, Text: text, Limits: intelligence.Limits{MaxResults: 20}})
	if err != nil {
		return nil, err
	}
	return s.jsonResult(v)
}

func argsOf(req mcp.CallToolRequest) map[string]any {
	a, _ := req.Params.Arguments.(map[string]any)
	return a
}
