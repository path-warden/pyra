package mcp

import (
	"context"
	"strings"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/workspace"
	"github.com/mark3labs/mcp-go/mcp"
)

// registerIntelligenceTools adds only read/refresh operations. In particular,
// no MCP tool exposes Repository.Mutate, keeping Canon mutation out of this face.
// Each tool is built from its typed intelligence.ToolSpec (OKF-27TJ9XVBF6DY
// REQ-401) and returns the {result, _meta} envelope (REQ-403). The legacy
// get_context and get_health tools are deliberately reused, not duplicated.
func (s *Server) registerIntelligenceTools() {
	for _, spec := range s.intelligenceSpecs() {
		spec := spec
		opts := []mcp.ToolOption{
			mcp.WithDescription(spec.Description),
			// A tool that writes intelligence state is opt-in and declared
			// not read-only and not destructive (OKF-6XT62SP2VB99 REQ-506).
			mcp.WithReadOnlyHintAnnotation(!spec.OptIn),
			mcp.WithDestructiveHintAnnotation(false),
		}
		for _, p := range spec.Params {
			switch p.Type {
			case intelligence.ParamNumber:
				opts = append(opts, mcp.WithNumber(p.Name, mcp.Description(p.Description)))
			case intelligence.ParamArray:
				opts = append(opts, mcp.WithArray(p.Name, mcp.Description(p.Description), mcp.WithStringItems()))
			default:
				opts = append(opts, mcp.WithString(p.Name, mcp.Description(p.Description)))
			}
		}
		s.mcpServer.AddTool(mcp.NewTool(spec.Name, opts...), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.handleIntelligenceTool(ctx, spec, argsOf(req))
		})
	}
}

// extraIntelligenceSpecs lets tests register additional (for example opt-in)
// tool specs; production registers exactly intelligence.ToolSpecs().
var extraIntelligenceSpecs []intelligence.ToolSpec

func (s *Server) intelligenceSpecs() []intelligence.ToolSpec {
	return append(intelligence.ToolSpecs(), extraIntelligenceSpecs...)
}

func (s *Server) handleIntelligenceTool(ctx context.Context, spec intelligence.ToolSpec, args map[string]any) (*mcp.CallToolResult, error) {
	if spec.Name == "generate_refactoring_code" {
		if id, _ := args["plan_id"].(string); strings.TrimSpace(id) != "" {
			if refused := s.refuseOldIndex(ctx); refused != nil {
				return refused, nil
			}
			return s.handleRefactoringPatch(spec, args, strings.TrimSpace(id))
		}
	}
	opts := intelligence.CallOptions{Sources: s.contextManifest, MaxIndexAge: s.maxIndexAge}
	env, handled, err := workspace.CallToolWith(ctx, s.bundleDir, spec, args, s.openRepository, opts)
	if !handled {
		env, err = intelligence.CallToolWith(ctx, s.repository, s.bundleDir, spec, args, opts)
	}
	if refused, ok := indexTooOld(err); ok {
		return refused, nil
	}
	if err != nil {
		return nil, err
	}
	return s.budgetResult(spec, args, env)
}

// handleNamedIntelligenceQuery calls a tool by name with its primary argument.
func (s *Server) handleNamedIntelligenceQuery(ctx context.Context, name, text string) (*mcp.CallToolResult, error) {
	spec, ok := intelligence.ToolSpecByName(name)
	if !ok {
		return nil, intelligence.NewError("unsupported_mode", intelligence.OpQuery, nil, "unknown intelligence tool %q", name)
	}
	args := map[string]any{}
	if text != "" {
		args["text"] = text
	}
	return s.handleIntelligenceTool(ctx, spec, args)
}

func argsOf(req mcp.CallToolRequest) map[string]any {
	a, _ := req.Params.Arguments.(map[string]any)
	return a
}
