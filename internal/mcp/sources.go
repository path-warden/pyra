package mcp

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/refactor"
	"github.com/chasedputnam/pyra/internal/retrieval"
	"github.com/mark3labs/mcp-go/mcp"
)

// This file fills the context manifest of `pyra serve --context-manifest`
// (OKF-GRGF6NN9NVWE REQ-1101, design 3.10). Without the flag nothing here
// runs, and every result is byte-identical to the output before it (REQ-1104).

// sourcedResult is a get_context or get_health result answered from the
// index, which has no _meta, followed by its sources.
type sourcedResult struct {
	intelligence.QueryResult
	Sources []intelligence.SourceRef `json:"sources,omitempty"`
}

// indexResult serializes a legacy tool's index-backed result, with its
// sources under --context-manifest.
func (s *Server) indexResult(ctx context.Context, res intelligence.QueryResult) (*mcp.CallToolResult, error) {
	if !s.contextManifest {
		return s.jsonResult(res)
	}
	src, err := intelligence.ResultSources(ctx, s.bundleDir, res)
	if err != nil {
		return nil, err
	}
	return s.jsonResult(sourcedResult{QueryResult: res, Sources: src})
}

// packSources lists the Canon and Reference items of a context pack, each with
// the SHA-256 of the bytes the store loaded and the revision of the tree it
// loaded them from.
func (s *Server) packSources(res retrieval.Result) []intelligence.SourceRef {
	var out []intelligence.SourceRef
	for _, it := range res.Items {
		src := intelligence.SourceRef{Kind: intelligence.SourceReference, Path: filepath.ToSlash(it.Path), Revision: s.canonRevision, SHA256: it.SHA256}
		if it.Citation != nil {
			src.Kind, src.ArtifactID = intelligence.SourceCanon, it.ID
		}
		out = append(out, src)
	}
	return intelligence.SortSources(out)
}

// patchSources lists the files a refactoring patch reads: the plan's file, the
// files of its spans, and the files of its symbols. A patch is computed from
// the working tree.
func (s *Server) patchSources(planID string, plan *refactor.Plan) ([]intelligence.SourceRef, error) {
	var cited intelligence.QueryResult
	cite := func(path, symbol string) {
		cited.Items = append(cited.Items, intelligence.QueryItem{Path: path, Symbol: symbol})
	}
	if id, ok := proposalSymbol(planID); ok {
		cite("", id)
	}
	if plan != nil {
		cite(plan.File, "")
		for _, st := range plan.Steps {
			// A target is a symbol ID or a path; either cites its file.
			cite(st.Target, st.Target)
			for _, sym := range st.Symbols {
				cite("", sym)
			}
			for _, sp := range st.Spans {
				cite(sp.File, "")
			}
		}
	}
	return intelligence.WorkingTreeSources(s.bundleDir, "", intelligence.CitedPaths(cited))
}

func proposalSymbol(planID string) (string, bool) {
	id, ok := strings.CutPrefix(planID, "proposal:")
	if !ok {
		return "", false
	}
	_, _, _, ok = codeintel.ParseID(id)
	return id, ok
}
