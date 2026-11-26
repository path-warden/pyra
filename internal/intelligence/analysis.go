package intelligence

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/chasedputnam/pyra/internal/indexing"
)

// Analyzer is the seam through which repository intelligence reaches Pyra's
// deterministic analysis engines (change risk, git intelligence, the code graph,
// and code health). It is implemented outside this package (internal/intelengine)
// and injected by the faces, so this package never imports the engines
// (OKF-7A7VSFGH6Q3B). The one exception is the code graph's edge-origin table
// (codegraph/edge_constants.go), which labels persisted snapshot edges
// (OKF-N3GWW3KZRC56 REQ-105); no graph build runs here. An Analyzer is bound
// to one repository root.
type Analyzer interface {
	// ChangeRisk returns the change-risk report for sel, marshalled exactly as
	// `pyra risk --json` renders it.
	ChangeRisk(ctx context.Context, sel ChangeSelector) (json.RawMessage, error)
	// TargetRisk returns one entry per target, in request order.
	TargetRisk(ctx context.Context, targets []string) ([]TargetRisk, error)
	// BlastRadius returns the reverse dependents of a symbol or file.
	BlastRadius(ctx context.Context, req BlastRequest) (BlastResult, error)
	// DependencyPath returns the shortest forward path between two targets.
	DependencyPath(ctx context.Context, req PathRequest) (PathResult, error)
	// ExecutionFlows returns ranked call paths from entry points.
	ExecutionFlows(ctx context.Context, req FlowsRequest) (FlowsResult, error)
}

// Change selector modes.
const (
	ChangeModeStaged = "staged"
	ChangeModeCommit = "commit"
	ChangeModeRange  = "range"
)

// ChangeSelector identifies the change a change-risk request scores. The zero
// value selects the staged diff.
type ChangeSelector struct {
	Mode string `json:"mode,omitempty"` // staged|commit|range; "" = staged
	Ref  string `json:"ref,omitempty"`  // commit
	Base string `json:"base,omitempty"` // range
	Head string `json:"head,omitempty"` // range
}

// ParseChangeSelector parses the `pyra risk` argument syntax: "" is the staged
// diff, "base..head" is a range, and anything else is a single commit.
func ParseChangeSelector(arg string) ChangeSelector {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return ChangeSelector{Mode: ChangeModeStaged}
	}
	if base, head, ok := strings.Cut(arg, ".."); ok {
		return ChangeSelector{Mode: ChangeModeRange, Base: base, Head: head}
	}
	return ChangeSelector{Mode: ChangeModeCommit, Ref: arg}
}

// Partner is a co-change partner with its shared commit count.
type Partner struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

// Test-gap states for a risk target.
const (
	TestGapTested   = "tested"
	TestGapUntested = "untested"
	TestGapUnknown  = "unknown"
)

// RiskSignal is the per-target risk evidence.
type RiskSignal struct {
	Hotspot    float64   `json:"hotspot"`
	Owner      string    `json:"owner"`
	OwnerShare float64   `json:"owner_share"`
	BusFactor  int       `json:"bus_factor"`
	Dependents int       `json:"dependents"`
	CoChange   []Partner `json:"co_change"`
	PriorFixes int       `json:"prior_fixes"`
	TestGap    string    `json:"test_gap"`
}

// TargetRisk is one get_risk target. Signals is nil when the target is
// unresolved, so an unresolved target never carries numeric fields.
type TargetRisk struct {
	Target           string      `json:"target"`
	Resolved         bool        `json:"resolved"`
	UnresolvedReason string      `json:"unresolved_reason,omitempty"`
	Files            int         `json:"files,omitempty"`
	Signals          *RiskSignal `json:"signals,omitempty"`
}

// Unresolved-target reasons.
const (
	UnresolvedNotIndexed     = "not_indexed"
	UnresolvedOutsideRoot    = "outside_root"
	UnresolvedEmptyDirectory = "no_files_under_directory"
	UnresolvedUnknownSymbol  = "unknown_symbol"
)

