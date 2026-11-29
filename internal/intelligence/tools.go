package intelligence

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// Tool parameter types.
const (
	ParamString = "string"
	ParamNumber = "number"
	ParamArray  = "array" // array of strings
)

// Evidence bases reported in ToolMeta.EvidenceBasis.
const (
	BasisSnapshot  = "snapshot"
	BasisLiveGit   = "live_git"
	BasisLiveGraph = "live_graph"
	BasisMixed     = "mixed"
	// BasisWorkspace marks results computed across workspace members.
	BasisWorkspace = "workspace"
	// BasisLegacySnapshot marks snapshot-backed results read from a snapshot
	// written before edge resolution metadata (OKF-N3GWW3KZRC56 REQ-106).
	BasisLegacySnapshot = "legacy_snapshot"
)

// ToolParam is one declared tool argument.
type ToolParam struct {
	Name        string
	Type        string
	Description string
}

// ToolSpec is the typed definition of one intelligence tool, shared by every
// MCP transport so the stdio and HTTP faces list and parse tools identically
// (OKF-27TJ9XVBF6DY REQ-401, REQ-402).
type ToolSpec struct {
	Name        string
	Mode        string
	Description string
	Basis       string
	// Primary is the argument that `text` and `query` alias.
	Primary string
	Params  []ToolParam
	// Workspace marks tools that accept `repo` (a member name or `all`) and
	// name each item's repository (OKF-9S2QKMXCJ897 REQ-502, REQ-503).
	Workspace bool
	// ShedOrder lists, in shedding order, the result list paths (relative to
	// `result`, dot-separated) that response budgeting trims from the tail.
	// `offset`/`limit` window the same lists, so the retry arguments recorded
	// in `_meta.omitted` retrieve what was trimmed (OKF-6XT62SP2VB99 REQ-401,
	// REQ-403).
	ShedOrder []string
	// Profiles names the tool-surface profiles (`lean`, `default`) including
	// the tool; every tool that is not OptIn belongs to `all` (REQ-501).
	Profiles []string
	// OptIn marks a tool that writes intelligence state: it is registered only
	// when named in `mcp.tools.add`, and is annotated not read-only and not
	// destructive (REQ-505, REQ-506).
	OptIn bool
}

// Tool-surface profile names (OKF-6XT62SP2VB99 REQ-501).
const (
	ProfileLean    = "lean"
	ProfileDefault = "default"
	ProfileAll     = "all"
)

var (
	profilesLean    = []string{ProfileLean, ProfileDefault}
	profilesDefault = []string{ProfileDefault}
)

// offsetParam skips leading items so budget retries can fetch trimmed items.
var offsetParam = ToolParam{Name: "offset", Type: ParamNumber, Description: "Skip this many entries of the result lists (use the retry arguments from _meta.omitted)"}

// shedClassParam narrows offset/limit to one list (the class of a
// _meta.omitted entry), leaving the others in their normal first window.
var shedClassParam = ToolParam{Name: "shed_class", Type: ParamString, Description: "The _meta.omitted class that offset and limit page (default: every list)"}

// ShedClasses returns the lists offset windows for args: the requested
// shed_class when it is one of the spec's lists, otherwise all of them.
func (s ToolSpec) ShedClasses(args map[string]any) []string {
	if c, ok := args["shed_class"].(string); ok {
		for _, p := range s.ShedOrder {
			if p == strings.TrimSpace(c) {
				return []string{p}
			}
		}
	}
	return s.ShedOrder
}

// OnlyData reports that a shed_class retry pages a data list, so items keep
// their normal first window.
func OnlyData(classes []string) bool {
	return len(classes) == 1 && classes[0] != "items"
}

func init() {
	// Every budgeted tool pages: ensure it declares limit and offset.
	for i := range toolSpecs {
		if len(toolSpecs[i].ShedOrder) == 0 {
			continue
		}
		has := map[string]bool{}
		for _, p := range toolSpecs[i].Params {
			has[p.Name] = true
		}
		if !has["limit"] {
			toolSpecs[i].Params = append(toolSpecs[i].Params, limitParam)
		}
		if !has["offset"] {
			toolSpecs[i].Params = append(toolSpecs[i].Params, offsetParam)
		}
		if !has["shed_class"] {
			toolSpecs[i].Params = append(toolSpecs[i].Params, shedClassParam)
		}
	}
}

