package intelligence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/indexing"
)

const intelligenceToolVersion = "pyra-intelligence/1"

type RepositoryBackend struct {
	root  string
	store *indexing.Store
	eng   *codeintel.Engine
	ops   *codeintel.Ops
}

// NewRepository creates a repository intelligence adapter rooted at root. It
// never writes outside root/.pyra/intelligence.
func NewRepository(root string) (*RepositoryBackend, error) {
	a, e := filepath.Abs(root)
	if e != nil {
		return nil, e
	}
	if real, x := filepath.EvalSymlinks(a); x == nil {
		a = real
	}
	if st, e := os.Stat(a); e != nil || !st.IsDir() {
		if e == nil {
			e = errors.New("root is not a directory")
		}
		return nil, e
	}
	s, e := indexing.NewStore(a)
	if e != nil {
		return nil, e
	}
	eng := codeintel.NewEngine(nil)
	return &RepositoryBackend{root: a, store: s, eng: eng, ops: codeintel.NewOps(eng, a)}, nil
}

var _ Repository = (*RepositoryBackend)(nil)

func (r *RepositoryBackend) Refresh(ctx context.Context, req RefreshRequest) (RefreshResult, error) {
	z := RefreshResult{Operation: OperationRefresh}
	if ctx == nil {
		ctx = context.Background()
	}
	if req.Root != "" {
		a, _ := filepath.Abs(req.Root)
		if filepath.Clean(a) != r.root {
			return z, NewError("invalid_root", OpRefresh, nil, "refresh root differs from repository root")
		}
	}
	var old indexing.Snapshot
	if !req.Full && len(req.Paths) > 0 {
		if x, e := r.store.Read(ctx); e == nil {
			old = x
		}
	}
	// Clone reused slices before removing/replacing entries. Store.Publish sorts
	// these slices in place, so sharing old snapshot backing arrays can otherwise
	// mutate the caller's previously-read snapshot.
	files := append([]indexing.FileFact(nil), old.Files...)
	syms := append([]indexing.SymbolFact(nil), old.Symbols...)
	edges := append([]indexing.EdgeFact(nil), old.Graph...)
	changed := append([]string(nil), req.Paths...)
	if req.Full || len(changed) == 0 {
		files = nil
		syms = nil
		edges = nil
		changed = nil
	}
	pathMatches := func(path, rel string) bool { return rel == "." || path == rel || strings.HasPrefix(path, rel+"/") }
	remove := func(rel string) {
		for i := len(files) - 1; i >= 0; i-- {
			if pathMatches(files[i].Path, rel) {
				files = append(files[:i], files[i+1:]...)
			}
		}
		for i := len(syms) - 1; i >= 0; i-- {
			if pathMatches(syms[i].File, rel) {
				syms = append(syms[:i], syms[i+1:]...)
			}
		}
	}
	visit := func(p, rel string) error {
		b, e := os.ReadFile(p)
		if e != nil {
			return nil
		}
		d := sha256.Sum256(b)
		facts, e := r.eng.ExtractFacts(p, rel)
		src := ""
		if len(b) <= 1<<20 {
			src = string(b)
		}
		sf := indexing.FileFact{Path: rel, Digest: hex.EncodeToString(d[:]), Bytes: int64(len(b)), Source: src, Metrics: map[string]float64{"functions": float64(len(facts.Metrics.Funcs))}}
		if e == nil {
			sf.Symbols = len(facts.Symbols)
			for _, x := range facts.Symbols {
				syms = append(syms, indexing.SymbolFact{ID: x.ID, Name: x.Name, Kind: x.Kind, File: x.File, Line: x.Line, Definition: x.IsDefinition})
			}
		}
		files = append(files, sf)
		return nil
	}
	var err error
	if changed == nil {
		err = r.ops.WalkFiles(ctx, "", visit)
	} else {
		// Normalize before sorting, and sort only this private copy of Paths.
		for i, p := range changed {
			changed[i] = filepath.ToSlash(filepath.Clean(p))
		}
		sort.Strings(changed)
		affected := map[string]bool{}
		for _, rel := range changed {
			for _, s := range syms {
				if pathMatches(s.File, rel) {
					affected[s.ID] = true
				}
			}
			remove(rel)
			if e := r.ops.WalkFiles(ctx, rel, visit); e != nil && !os.IsNotExist(e) {
				err = e
				break
			}
		}
		if len(edges) > 0 && len(affected) > 0 {
			kept := edges[:0]
			for _, e := range edges {
				if !affected[e.From] && !affected[e.To] {
					kept = append(kept, e)
				}
			}
			edges = kept
		}
	}
	if err != nil {
		return z, err
	}
	rev := req.Revision
	if rev == "" {
		rev = gitRevision(r.root)
	}
	defs := map[string]string{}
	for _, s := range syms {
		if s.Definition {
			defs[s.Name] = s.ID
		}
	}
	edgeSet := map[indexing.EdgeFact]bool{}
	for _, e := range edges {
		edgeSet[e] = true
	}
	for _, s := range syms {
		if s.Definition {
			continue
		}
		to := defs[s.Name]
		if to == "" {
			continue
		}
		from := s.ID
		ownerLine := -1
		for _, candidate := range syms {
			if candidate.Definition && candidate.File == s.File && candidate.Line <= s.Line && candidate.Line > ownerLine {
				from, ownerLine = candidate.ID, candidate.Line
			}
		}
		e := indexing.EdgeFact{From: from, To: to, Kind: "reference"}
		if !edgeSet[e] {
			edges = append(edges, e)
			edgeSet[e] = true
		}
	}
	history, ok := gitint.New(r.root, gitint.DefaultWindow)
	gitFacts := map[string]any{"available": ok}
	if ok {
		raw, _ := json.Marshal(history.Files())
		var rows []any
		_ = json.Unmarshal(raw, &rows)
		gitFacts["files"] = rows
		gitFacts["as_of"] = history.AsOf()
		gitFacts["capped"] = history.Capped()
	}
	snap := indexing.Snapshot{Revision: rev, Repository: indexing.RepositoryID(r.root), Tool: intelligenceToolVersion, Provider: "builtin", Files: files, Symbols: syms, Graph: edges, Git: gitFacts}
	if err = r.store.Publish(ctx, snap); err != nil {
		return z, NewError("publish_failed", OpRefresh, err, "snapshot publication failed")
	}
	z.Revision = rev
	z.Updated = len(files)
	z.Provenance = Provenance{Source: "working_tree", Provider: "builtin", Revision: rev, Authority: AuthorityInferred, Freshness: FreshnessFresh}
	return z, nil
}
func (r *RepositoryBackend) Query(ctx context.Context, req QueryRequest) (QueryResult, error) {
	out := QueryResult{Operation: OperationQuery}
	if ctx == nil {
		ctx = context.Background()
	}
	snap, e := r.store.Read(ctx)
	if e != nil {
		return out, NewError("unavailable", OpQuery, e, "snapshot unavailable")
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	mode := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(req.Mode)), "-", "_")
	if mode == "" {
		mode = "search"
	}
	switch mode {
	case "ask":
		mode = "answer"
	case "decision_evidence", "decisions":
		mode = "why"
	case "get_dead_code":
		mode = "dead_code"
	case "files":
		mode = "path"
	case "symbols", "definition":
		mode = "symbol"
	case "source":
		mode = "text"
	case "callers":
		mode = "blast_radius"
	case "provider_cost", "usage":
		mode = "costs"
	case "providers":
		mode = "status"
	case "hybrid":
		mode = "search"
	case "findings":
		mode = "health"
	}
	supported := map[string]bool{"search": true, "text": true, "path": true, "symbol": true, "get_symbol": true, "search_codebase": true, "dependency_path": true, "get_dependency_path": true, "execution_flows": true, "get_execution_flows": true, "blast_radius": true, "get_blast_radius": true, "architecture": true, "get_architecture": true, "conformance": true, "get_conformance": true, "health": true, "get_health": true, "dead_code": true, "risk": true, "get_risk": true, "get_change_risk": true, "refactoring": true, "refactoring_proposal": true, "review": true, "generate_refactoring_code": true, "why": true, "get_why": true, "overview": true, "get_overview": true, "answer": true, "get_answer": true, "context": true, "get_context": true, "list_repos": true, "costs": true, "get_costs": true, "status": true, "get_status": true}
	if !supported[mode] {
		return out, NewError("unsupported_mode", OpQuery, nil, "query mode %q is not supported", req.Mode)
	}
	queryText := req.Text
	if strings.TrimSpace(queryText) == "" && len(req.Targets) > 0 {
		queryText = strings.Join(req.Targets, " ")
	}
	q := strings.ToLower(strings.TrimSpace(queryText))
	add := func(id, title, summary, path, symbol string, score float64, kind EvidenceKind) {
		if ctx.Err() != nil {
			return
		}
		out.Items = append(out.Items, QueryItem{ID: id, Title: title, Summary: summary, Path: path, Symbol: symbol, Score: score, Authority: AuthorityInferred, Freshness: FreshnessFresh, Evidence: []Evidence{{Kind: kind, Authority: AuthorityInferred, Freshness: FreshnessFresh, Repository: snap.Repository, Path: path, Symbol: symbol, Revision: snap.Revision}}})
	}
	contains := func(v string) bool { return q == "" || strings.Contains(strings.ToLower(v), q) }
	if mode == "search" || mode == "text" || mode == "path" || mode == "symbol" || mode == "get_symbol" || mode == "search_codebase" {
		for _, f := range snap.Files {
			match := contains(f.Path)
			if mode == "text" {
				match = contains(f.Source)
			}
			if mode == "search" {
				match = contains(f.Path + " " + f.Source)
			}
			if match && (mode == "path" || mode == "text" || mode == "search") {
				add("file:"+f.Path, f.Path, "file snapshot", f.Path, "", 1, EvidenceExact)
			}
		}
		for _, s := range snap.Symbols {
			if (mode == "symbol" || mode == "get_symbol" || mode == "search_codebase" || mode == "search" || mode == "text") && contains(s.Name+" "+s.ID+" "+s.File) {
				add(s.ID, s.Name, s.Kind, s.File, s.Name, 1, EvidenceStructural)
			}
		}
	}
	if mode == "overview" || mode == "get_overview" {
		add("repository:"+snap.Repository, "Repository overview", fmt.Sprintf("%d files, %d symbols, %d edges", len(snap.Files), len(snap.Symbols), len(snap.Graph)), "", "", 1, EvidenceMeasured)
	}
	if mode == "list_repos" {
		var manifest struct {
			Repositories []struct {
				Identity struct {
					ID            string `json:"id"`
					Name          string `json:"name"`
					CanonicalPath string `json:"canonical_path"`
				} `json:"identity"`
			} `json:"repositories"`
		}
		path := filepath.Join(r.root, ".pyra", "intelligence", "workspace.json")
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &manifest) == nil && len(manifest.Repositories) > 0 {
			for _, member := range manifest.Repositories {
				add("repository:"+member.Identity.ID, member.Identity.Name, "workspace repository; independent snapshot freshness", member.Identity.CanonicalPath, "", 1, EvidenceMeasured)
			}
		} else {
			add("repository:"+snap.Repository, filepath.Base(r.root), "current repository; independent snapshot freshness", r.root, "", 1, EvidenceMeasured)
		}
	}
	if mode == "costs" || mode == "get_costs" || mode == "status" || mode == "get_status" {
		add("status:"+snap.Revision, "Snapshot status", fmt.Sprintf("provider=%s revision=%s", snap.Provider, snap.Revision), "", "", 1, EvidenceMeasured)
	}
	if mode == "why" || mode == "get_why" {
		for _, e := range snap.Graph {
			if contains(e.From) || contains(e.To) {
				add("edge:"+e.From+"->"+e.To, e.Kind, "graph relationship", "", e.From+" -> "+e.To, 1, EvidenceStructural)
			}
		}
		if len(out.Items) == 0 {
			for _, f := range snap.Files {
				if contains(f.Path) {
					add("git:"+f.Path, "Git history", "history-backed file evidence", f.Path, "", .5, EvidenceMeasured)
				}
			}
		}
	}
	if mode == "architecture" || mode == "get_architecture" {
		for _, e := range snap.Graph {
			if e.From != e.To {
				add("coupling:"+e.From+"->"+e.To, "Coupling", e.Kind, "", "", 1, EvidenceStructural)
			}
		}
	}
	if mode == "conformance" || mode == "get_conformance" {
		for _, s := range snap.Symbols {
			refs := 0
			for _, e := range snap.Graph {
				if e.To == s.ID {
					refs++
				}
			}
			add("conformance:"+s.ID, s.Name, fmt.Sprintf("graph facts: %d incoming references", refs), s.File, s.Name, float64(refs), EvidenceStructural)
		}
	}
	if mode == "health" || mode == "get_health" || mode == "dead_code" {
		incoming := map[string]int{}
		for _, e := range snap.Graph {
			incoming[e.To]++
		}
		for _, s := range snap.Symbols {
			if s.Definition && incoming[s.ID] == 0 {
				add("dead:"+s.ID, s.Name, "no incoming graph references", s.File, s.Name, .25, EvidenceInferred)
			}
		}
	}
	if mode == "risk" || mode == "get_risk" || mode == "get_change_risk" {
		for _, f := range snap.Files {
			if q == "" || strings.Contains(strings.ToLower(f.Path), q) {
				score := float64(f.Bytes) + float64(f.Symbols*10)
				add("risk:"+f.Path, f.Path, fmt.Sprintf("risk components: size=%d symbols=%d", f.Bytes, f.Symbols), f.Path, "", score, EvidenceMeasured)
			}
		}
	}
	if mode == "refactoring" || mode == "refactoring_proposal" || mode == "review" || mode == "generate_refactoring_code" {
		incoming := map[string]int{}
		for _, edge := range snap.Graph {
			incoming[edge.To]++
		}
		files := make(map[string]string, len(snap.Files))
		for _, file := range snap.Files {
			files[file.Path] = file.Source
		}
		for _, symbol := range snap.Symbols {
			if !symbol.Definition || incoming[symbol.ID] != 0 || !contains(symbol.Name+" "+symbol.File) {
				continue
			}
			metrics, err := r.ops.Metrics(symbol.File)
			if err != nil {
				continue
			}
			for _, fn := range metrics.Funcs {
				if fn.Name != symbol.Name || fn.StartLine < 1 || fn.EndLine < fn.StartLine {
					continue
				}
				lines := strings.Split(files[symbol.File], "\n")
				if fn.EndLine > len(lines) {
					continue
				}
				var patch strings.Builder
				fmt.Fprintf(&patch, "--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,0 @@\n", symbol.File, symbol.File, fn.StartLine, fn.EndLine-fn.StartLine+1, fn.StartLine)
				for _, line := range lines[fn.StartLine-1 : fn.EndLine] {
					patch.WriteByte('-')
					patch.WriteString(line)
					patch.WriteByte('\n')
				}
				add("proposal:"+symbol.ID, "Remove unreferenced "+symbol.Name, patch.String(), symbol.File, symbol.Name, 1, EvidenceInferred)
				break
			}
		}
	}
	if mode == "context" || mode == "get_context" {
		for _, f := range snap.Files {
			if contains(f.Path) || contains(f.Source) {
				add("context:"+f.Path, f.Path, "bounded source context", f.Path, "", 1, EvidenceExact)
			}
		}
	}
	if mode == "answer" || mode == "get_answer" {
		var citations []Evidence
		var sources []string
		for _, f := range snap.Files {
			if contains(f.Path) || contains(f.Source) {
				sources = append(sources, f.Path)
				citations = append(citations, Evidence{Kind: EvidenceExact, Authority: AuthorityInferred, Freshness: FreshnessFresh, Repository: snap.Repository, Path: f.Path, Revision: snap.Revision})
				if len(citations) == 5 {
					break
				}
			}
		}
		if len(citations) > 0 {
			answerHash := sha256.Sum256([]byte(strings.Join(sources, "\x00")))
			out.Items = append(out.Items, QueryItem{
				ID:        "answer:" + hex.EncodeToString(answerHash[:8]),
				Title:     "Evidence-bounded answer",
				Summary:   fmt.Sprintf("Repository evidence for %q is present in %s. retrieval_quality=exact; citations=%d", strings.TrimSpace(queryText), strings.Join(sources, ", "), len(citations)),
				Score:     1,
				Authority: AuthorityInferred,
				Freshness: FreshnessFresh,
				Evidence:  citations,
			})
		}
	}
	if mode == "dependency_path" || mode == "get_dependency_path" {
		adj := map[string][]string{}
		for _, e := range snap.Graph {
			adj[e.From] = append(adj[e.From], e.To)
		}
		for k := range adj {
			sort.Strings(adj[k])
		}
		parts := strings.Fields(req.Text)
		if len(parts) >= 2 {
			from, to := parts[0], parts[1]
			for _, s := range snap.Symbols {
				if !s.Definition {
					continue
				}
				if strings.EqualFold(s.Name, from) {
					from = s.ID
				}
				if strings.EqualFold(s.Name, to) {
					to = s.ID
				}
			}
			prev := map[string]string{from: ""}
			queue := []string{from}
			for len(queue) > 0 {
				id := queue[0]
				queue = queue[1:]
				if id == to {
					break
				}
				for _, n := range adj[id] {
					if _, ok := prev[n]; !ok {
						prev[n] = id
						queue = append(queue, n)
					}
				}
			}
			if _, ok := prev[to]; ok {
				path := []string{}
				for id := to; id != ""; id = prev[id] {
					path = append(path, id)
				}
				for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				for i, id := range path {
					add("path:"+id, id, fmt.Sprintf("shortest dependency path step %d/%d", i+1, len(path)), "", id, 1, EvidenceStructural)
				}
			}
		}
	}
	// Graph traversals use stable symbol IDs and bounded BFS, including cycles.
	if mode == "execution_flows" || mode == "get_execution_flows" || mode == "blast_radius" || mode == "get_blast_radius" {
		adj := map[string][]string{}
		rev := map[string][]string{}
		for _, e := range snap.Graph {
			adj[e.From] = append(adj[e.From], e.To)
			rev[e.To] = append(rev[e.To], e.From)
		}
		for k := range adj {
			sort.Strings(adj[k])
			sort.Strings(rev[k])
		}
		starts := []string{}
		for _, s := range snap.Symbols {
			if contains(s.Name) || contains(s.ID) {
				starts = append(starts, s.ID)
			}
		}
		sort.Strings(starts)
		seen := map[string]bool{}
		queue := starts
		depth := 0
		max := req.Limits.MaxDepth
		if max <= 0 {
			max = 32
		}
		for len(queue) > 0 && depth <= max {
			next := []string{}
			for _, id := range queue {
				if seen[id] {
					continue
				}
				seen[id] = true
				add("reach:"+id, id, fmt.Sprintf("traversal depth %d", depth), "", id, 1, EvidenceStructural)
				neighbors := adj[id]
				if mode == "blast_radius" || mode == "get_blast_radius" {
					neighbors = rev[id]
				}
				for _, n := range neighbors {
					if !seen[n] {
						next = append(next, n)
					}
				}
			}
			queue = next
			depth++
		}
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	sort.Slice(out.Items, func(i, j int) bool {
		if out.Items[i].ID == out.Items[j].ID {
			return out.Items[i].Title < out.Items[j].Title
		}
		return out.Items[i].ID < out.Items[j].ID
	})
	limit := req.Page.Limit
	if limit <= 0 {
		limit = req.Limits.MaxResults
	}
	if limit <= 0 {
		limit = 100
	}
	start := 0
	if req.Page.Cursor != "" {
		start = len(out.Items)
		for i := range out.Items {
			if out.Items[i].ID > req.Page.Cursor {
				start = i
				break
			}
		}
	}
	total := len(out.Items)
	end := start + limit
	if end > total {
		end = total
	}
	items := out.Items[start:end]
	out.Items = items
	out.Page = PageInfo{Limit: limit, Returned: len(items), Total: total, HasMore: end < total}
	if out.Page.HasMore {
		out.Page.NextCursor = items[len(items)-1].ID
	}
	out.Provenance = Provenance{Source: "snapshot", Provider: snap.Provider, Revision: snap.Revision, Authority: AuthorityInferred, Freshness: FreshnessFresh}
	return out, nil
}
func (r *RepositoryBackend) Mutate(ctx context.Context, req MutateRequest) (MutateResult, error) {
	return MutateResult{Operation: OperationMutate, Action: req.Action, Provenance: Provenance{Authority: AuthorityUnverified, Freshness: FreshnessUnavailable}}, NewError("read_only", OpMutate, nil, "repository intelligence is read-only")
}
func (r *RepositoryBackend) Status(ctx context.Context, req StatusRequest) (StatusResult, error) {
	out := StatusResult{Operation: OperationStatus, Freshness: FreshnessUnavailable}
	snap, e := r.store.Read(ctx)
	if e != nil {
		if os.IsNotExist(e) {
			out.Warnings = []string{"snapshot unavailable"}
		} else {
			out.Warnings = []string{"snapshot corrupt or rebuilding"}
		}
		out.Provenance = Provenance{Source: "snapshot", Authority: AuthorityUnverified, Freshness: FreshnessUnavailable}
		return out, nil
	}
	out.Available = true
	out.Revision = snap.Revision
	out.Freshness = FreshnessFresh
	if live := gitRevision(r.root); live != "working-tree" && live != snap.Revision {
		out.Freshness = FreshnessStale
		out.Warnings = []string{"snapshot revision differs from working tree"}
	}
	out.Counts = Counts{Files: len(snap.Files), Symbols: len(snap.Symbols)}
	out.Providers = []string{snap.Provider}
	out.Provenance = Provenance{Source: "snapshot", Provider: snap.Provider, Revision: snap.Revision, Authority: AuthorityInferred, Freshness: out.Freshness}
	return out, nil
}
func gitRevision(root string) string {
	c := exec.Command("git", "-C", root, "rev-parse", "HEAD")
	b, e := c.Output()
	if e != nil {
		return "working-tree"
	}
	rev := strings.TrimSpace(string(b))
	d := exec.Command("git", "-C", root, "status", "--porcelain")
	sb, e := d.Output()
	if e == nil && len(sb) > 0 {
		h := sha256.Sum256(sb)
		rev += "-dirty-" + hex.EncodeToString(h[:])
	}
	return rev
}

// Watch polls the ignore-aware file view with a bounded debounce and shares
// Refresh's atomic publication and cancellation semantics.
func (r *RepositoryBackend) Watch(ctx context.Context, debounce time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if debounce < 25*time.Millisecond {
		debounce = 25 * time.Millisecond
	}
	if debounce > 10*time.Second {
		debounce = 10 * time.Second
	}
	t := time.NewTicker(debounce)
	defer t.Stop()
	var last string
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			h := sha256.New()
			if err := r.ops.WalkFiles(ctx, "", func(p, _ string) error {
				b, e := os.ReadFile(p)
				if e == nil {
					h.Write([]byte(p))
					h.Write(b)
				}
				return nil
			}); err != nil {
				return err
			}
			now := hex.EncodeToString(h.Sum(nil))
			if now == last {
				continue
			}
			if _, err := r.Refresh(ctx, RefreshRequest{Operation: OperationRefresh, Full: true}); err != nil {
				return err
			}
			last = now
		}
	}
}