// Blast-radius depth bounds.
const (
	DefaultBlastDepth = 2
	MaxBlastDepth     = 4
)

// BlastRequest selects a blast-radius target and depth (0 = default).
// MinConfidence is the lowest edge confidence traversed; nil applies the
// default floor, which excludes name_ambiguous edges (OKF-N3GWW3KZRC56
// REQ-302, REQ-303).
type BlastRequest struct {
	Target        string   `json:"target"`
	Depth         int      `json:"depth,omitempty"`
	MinConfidence *float64 `json:"min_confidence,omitempty"`
}

// PathRequest selects the endpoints of a dependency-path query and its
// confidence floor (nil = default floor).
type PathRequest struct {
	From          string   `json:"from"`
	To            string   `json:"to"`
	MinConfidence *float64 `json:"min_confidence,omitempty"`
}

// FlowsRequest selects execution-flow entry points (empty = detected), the
// maximum steps per flow (0 = default), and the confidence floor (nil =
// default floor).
type FlowsRequest struct {
	Entries       []string `json:"entries,omitempty"`
	Depth         int      `json:"depth,omitempty"`
	MinConfidence *float64 `json:"min_confidence,omitempty"`
}

// Hop is one dependent reached by a traversal. MinConfidence is the weakest
// edge confidence on the path that reached it.
type Hop struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	File          string   `json:"file,omitempty"`
	Hops          int      `json:"hops"`
	MinConfidence *float64 `json:"min_confidence,omitempty"`
}

// BlastResult is the reverse-dependency set of a target.
type BlastResult struct {
	Target           string   `json:"target"`
	Resolved         bool     `json:"resolved"`
	UnresolvedReason string   `json:"unresolved_reason,omitempty"`
	Roots            []string `json:"roots,omitempty"`
	Depth            int      `json:"depth"`
	// MinConfidence is the confidence floor the traversal applied.
	MinConfidence float64 `json:"min_confidence"`
	Dependents    []Hop   `json:"dependents"`
}

// Termination records why a path or flow ended.
type Termination string

const (
	TerminationReachedTarget   Termination = "reached_target"
	TerminationLeaf            Termination = "leaf"
	TerminationDepthLimit      Termination = "depth_limit"
	TerminationConfidenceFloor Termination = "confidence_floor"
	TerminationExternal        Termination = "external"
	TerminationCycle           Termination = "cycle"
)

// PathResult is a dependency path between two targets. When no direct path
// exists Path is empty and NearestCommon names the nearest common dependency.
type PathResult struct {
	From          string      `json:"from"`
	To            string      `json:"to"`
	Found         bool        `json:"found"`
	Path          []string    `json:"path,omitempty"`
	NearestCommon string      `json:"nearest_common,omitempty"`
	Termination   Termination `json:"termination"`
	// MinConfidence is the confidence floor the traversal applied.
	MinConfidence float64 `json:"min_confidence"`
}

// Flow is one ranked call path from an entry point.
type Flow struct {
	Entry       string      `json:"entry"`
	Nodes       []string    `json:"nodes"`
	Score       float64     `json:"score"`
	Termination Termination `json:"termination"`
}

// FlowsResult is the ranked execution flows.
type FlowsResult struct {
	Flows []Flow `json:"flows"`
	// MinConfidence is the confidence floor the traversal applied.
	MinConfidence float64 `json:"min_confidence"`
}

// analyzerModes are the query modes served by the Analyzer rather than the
// snapshot (OKF-27TJ9XVBF6DY Requirements 1–3).
var analyzerModes = map[string]bool{
	"risk": true, "get_risk": true, "get_change_risk": true,
	"blast_radius": true, "get_blast_radius": true,
	"dependency_path": true, "get_dependency_path": true,
	"execution_flows": true, "get_execution_flows": true,
}

// RepositoryIdentity is the stable repository identity used in evidence.
func RepositoryIdentity(root string) string { return indexing.RepositoryID(root) }