var aliasParams = []ToolParam{
	{Name: "text", Type: ParamString, Description: "Alias for the primary argument"},
	{Name: "query", Type: ParamString, Description: "Alias for the primary argument"},
}

func withAliases(params ...ToolParam) []ToolParam { return append(params, aliasParams...) }

var limitParam = ToolParam{Name: "limit", Type: ParamNumber, Description: "Maximum items to return (default 20)"}

// repoParam selects a workspace member, or `all` for a cross-repository result.
var repoParam = ToolParam{Name: "repo", Type: ParamString, Description: "Workspace member name, or `all` for every member (default: this repository)"}

// minConfidenceParam bounds graph traversals by edge confidence
// (OKF-N3GWW3KZRC56 REQ-302, REQ-303).
var minConfidenceParam = ToolParam{Name: "min_confidence", Type: ParamNumber, Description: "Lowest edge confidence to traverse, 0–1 (default 0.5, which excludes name_ambiguous edges)"}

var toolSpecs = []ToolSpec{
	{Name: "get_answer", Mode: "get_answer", ShedOrder: []string{"items"}, Profiles: profilesLean, Basis: BasisSnapshot, Primary: "query",
		Description: "Evidence-bounded answer to a repository question, with source citations.",
		Params:      withAliases(limitParam)},
	{Name: "get_symbol", Mode: "get_symbol", ShedOrder: []string{"items"}, Profiles: profilesLean, Basis: BasisSnapshot, Primary: "query",
		Description: "Find symbols by name, id, or file in the intelligence snapshot.",
		Params:      withAliases(limitParam)},
	{Name: "search_codebase", Mode: "search_codebase", ShedOrder: []string{"items"}, Profiles: profilesLean, Basis: BasisSnapshot, Primary: "query", Workspace: true,
		Description: "Search the intelligence snapshot for symbols matching a query. With repo=all, searches every workspace member.",
		Params:      withAliases(repoParam, limitParam)},
	{Name: "get_risk", Mode: "get_risk", ShedOrder: []string{"data", "items"}, Profiles: profilesLean, Basis: BasisMixed, Primary: "targets",
		Description: "Per-target risk: temporal hotspot, owner and share, bus factor, dependents, co-change partners, prior fixes, and test-gap state. Directory targets aggregate their files; unknown targets are reported unresolved. No targets returns the top hotspots.",
		Params: withAliases(
			ToolParam{Name: "targets", Type: ParamArray, Description: "Repository-relative file or directory paths, in the order results are returned"},
			limitParam)},
	{Name: "get_change_risk", Mode: "get_change_risk", ShedOrder: []string{"items", "data.directives", "data.drivers"}, Profiles: profilesLean, Basis: BasisLiveGit, Primary: "ref",
		Description: "Score a change for defect risk exactly as `pyra risk --json`: repo-relative ranking, percentile, raw score, drivers, and directives. Defaults to the staged diff.",
		Params: withAliases(
			ToolParam{Name: "mode", Type: ParamString, Description: "staged (default), commit, or range"},
			ToolParam{Name: "ref", Type: ParamString, Description: "Commit to score, or `base..head` (pyra risk syntax)"},
			ToolParam{Name: "base", Type: ParamString, Description: "Range base (mode=range)"},
			ToolParam{Name: "head", Type: ParamString, Description: "Range head (mode=range)"})},
	{Name: "get_why", Mode: "get_why", ShedOrder: []string{"items"}, Profiles: profilesDefault, Basis: BasisSnapshot, Primary: "query",
		Description: "Explain relationships and history behind a symbol or path, with trust labels.",
		Params:      withAliases(limitParam)},
	{Name: "get_overview", Mode: "get_overview", ShedOrder: []string{"items"}, Profiles: profilesDefault, Basis: BasisSnapshot, Primary: "query",
		Description: "Repository overview from the intelligence snapshot.",
		Params:      withAliases()},
	{Name: "list_repos", Mode: "list_repos", ShedOrder: []string{"items"}, Profiles: nil, Basis: BasisSnapshot, Primary: "query", Workspace: true,
		Description: "List the repositories served by this intelligence plane, with workspace member availability.",
		Params:      withAliases(repoParam)},
	{Name: "get_architecture", Mode: "get_architecture", ShedOrder: []string{"items"}, Profiles: profilesDefault, Basis: BasisSnapshot, Primary: "query", Workspace: true,
		Description: "Coupling relationships from the intelligence snapshot. With repo=all, the cross-repository contract and package edges with evidence, cycles, and rule violations.",
		Params:      withAliases(repoParam, limitParam)},
	{Name: "get_blast_radius", Mode: "get_blast_radius", ShedOrder: []string{"data.dependents", "items", "data.roots"}, Profiles: profilesLean, Basis: BasisLiveGraph, Primary: "target", Workspace: true,
		Description: "Reverse dependents of a symbol, file, or directory from the code graph, with hop distances. With repo=all, also the consumers in other workspace members linked to the affected provider contracts.",
		Params: withAliases(
			repoParam,
			ToolParam{Name: "target", Type: ParamString, Description: "Symbol id, symbol name, file, directory, `member:path`, or an http:: contract id"},
			ToolParam{Name: "depth", Type: ParamNumber, Description: "Traversal depth (default 2, maximum 4)"},
			minConfidenceParam,
			limitParam)},
	{Name: "get_dependency_path", Mode: "get_dependency_path", ShedOrder: []string{"items", "data.path"}, Profiles: nil, Basis: BasisLiveGraph, Primary: "query",
		Description: "Shortest code-graph path between two targets, or their nearest common dependency, with a termination reason.",
		Params: withAliases(
			ToolParam{Name: "from", Type: ParamString, Description: "Start symbol id, name, or file"},
			ToolParam{Name: "to", Type: ParamString, Description: "End symbol id, name, or file"},
			minConfidenceParam)},
	{Name: "get_execution_flows", Mode: "get_execution_flows", ShedOrder: []string{"data.flows", "items"}, Profiles: nil, Basis: BasisLiveGraph, Primary: "entries",
		Description: "Call paths from detected or supplied entry points, ranked by the PageRank centrality of their members, each with a termination reason.",
		Params: withAliases(
			ToolParam{Name: "entries", Type: ParamArray, Description: "Entry symbol ids or names (default: detected entry points)"},
			ToolParam{Name: "depth", Type: ParamNumber, Description: "Maximum steps per flow (default 6, maximum 12)"},
			minConfidenceParam,
			limitParam)},
	{Name: "generate_refactoring_code", Mode: "generate_refactoring_code", ShedOrder: []string{"items"}, Profiles: nil, Basis: BasisSnapshot, Primary: "query",
		Description: "Reviewable, unapplied patch proposals. Without plan_id, verified deletion diffs for unreferenced symbols. With plan_id (a plan from get_health include:[\"plans\"], or proposal:<symbol-id>), the verified diff for a mechanical plan, or its steps with patch_available false and the reason. Never edits the working tree.",
		Params: withAliases(limitParam,
			ToolParam{Name: "plan_id", Type: ParamString, Description: "Refactoring plan ID, or proposal:<symbol-id> for an unused-symbol deletion"})},
	{Name: "get_conformance", Mode: "get_conformance", ShedOrder: []string{"items"}, Profiles: nil, Basis: BasisSnapshot, Primary: "query", Workspace: true,
		Description: "Incoming-reference facts per symbol from the intelligence snapshot. With repo=all, workspace dependency-rule violations and cross-repository cycles over the extracted edges.",
		Params:      withAliases(repoParam, limitParam)},
}

