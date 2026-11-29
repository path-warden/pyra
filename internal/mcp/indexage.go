package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/mark3labs/mcp-go/mcp"
)

// This file applies `pyra serve --max-index-age` (OKF-GRGF6NN9NVWE REQ-1102,
// design 3.10): every intelligence tool call is refused, before the tool runs,
// with an `index_too_old` error result while the index is missing, does not
// match the working tree, or is older than the limit.

// indexTooOld renders a call that --max-index-age refused as an MCP error
// result whose text is the refusal's JSON body. ok is false for any other
// error, including nil.
func indexTooOld(err error) (*mcp.CallToolResult, bool) {
	var e *intelligence.IndexTooOldError
	if !errors.As(err, &e) {
		return nil, false
	}
	b, merr := json.MarshalIndent(e.Body(), "", "  ")
	if merr != nil {
		return nil, false
	}
	return mcp.NewToolResultError(string(b)), true
}

// refuseOldIndex returns the error result when --max-index-age refuses the
// served repository's index, and nil otherwise or when the server has no
// intelligence repository.
func (s *Server) refuseOldIndex(ctx context.Context) *mcp.CallToolResult {
	if s.repository == nil {
		return nil
	}
	res, _ := indexTooOld(intelligence.CheckIndexAge(ctx, s.repository, s.bundleDir, s.maxIndexAge))
	return res
}
