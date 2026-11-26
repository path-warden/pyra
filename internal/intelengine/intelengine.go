// Package intelengine adapts Pyra's deterministic analysis engines (change risk,
// git intelligence, the code graph, and code health conventions) to the
// intelligence.Analyzer seam, so repository-intelligence faces (CLI, MCP, HTTP)
// return the same analysis as their CLI counterparts (OKF-27TJ9XVBF6DY,
// OKF-7A7VSFGH6Q3B).
//
// It lives outside internal/canon/...; the authority path may not import it
// (the intelligence architecture boundary test enforces this). It reads Canon
// only through the store's read APIs and never writes Canon.
package intelengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/store"
)

// Traversal bounds.
const (
	defaultFlowDepth = 6
	maxFlowDepth     = 12
	maxFlows         = 20
	maxDirPartners   = 10
	maxTopHotspots   = 20
)

// Engine implements intelligence.Analyzer for one repository root. The code
// graph, git history, and PageRank are built once per repository state and
// reused until HEAD or the working tree changes.
type Engine struct {
	root string

	mu       sync.Mutex
	stateKey string
	graph    *codegraph.Graph
	rank     map[string]float64
	hist     *gitint.History
	histOK   bool
}

var _ intelligence.Analyzer = (*Engine)(nil)

// New returns an Engine bound to root.
func New(root string) *Engine {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return &Engine{root: abs}
}

// ChangeRisk scores a change with the same engine, inputs, and marshalling as
// `pyra risk --json` (OKF-27TJ9XVBF6DY REQ-101–REQ-103).
func (e *Engine) ChangeRisk(ctx context.Context, sel intelligence.ChangeSelector) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch, err := toChange(sel)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(e.root)
	if err != nil {
		return nil, err
	}
	var st *store.Store
	if s, err := store.Load(e.root, cfg); err == nil {
		st = s
		defer func() { _ = st.Close() }()
	}
	rep, err := changerisk.Assess(e.root, e.root, ch, st, codeintel.NewOps(nil, e.root), changerisk.Options{Baseline: changerisk.DefaultBaseline})
	if err != nil {
		return nil, err
	}
	return changerisk.MarshalReport(rep)
}

func toChange(sel intelligence.ChangeSelector) (changerisk.Change, error) {
	switch sel.Mode {
	case "", intelligence.ChangeModeStaged:
		return changerisk.Change{Mode: changerisk.ModeStaged}, nil
	case intelligence.ChangeModeCommit:
		if err := validateRef("ref", sel.Ref); err != nil {
			return changerisk.Change{}, err
		}
		return changerisk.Change{Mode: changerisk.ModeCommit, SHA: sel.Ref}, nil
	case intelligence.ChangeModeRange:
		if err := validateRef("base", sel.Base); err != nil {
			return changerisk.Change{}, err
		}
		if err := validateRef("head", sel.Head); err != nil {
			return changerisk.Change{}, err
		}
		return changerisk.Change{Mode: changerisk.ModeRange, Base: sel.Base, Head: sel.Head}, nil
	}
	return changerisk.Change{}, intelligence.NewError("invalid_request", intelligence.OpQuery, intelligence.ErrInvalidRequest, "unknown change selector mode %q", sel.Mode)
}

// validateRef rejects selector values that git could read as options or as more
// than one revision. Selectors reach `git` argument lists from MCP and HTTP
// callers, so a value such as "--output=<file>" must never pass through.
func validateRef(field, ref string) error {
	reject := func(reason string) error {
		return intelligence.NewError("invalid_request", intelligence.OpQuery, intelligence.ErrInvalidRequest, "change selector %s %s", field, reason)
	}
	switch {
	case ref == "":
		return reject("is required")
	case strings.HasPrefix(ref, "-"):
		return reject("must not start with '-'")
	case strings.Contains(ref, ".."):
		return reject("must be a single revision (use base and head for a range)")
	case len(ref) > 256:
		return reject("is too long")
	}
	for _, r := range ref {
		if r <= ' ' || r == 0x7f {
			return reject("must not contain whitespace or control characters")
		}
	}
	return nil
}