// ToolSpecs returns the intelligence tool specs in registration order.
func ToolSpecs() []ToolSpec { return append([]ToolSpec(nil), toolSpecs...) }

// ToolSpecByName returns the spec for name.
func ToolSpecByName(name string) (ToolSpec, bool) {
	for _, s := range toolSpecs {
		if s.Name == name {
			return s, true
		}
	}
	return ToolSpec{}, false
}

// Request builds the query for a tool call and reports, sorted, every argument
// the spec does not declare (OKF-27TJ9XVBF6DY REQ-402, REQ-404).
func (s ToolSpec) Request(args map[string]any) (QueryRequest, []string) {
	declared := map[string]bool{}
	for _, p := range s.Params {
		declared[p.Name] = true
	}
	var ignored []string
	for k := range args {
		if !declared[k] {
			ignored = append(ignored, k)
		}
	}
	sort.Strings(ignored)

	str := func(k string) string { v, _ := args[k].(string); return strings.TrimSpace(v) }
	primary := firstNonEmpty(str("text"), str("query"))
	req := QueryRequest{Operation: OperationQuery, Mode: s.Mode, Limits: Limits{MaxResults: 20}}
	if n := number(args["limit"]); n > 0 {
		req.Page.Limit = n
	}
	if n := number(args["depth"]); n > 0 {
		req.Limits.MaxDepth = n
	}
	if f, ok := fraction(args["min_confidence"]); ok && declared["min_confidence"] {
		req.MinConfidence = &f
	}
	switch s.Primary {
	case "targets", "entries":
		req.Targets = stringList(args[s.Primary])
		if len(req.Targets) == 0 {
			req.Text = primary
		}
	case "target":
		if t := firstNonEmpty(str("target"), primary); t != "" {
			req.Targets = []string{t}
		}
	case "ref":
		mode, ref, base, head := str("mode"), firstNonEmpty(str("ref"), primary), str("base"), str("head")
		switch {
		case mode == "" && base == "" && head == "":
			sel := ParseChangeSelector(ref)
			req.Selector = &sel
		default:
			if mode == "" {
				mode = ChangeModeRange
			}
			req.Selector = &ChangeSelector{Mode: mode, Ref: ref, Base: base, Head: head}
		}
	default:
		req.Text = primary
	}
	req.From, req.To = str("from"), str("to")
	return req, ignored
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func number(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// fraction parses a JSON number (or numeric string) in [0, 1].
func fraction(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case json.Number:
		x, err := n.Float64()
		if err != nil {
			return 0, false
		}
		f = x
	case string:
		x, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return 0, false
		}
		f = x
	default:
		return 0, false
	}
	if f < 0 || f > 1 {
		return 0, false
	}
	return f, true
}