// load returns the graph, PageRank scores, and history for the current
// repository state, rebuilding them when HEAD or the working tree changed.
func (e *Engine) load(ctx context.Context) (*codegraph.Graph, map[string]float64, *gitint.History, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, false, err
	}
	key := stateKey(e.root)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.graph != nil && key != "" && key == e.stateKey {
		return e.graph, e.rank, e.hist, e.histOK, nil
	}
	ops := codeintel.NewOps(nil, e.root)
	g, err := codegraph.Build(ops, e.codeRoots(), codegraph.Options{})
	if err != nil {
		return nil, nil, nil, false, intelligence.NewError("unavailable", intelligence.OpQuery, err, "code graph unavailable")
	}
	rank := map[string]float64{}
	for _, c := range g.PageRank() {
		rank[c.ID] = c.Score
	}
	h, ok := gitint.New(e.root, gitint.DefaultWindow)
	e.stateKey, e.graph, e.rank, e.hist, e.histOK = key, g, rank, h, ok
	return g, rank, h, ok, nil
}

func (e *Engine) codeRoots() []string {
	cfg, err := config.Load(e.root)
	roots := cfg.CodeRoots
	if err != nil || len(roots) == 0 {
		roots = []string{"."}
	}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		out = append(out, filepath.Join(e.root, r))
	}
	return out
}

// stateKey identifies the repository state: HEAD plus a digest of the working
// tree status. It is "" outside git, which disables caching.
func stateKey(root string) string {
	head, err := gitexec.Runner{Dir: root}.Output("rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	status, err := gitexec.Runner{Dir: root}.Output(append([]string{"status", "--porcelain", "--", "."}, statepath.Excludes(root)...)...)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(status)
	return strings.TrimSpace(string(head)) + ":" + hex.EncodeToString(sum[:])
}

// relTarget converts a target to a clean repo-relative slash path. ok=false when
// it lies outside the root.
func (e *Engine) relTarget(target string) (string, bool) {
	t := strings.TrimSpace(target)
	if filepath.IsAbs(t) {
		// Resolve symlinks in the path (for example macOS /var → /private/var)
		// so it compares correctly with the canonical root.
		rel, err := filepath.Rel(e.root, resolveExistingPrefix(t))
		if err != nil {
			return "", false
		}
		t = rel
	}
	t = filepath.ToSlash(filepath.Clean(t))
	if t == ".." || strings.HasPrefix(t, "../") {
		return "", false
	}
	return t, true
}

// resolveExistingPrefix resolves symlinks in the longest existing ancestor of
// the absolute path p and re-appends the remaining, not-yet-existing elements.
func resolveExistingPrefix(p string) string {
	existing, rest := filepath.Clean(p), ""
	for {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return filepath.Clean(p)
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

func (e *Engine) exists(rel string) bool {
	st, err := os.Stat(filepath.Join(e.root, filepath.FromSlash(rel)))
	return err == nil && !st.IsDir()
}

// TargetRisk returns per-target risk signals in request order
// (OKF-27TJ9XVBF6DY REQ-201–REQ-205). With no targets it returns the top git
// hotspots.
func (e *Engine) TargetRisk(ctx context.Context, targets []string) ([]intelligence.TargetRisk, error) {
	g, _, h, histOK, err := e.load(ctx)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		if !histOK {
			return []intelligence.TargetRisk{}, nil
		}
		for _, f := range h.Hotspots() {
			targets = append(targets, f.Path)
			if len(targets) == maxTopHotspots {
				break
			}
		}
	}
	ops := codeintel.NewOps(nil, e.root)
	out := make([]intelligence.TargetRisk, 0, len(targets))
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, e.targetRisk(ctx, ops, g, h, target))
	}
	return out, nil
}

func (e *Engine) targetRisk(ctx context.Context, ops *codeintel.Ops, g *codegraph.Graph, h *gitint.History, target string) intelligence.TargetRisk {
	tr := intelligence.TargetRisk{Target: target}
	rel, ok := e.relTarget(target)
	if !ok {
		tr.UnresolvedReason = intelligence.UnresolvedOutsideRoot
		return tr
	}
	st, err := os.Stat(filepath.Join(e.root, filepath.FromSlash(rel)))
	if err != nil {
		tr.UnresolvedReason = intelligence.UnresolvedNotIndexed
		return tr
	}
	var files []string
	if st.IsDir() {
		_ = ops.WalkFiles(ctx, rel, func(_, fileRel string) error {
			files = append(files, filepath.ToSlash(fileRel))
			return nil
		})
		sort.Strings(files)
		if len(files) == 0 {
			tr.UnresolvedReason = intelligence.UnresolvedEmptyDirectory
			return tr
		}
	} else {
		files = []string{rel}
	}
	tr.Resolved = true
	if st.IsDir() {
		tr.Files = len(files)
	}
	tr.Signals = e.signals(g, h, files)
	return tr
}

// signals aggregates risk evidence over files. For one file the values are the
// file's own; for a directory the hotspot is the mean, prior fixes are summed,
// the bus factor is the minimum over files with history, the owner is the
// primary owner of the most files, and partners/dependents exclude members.
func (e *Engine) signals(g *codegraph.Graph, h *gitint.History, files []string) *intelligence.RiskSignal {
	member := make(map[string]bool, len(files))
	for _, f := range files {
		member[f] = true
	}
	sig := &intelligence.RiskSignal{CoChange: []intelligence.Partner{}}
	owners := map[string]int{}
	partners := map[string]int{}
	busSet := false
	var hotspot float64
	needTests, untested := 0, 0
	for _, f := range files {
		if h != nil {
			if fh := h.File(f); fh != nil {
				hotspot += fh.TemporalHotspot
				sig.PriorFixes += fh.PriorDefectCount
				if fh.PrimaryOwner != "" {
					owners[fh.PrimaryOwner]++
				}
				if !busSet || fh.BusFactor < sig.BusFactor {
					sig.BusFactor, busSet = fh.BusFactor, true
				}
				if len(files) == 1 {
					sig.Owner, sig.OwnerShare = fh.PrimaryOwner, fh.PrimaryOwnerPct
				}
				for _, p := range h.CoChangePartners(f) {
					if !member[p.Path] {
						partners[p.Path] += p.Count
					}
				}
			}
		}
		switch changerisk.TestGap(f, e.exists) {
		case changerisk.TestGapTested:
			needTests++
		case changerisk.TestGapUntested:
			needTests++
			untested++
		}
	}
	sig.Hotspot = hotspot / float64(len(files))
	if len(files) > 1 && len(owners) > 0 {
		best, n := "", -1
		for o, c := range owners {
			if c > n || (c == n && o < best) {
				best, n = o, c
			}
		}
		sig.Owner, sig.OwnerShare = best, float64(n)/float64(len(files))
	}
	for p, c := range partners {
		sig.CoChange = append(sig.CoChange, intelligence.Partner{Path: p, Count: c})
	}
	sort.Slice(sig.CoChange, func(i, j int) bool {
		if sig.CoChange[i].Count != sig.CoChange[j].Count {
			return sig.CoChange[i].Count > sig.CoChange[j].Count
		}
		return sig.CoChange[i].Path < sig.CoChange[j].Path
	})
	if len(files) > 1 && len(sig.CoChange) > maxDirPartners {
		sig.CoChange = sig.CoChange[:maxDirPartners]
	}
	dependents := map[string]bool{}
	if g != nil {
		for _, f := range files {
			for _, id := range g.Files[f] {
				for _, from := range g.In[id] {
					if n := g.Symbols[from]; n != nil && !member[n.File] {
						dependents[from] = true
					}
				}
			}
		}
	}
	sig.Dependents = len(dependents)
	switch {
	case needTests == 0:
		sig.TestGap = intelligence.TestGapUnknown
	case untested > 0:
		sig.TestGap = intelligence.TestGapUntested
	default:
		sig.TestGap = intelligence.TestGapTested
	}
	return sig
}