// stringList accepts a JSON array of strings or a comma-separated string.
func stringList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case []string:
		for _, s := range x {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(x, ",") {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	return out
}

// ToolMeta is the freshness envelope attached to every intelligence tool result
// (OKF-27TJ9XVBF6DY REQ-403, REQ-404; OKF-1S8PK4X03JRA REQ-1105).
type ToolMeta struct {
	IndexedRevision  string   `json:"indexed_revision"`
	LiveHead         string   `json:"live_head"`
	Stale            bool     `json:"stale"`
	IndexAgeSeconds  int64    `json:"index_age_seconds"`
	TimingMS         int64    `json:"timing_ms"`
	EvidenceBasis    string   `json:"evidence_basis"`
	IgnoredArguments []string `json:"ignored_arguments,omitempty"`
	// Omitted lists what response budgeting removed, with retry arguments
	// (OKF-6XT62SP2VB99 REQ-403, REQ-404). The MCP face fills it.
	Omitted []Omission `json:"omitted,omitempty"`
	// Sources lists each file the result cites, with its revision and
	// SHA-256, under `pyra serve --context-manifest` (OKF-GRGF6NN9NVWE
	// REQ-1101); nil otherwise, so the output is unchanged (REQ-1104).
	Sources []SourceRef `json:"sources,omitempty"`
}

// Omission records what response budgeting removed from a tool result. Class
// is the list path (for example "items" or "data.dependents") or
// "field:<name>" for elided strings. Retry holds the tool arguments that
// retrieve the next chunk of removed entries; it is absent for elisions.
type Omission struct {
	Class string         `json:"class"`
	Count int            `json:"count"`
	Retry map[string]any `json:"retry,omitempty"`
}

// ToolEnvelope is the body of an intelligence tool result.
type ToolEnvelope struct {
	Result QueryResult `json:"result"`
	Meta   ToolMeta    `json:"_meta"`
}

// CallTool runs one intelligence tool call against repo and wraps the result in
// the freshness envelope. root is the repository root used for live-HEAD and
// index-age lookups.
func CallTool(ctx context.Context, repo Repository, root string, spec ToolSpec, args map[string]any) (ToolEnvelope, error) {
	return CallToolWith(ctx, repo, root, spec, args, CallOptions{})
}

// CallToolWith is CallTool with the server's call options.
func CallToolWith(ctx context.Context, repo Repository, root string, spec ToolSpec, args map[string]any, opts CallOptions) (ToolEnvelope, error) {
	started := time.Now()
	// --max-index-age refuses the call before the tool runs (REQ-1102).
	fresh, err := checkIndexAge(ctx, repo, root, opts.MaxIndexAge)
	if err != nil {
		return ToolEnvelope{}, err
	}
	req, ignored := spec.Request(args)
	// offset windows the result lists; the backend is asked for offset+limit.
	offset, window := 0, 0
	classes := spec.ShedClasses(args)
	if len(spec.ShedOrder) > 0 {
		if raw, ok := args["offset"]; ok && raw != nil {
			if offset = number(raw); offset < 0 {
				offset = 0
			}
			window = req.Page.Limit
			if window <= 0 {
				window = req.Limits.MaxResults
			}
			if !OnlyData(classes) {
				req.Page.Limit = offset + window
			}
		}
	}
	res, err := repo.Query(ctx, req)
	if err != nil {
		return ToolEnvelope{}, err
	}
	if window > 0 {
		res = WindowResult(res, classes, offset, window)
	}
	meta := ToolMeta{EvidenceBasis: spec.Basis, IgnoredArguments: ignored}
	if res.Provenance.Source == SourceLegacySnapshot {
		meta.EvidenceBasis = BasisLegacySnapshot
	}
	// The check already read the freshness; without it, read it now.
	if opts.MaxIndexAge <= 0 {
		fresh, _ = indexFreshness(ctx, repo, root)
	}
	meta.IndexedRevision, meta.LiveHead, meta.Stale, meta.IndexAgeSeconds = fresh.IndexedRevision, fresh.LiveHead, fresh.Stale, fresh.IndexAgeSeconds
	if opts.Sources {
		if meta.Sources, err = ResultSources(ctx, root, res); err != nil {
			return ToolEnvelope{}, err
		}
	}
	meta.TimingMS = time.Since(started).Milliseconds()
	if spec.Workspace {
		name := filepath.Base(root)
		for i := range res.Items {
			if res.Items[i].Repository == "" {
				res.Items[i].Repository = name
			}
		}
	}
	return ToolEnvelope{Result: res, Meta: meta}, nil
}

func liveHead(root string) string {
	out, err := gitexec.Runner{Dir: root}.Output("rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// WindowResult keeps entries [offset, offset+limit) of the items and of every
// data list named in paths, so a budget retry fetches exactly what was shed
// (OKF-6XT62SP2VB99 REQ-403).
func WindowResult(res QueryResult, paths []string, offset, limit int) QueryResult {
	for _, p := range paths {
		if p == "items" {
			res.Items = windowSlice(res.Items, offset, limit)
			res.Page.Returned = len(res.Items)
			res.Page.HasMore = res.Page.Total > offset+len(res.Items)
			break
		}
	}
	if len(res.Data) == 0 {
		return res
	}
	dec := json.NewDecoder(strings.NewReader(string(res.Data)))
	dec.UseNumber()
	var data any
	if dec.Decode(&data) != nil {
		return res
	}
	changed := false
	for _, p := range paths {
		if p != "data" && !strings.HasPrefix(p, "data.") {
			continue
		}
		keys := strings.Split(p, ".")[1:]
		if len(keys) == 0 {
			if list, ok := data.([]any); ok {
				data, changed = windowSlice(list, offset, limit), true
			}
			continue
		}
		parent, ok := data.(map[string]any)
		for _, k := range keys[:len(keys)-1] {
			if !ok {
				break
			}
			parent, ok = parent[k].(map[string]any)
		}
		if !ok {
			continue
		}
		last := keys[len(keys)-1]
		if list, isList := parent[last].([]any); isList {
			parent[last], changed = windowSlice(list, offset, limit), true
		}
	}
	if changed {
		if raw, err := json.Marshal(data); err == nil {
			res.Data = raw
		}
	}
	return res
}

func windowSlice[T any](list []T, offset, limit int) []T {
	if offset >= len(list) {
		return []T{}
	}
	end := len(list)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return list[offset:end]
}