// resolveSymbols maps a target to graph symbol IDs: an exact symbol ID, a file
// path, a directory prefix, or a definition name, in that order.
func (e *Engine) resolveSymbols(g *codegraph.Graph, target string) []string {
	t := strings.TrimSpace(target)
	if t == "" {
		return nil
	}
	if _, ok := g.Symbols[t]; ok {
		return []string{t}
	}
	if rel, ok := e.relTarget(t); ok {
		if ids := g.Files[rel]; len(ids) > 0 {
			return append([]string(nil), ids...)
		}
		var ids []string
		for _, id := range g.Order {
			if strings.HasPrefix(g.Symbols[id].File, rel+"/") {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			return ids
		}
	}
	var ids []string
	for _, id := range g.Order {
		if g.Symbols[id].Name == t {
			ids = append(ids, id)
		}
	}
	return ids
}

// confidenceFloor returns the requested edge-confidence floor, or the default
// floor that excludes name_ambiguous edges (OKF-N3GWW3KZRC56 REQ-302,
// REQ-303).
func confidenceFloor(p *float64) float64 {
	if p == nil {
		return codegraph.DefaultMinConfidence
	}
	return *p
}

// BlastRadius traverses reverse edges of at least the confidence floor from
// the target's symbols (OKF-27TJ9XVBF6DY REQ-301–REQ-303).
func (e *Engine) BlastRadius(ctx context.Context, req intelligence.BlastRequest) (intelligence.BlastResult, error) {
	depth := req.Depth
	if depth <= 0 {
		depth = intelligence.DefaultBlastDepth
	}
	if depth > intelligence.MaxBlastDepth {
		depth = intelligence.MaxBlastDepth
	}
	floor := confidenceFloor(req.MinConfidence)
	res := intelligence.BlastResult{Target: req.Target, Depth: depth, MinConfidence: floor, Dependents: []intelligence.Hop{}}
	g, _, _, _, err := e.load(ctx)
	if err != nil {
		return res, err
	}
	roots := e.resolveSymbols(g, req.Target)
	if len(roots) == 0 {
		res.UnresolvedReason = intelligence.UnresolvedUnknownSymbol
		return res, nil
	}
	res.Resolved, res.Roots = true, roots
	if err := ctx.Err(); err != nil {
		return res, err
	}
	for _, h := range g.ReverseWithin(roots, depth, floor) {
		n := g.Symbols[h.ID]
		conf := h.MinConfidence
		res.Dependents = append(res.Dependents, intelligence.Hop{ID: h.ID, Name: n.Name, File: n.File, Hops: h.Depth, MinConfidence: &conf})
	}
	return res, nil
}

// onward classifies the outgoing edges of id against the floor: the symbols
// they reach, and whether any edge was cut by the floor or led to an external
// package node.
func onward(g *codegraph.Graph, id string, floor float64) (next []string, belowFloor, external bool) {
	for _, e := range g.OutEdges(id) {
		switch {
		case g.IsExternal(e.To):
			external = true
		case e.Confidence < floor:
			belowFloor = true
		default:
			next = append(next, e.To)
		}
	}
	return next, belowFloor, external
}

// DependencyPath returns the shortest forward path over edges of at least the
// confidence floor between two targets, or the nearest common dependency
// (OKF-27TJ9XVBF6DY REQ-304, REQ-306).
func (e *Engine) DependencyPath(ctx context.Context, req intelligence.PathRequest) (intelligence.PathResult, error) {
	from, to := req.From, req.To
	floor := confidenceFloor(req.MinConfidence)
	res := intelligence.PathResult{From: from, To: to, MinConfidence: floor}
	g, _, _, _, err := e.load(ctx)
	if err != nil {
		return res, err
	}
	sources, targets := e.resolveSymbols(g, from), e.resolveSymbols(g, to)
	if len(sources) == 0 || len(targets) == 0 {
		missing := from
		if len(sources) > 0 {
			missing = to
		}
		return res, intelligence.NewError("unresolved_target", intelligence.OpQuery, intelligence.ErrInvalidRequest, "dependency path endpoint %q resolves to no symbol", missing)
	}
	isTarget := map[string]bool{}
	for _, id := range targets {
		isTarget[id] = true
	}
	prev := map[string]string{}
	queue := []string{}
	for _, id := range sources {
		prev[id] = ""
		queue = append(queue, id)
	}
	cut, external := false, false
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		id := queue[0]
		queue = queue[1:]
		if isTarget[id] {
			for n := id; n != ""; n = prev[n] {
				res.Path = append(res.Path, n)
			}
			for i, j := 0, len(res.Path)-1; i < j; i, j = i+1, j-1 {
				res.Path[i], res.Path[j] = res.Path[j], res.Path[i]
			}
			res.Found, res.Termination = true, intelligence.TerminationReachedTarget
			return res, nil
		}
		next, below, ext := onward(g, id, floor)
		cut, external = cut || below, external || ext
		for _, n := range next {
			if _, seen := prev[n]; !seen {
				prev[n] = id
				queue = append(queue, n)
			}
		}
	}
	a, b := forwardDistances(g, sources, floor), forwardDistances(g, targets, floor)
	best, bestD := "", -1
	for id, da := range a {
		db, ok := b[id]
		if !ok {
			continue
		}
		if d := da + db; bestD < 0 || d < bestD || (d == bestD && id < best) {
			best, bestD = id, d
		}
	}
	res.NearestCommon = best
	switch {
	case cut:
		res.Termination = intelligence.TerminationConfidenceFloor
	case external:
		res.Termination = intelligence.TerminationExternal
	default:
		res.Termination = intelligence.TerminationLeaf
	}
	return res, nil
}

func forwardDistances(g *codegraph.Graph, sources []string, floor float64) map[string]int {
	dist := map[string]int{}
	for _, id := range sources {
		dist[id] = 0
	}
	for _, h := range g.ForwardWithin(sources, 0, floor) {
		dist[h.ID] = h.Depth
	}
	return dist
}

// ExecutionFlows follows, from each entry point, the most central unvisited
// callee reachable over edges of at least the confidence floor until the path
// ends, and ranks the flows by the summed PageRank of their members
// (OKF-27TJ9XVBF6DY REQ-305, REQ-306).
func (e *Engine) ExecutionFlows(ctx context.Context, req intelligence.FlowsRequest) (intelligence.FlowsResult, error) {
	depth := req.Depth
	floor := confidenceFloor(req.MinConfidence)
	res := intelligence.FlowsResult{Flows: []intelligence.Flow{}, MinConfidence: floor}
	if depth <= 0 {
		depth = defaultFlowDepth
	}
	if depth > maxFlowDepth {
		depth = maxFlowDepth
	}
	g, rank, _, _, err := e.load(ctx)
	if err != nil {
		return res, err
	}
	var starts []string
	if len(req.Entries) == 0 {
		starts = g.Reachability().EntryPoints
	} else {
		seen := map[string]bool{}
		for _, entry := range req.Entries {
			for _, id := range e.resolveSymbols(g, entry) {
				if !seen[id] {
					seen[id] = true
					starts = append(starts, id)
				}
			}
		}
		sort.Strings(starts)
	}
	for _, start := range starts {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		flow := intelligence.Flow{Entry: start, Nodes: []string{start}, Score: rank[start]}
		onPath := map[string]bool{start: true}
		cur := start
		for {
			out, below, external := onward(g, cur, floor)
			if len(out) == 0 {
				switch {
				case below:
					flow.Termination = intelligence.TerminationConfidenceFloor
				case external:
					flow.Termination = intelligence.TerminationExternal
				default:
					flow.Termination = intelligence.TerminationLeaf
				}
				break
			}
			if len(flow.Nodes) > depth {
				flow.Termination = intelligence.TerminationDepthLimit
				break
			}
			next := ""
			for _, n := range out {
				if onPath[n] {
					continue
				}
				if next == "" || rank[n] > rank[next] || (rank[n] == rank[next] && n < next) {
					next = n
				}
			}
			if next == "" {
				flow.Termination = intelligence.TerminationCycle
				break
			}
			onPath[next] = true
			flow.Nodes = append(flow.Nodes, next)
			flow.Score += rank[next]
			cur = next
		}
		res.Flows = append(res.Flows, flow)
	}
	sort.SliceStable(res.Flows, func(i, j int) bool {
		if res.Flows[i].Score != res.Flows[j].Score {
			return res.Flows[i].Score > res.Flows[j].Score
		}
		return res.Flows[i].Entry < res.Flows[j].Entry
	})
	if len(res.Flows) > maxFlows {
		res.Flows = res.Flows[:maxFlows]
	}
	return res, nil
}
