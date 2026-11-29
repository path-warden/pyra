package intelligence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/indexing"
	"github.com/chasedputnam/pyra/internal/patchcheck"
	"github.com/chasedputnam/pyra/internal/statepath"
)

const intelligenceToolVersion = "pyra-intelligence/1"

// extractHook, when a test sets it, is called with each file Refresh extracts.
var extractHook func(rel string)

type RepositoryBackend struct {
	root     string
	store    *indexing.Store
	eng      *codeintel.Engine
	ops      *codeintel.Ops
	analyzer Analyzer
}

// WithAnalyzer injects the engine adapter that serves the analyzer-backed query
// modes and returns the receiver. Without one those modes report unavailable.
func (r *RepositoryBackend) WithAnalyzer(a Analyzer) *RepositoryBackend {
	r.analyzer = a
	return r
}

// Root returns the repository root the backend is bound to.
func (r *RepositoryBackend) Root() string { return r.root }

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
		if real, err := filepath.EvalSymlinks(a); err == nil {
			a = real
		}
		if filepath.Clean(a) != r.root {
			return z, NewError("invalid_root", OpRefresh, nil, "refresh root differs from repository root")
		}
	}
	var old indexing.Snapshot
	changed := append([]string(nil), req.Paths...)
	_, imported := r.store.ImportedRevision()
	switch {
	case req.Full:
	case len(changed) == 0 && imported:
		// After an import, a no-path update brings the snapshot to the working
		// tree by re-extracting only the files whose content differs from it
		// (OKF-GRGF6NN9NVWE REQ-1004, design 3.9). A snapshot it cannot build on
		// gets a full rebuild.
		if x, e := r.store.Read(ctx); e == nil && !x.Legacy && x.Tool == intelligenceToolVersion {
			diff, rebuild, e := r.changedSince(ctx, x)
			if e != nil {
				return z, e
			}
			if !rebuild {
				old = x
				changed = append(make([]string, 0, len(diff)), diff...)
			}
		}
	case len(changed) > 0:
		// A legacy snapshot's edges carry no resolution metadata; edges are
		// rebuilt below in any case.
		if x, e := r.store.Read(ctx); e == nil && !x.Legacy {
			old = x
		}
	}
	// Clone reused slices before removing/replacing entries. Store.Publish sorts
	// these slices in place, so sharing old snapshot backing arrays can otherwise
	// mutate the caller's previously-read snapshot.
	files := append([]indexing.FileFact(nil), old.Files...)
	syms := append([]indexing.SymbolFact(nil), old.Symbols...)
	if req.Full || changed == nil {
		files = nil
		syms = nil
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
		if extractHook != nil {
			extractHook(rel)
		}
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
		for _, rel := range changed {
			remove(rel)
			if e := r.ops.WalkFiles(ctx, rel, visit); e != nil && !os.IsNotExist(e) {
				err = e
				break
			}
		}
	}
	if err != nil {
		return z, err
	}
	// Every edge is rebuilt from the symbols on every refresh. Keeping the old
	// edges of unchanged files left a stale target when a changed file added a
	// second definition of a name they reference (design 3.9, fact 1). The
	// symbols go into one canonical order first, the order a full walk extracts
	// them in, because an edge's order and an ambiguous reference's target
	// depend on it; a re-extracted file's symbols are otherwise appended last.
	sort.SliceStable(syms, func(i, j int) bool {
		a, b := syms[i], syms[j]
		if a.File != b.File {
			return walkLess(a.File, b.File)
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.ID < b.ID
	})
	var edges []indexing.EdgeFact
	rev := req.Revision
	if rev == "" {
		rev = gitRevision(r.root)
	}
	defs := map[string][]indexing.SymbolFact{}
	for _, s := range syms {
		if s.Definition {
			defs[s.Name] = append(defs[s.Name], s)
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
		to, origin := snapshotTarget(defs[s.Name], s.File)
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
		e := indexing.EdgeFact{From: from, To: to, Kind: codegraph.KindReferences, Origin: origin, Confidence: codegraph.Confidence(origin)}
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
	// The snapshot now reflects the working tree, so the next no-path update is
	// a full rebuild again. An update of named paths leaves the marker, because
	// it brought only those paths up to date.
	if imported && len(req.Paths) == 0 {
		if e := r.store.ClearImported(); e != nil {
			z.Warnings = append(z.Warnings, "could not remove the import marker: "+e.Error())
		}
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
	mode := normalizeMode(req.Mode)
	if !supportedModes[mode] {
		return out, NewError("unsupported_mode", OpQuery, nil, "query mode %q is not supported", req.Mode)
	}
	if analyzerModes[mode] {
		return r.queryAnalyzer(ctx, mode, req)
	}
	snap, e := r.readSnapshot(ctx)
	if e != nil {
		return out, NewError("unavailable", OpQuery, e, "snapshot unavailable")
	}
	if e = ctx.Err(); e != nil {
		return out, e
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
		path := statepath.Intelligence(r.root, "workspace.json")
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
	if mode == "refactoring" || mode == "refactoring_proposal" || mode == "review" || mode == "generate_refactoring_code" {
		incoming := map[string]int{}
		for _, edge := range snap.Graph {
			incoming[edge.To]++
		}
		// Diffs are built from the working tree here and verified with git
		// only for the returned page (below), so the listing's cost does not
		// grow with one git process per candidate.
		sourceByFile := map[string]*string{}
		parsedByFile := map[string]*codeintel.ParsedFile{}
		for _, symbol := range snap.Symbols {
			if !symbol.Definition || incoming[symbol.ID] != 0 || !contains(symbol.Name+" "+symbol.File) {
				continue
			}
			// Only free functions that are safe to delete are proposed:
			// methods, members, dunders, and decorated or exported
			// definitions have callers the graph cannot see.
			pf, ok := parsedByFile[symbol.File]
			if !ok {
				pf, _ = r.ops.Parse(symbol.File)
				parsedByFile[symbol.File] = pf
			}
			if pf == nil {
				continue
			}
			start, end, why := patchcheck.DeletableIn(pf, symbol.Name, symbol.Line)
			if why != "" {
				continue
			}
			current, ok := sourceByFile[symbol.File]
			if !ok {
				if data, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(symbol.File))); err == nil {
					text := string(data)
					current = &text
				}
				sourceByFile[symbol.File] = current
			}
			if current == nil {
				continue
			}
			summary := ""
			if updated, err := patchcheck.DeleteLines(*current, start, end); err != nil {
				summary = "patch_available: false: " + err.Error()
			} else {
				summary = patchcheck.UnifiedDiff(symbol.File, *current, updated)
			}
			add("proposal:"+symbol.ID, "Remove unreferenced "+symbol.Name, summary, symbol.File, symbol.Name, 1, EvidenceInferred)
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
	// Deletion proposals are verified against the working tree for the
	// returned page only (OKF-GZQ0FA2VP32F REQ-302); nothing is applied.
	for i := range items {
		if strings.HasPrefix(items[i].ID, "proposal:") && strings.HasPrefix(items[i].Summary, "--- a/") {
			if err := patchcheck.Verify(r.root, items[i].Summary); err != nil {
				items[i].Summary = "patch_available: false: " + err.Error()
			}
		}
	}
	out.Items = items
	out.Page = PageInfo{Limit: limit, Returned: len(items), Total: total, HasMore: end < total}
	if out.Page.HasMore {
		out.Page.NextCursor = items[len(items)-1].ID
	}
	out.Provenance = Provenance{Source: snapshotSource(snap), Provider: snap.Provider, Revision: snap.Revision, Authority: AuthorityInferred, Freshness: FreshnessFresh}
	return out, nil
}
func (r *RepositoryBackend) Mutate(ctx context.Context, req MutateRequest) (MutateResult, error) {
	return MutateResult{Operation: OperationMutate, Action: req.Action, Provenance: Provenance{Authority: AuthorityUnverified, Freshness: FreshnessUnavailable}}, NewError("read_only", OpMutate, nil, "repository intelligence is read-only")
}
func (r *RepositoryBackend) Status(ctx context.Context, req StatusRequest) (StatusResult, error) {
	out := StatusResult{Operation: OperationStatus, Freshness: FreshnessUnavailable}
	if req.Detail {
		if langs, err := r.ops.LanguageCoverage(ctx); err == nil {
			out.Languages = langs
		}
	}
	snap, e := r.readSnapshot(ctx)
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
	out.Provenance = Provenance{Source: snapshotSource(snap), Provider: snap.Provider, Revision: snap.Revision, Authority: AuthorityInferred, Freshness: out.Freshness}
	if snap.Legacy {
		out.Warnings = append(out.Warnings, "legacy snapshot: edges predate resolution metadata; run pyra intel refresh")
	}
	return out, nil
}

// SourceLegacySnapshot is the provenance source of results served from a
// snapshot written before edge resolution metadata (OKF-N3GWW3KZRC56 REQ-106).
const SourceLegacySnapshot = "legacy_snapshot"

func snapshotSource(s indexing.Snapshot) string {
	if s.Legacy {
		return SourceLegacySnapshot
	}
	return "snapshot"
}

// readSnapshot reads the published snapshot. A legacy (schema 1) snapshot's
// edges are treated as name_unique references (REQ-106).
func (r *RepositoryBackend) readSnapshot(ctx context.Context) (indexing.Snapshot, error) {
	snap, err := r.store.Read(ctx)
	if err != nil || !snap.Legacy {
		return snap, err
	}
	for i := range snap.Graph {
		e := &snap.Graph[i]
		if e.Kind == "" || e.Kind == "reference" {
			e.Kind = codegraph.KindReferences
		}
		e.Origin, e.Confidence = codegraph.OriginNameUnique, codegraph.ConfidenceNameUnique
	}
	return snap, nil
}

// snapshotTarget picks the target of a snapshot reference edge among the
// definitions named like the reference, and the origin that selected it: the
// only one in the referencing file (same_file), else the only one in its
// directory (same_package), else the only one (name_unique). Otherwise the
// last definition is kept, as before edge resolution, labelled name_ambiguous.
func snapshotTarget(cands []indexing.SymbolFact, file string) (string, string) {
	if len(cands) == 0 {
		return "", ""
	}
	only := func(keep func(indexing.SymbolFact) bool) string {
		id := ""
		for _, c := range cands {
			if keep(c) {
				if id != "" {
					return ""
				}
				id = c.ID
			}
		}
		return id
	}
	if id := only(func(c indexing.SymbolFact) bool { return c.File == file }); id != "" {
		return id, codegraph.OriginSameFile
	}
	dir := filepath.ToSlash(filepath.Dir(file))
	if id := only(func(c indexing.SymbolFact) bool { return filepath.ToSlash(filepath.Dir(c.File)) == dir }); id != "" {
		return id, codegraph.OriginSamePackage
	}
	if len(cands) == 1 {
		return cands[0].ID, codegraph.OriginNameUnique
	}
	return cands[len(cands)-1].ID, codegraph.OriginNameAmbiguous
}
func gitRevision(root string) string {
	git := gitexec.Runner{Dir: root}
	b, e := git.Output("rev-parse", "HEAD")
	if e != nil {
		return "working-tree"
	}
	rev := strings.TrimSpace(string(b))
	// Pyra's own state directory is excluded: publishing a snapshot must not
	// make that snapshot look stale.
	sb, e := git.Output(append([]string{"status", "--porcelain", "--", "."}, statepath.Excludes(root)...)...)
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

// ExportSnapshot writes the verified index snapshot to out (OKF-GRGF6NN9NVWE
// REQ-1001). See indexing.Store.Export for what it refuses.
func (r *RepositoryBackend) ExportSnapshot(ctx context.Context, out string) (indexing.Manifest, error) {
	return r.store.Export(ctx, out)
}

// ImportSnapshot verifies the snapshot in dir and publishes it with this
// repository's ID (OKF-GRGF6NN9NVWE REQ-1002, REQ-1003, design 3.9). It refuses
// a snapshot from another intelligence tool version, and one whose commit is
// missing from this clone or is not an ancestor of HEAD.
func (r *RepositoryBackend) ImportSnapshot(ctx context.Context, dir string) (indexing.Manifest, error) {
	return r.store.Import(ctx, dir, indexing.RepositoryID(r.root), func(m indexing.Manifest) error {
		if m.Tool != intelligenceToolVersion {
			return &indexing.ImportError{Reason: indexing.ImportTool, Err: fmt.Errorf("the snapshot was built by %q, and this Pyra reads %q", m.Tool, intelligenceToolVersion)}
		}
		return checkAncestor(ctx, r.root, m.Revision)
	})
}

// checkAncestor refuses rev unless it names a commit in this clone that is an
// ancestor of HEAD. A shallow clone can lack the commit or the history between
// it and HEAD, so each refusal says when the clone is shallow.
func checkAncestor(ctx context.Context, root, rev string) error {
	if err := gitexec.CheckRevision(rev); err != nil {
		return &indexing.ImportError{Reason: indexing.ImportInvalid, Err: err}
	}
	git := gitexec.Runner{Dir: root}
	shallow := ""
	if out, err := git.OutputContext(ctx, "rev-parse", "--is-shallow-repository"); err == nil && strings.TrimSpace(string(out)) == "true" {
		shallow = "; this clone is shallow, so fetch deeper history and import again"
	}
	if _, err := git.OutputContext(ctx, "cat-file", "-e", rev+"^{commit}"); err != nil {
		return &indexing.ImportError{Reason: indexing.ImportMissingCommit, Err: fmt.Errorf("the snapshot's commit %s is not in this clone%s", rev, shallow)}
	}
	_, err := git.OutputContext(ctx, "merge-base", "--is-ancestor", rev, "HEAD")
	switch {
	case err == nil:
		return nil
	case gitexec.ExitCode(err) == 1:
		return &indexing.ImportError{Reason: indexing.ImportNotAncestor, Err: fmt.Errorf("the snapshot's commit %s is not an ancestor of HEAD%s", rev, shallow)}
	default:
		return &indexing.ImportError{Reason: indexing.ImportAncestry, Err: fmt.Errorf("could not check that %s is an ancestor of HEAD: %w", rev, err)}
	}
}

// changedSince returns the files whose content differs from old: every file
// the ignore-aware walk visits whose digest differs or that old lacks, and
// every file of old that the walk no longer finds, sorted. rebuild is set when
// a .gitignore is among them, because that changes which files the walk
// visits, so only a full rebuild matches a full index (design 3.9).
func (r *RepositoryBackend) changedSince(ctx context.Context, old indexing.Snapshot) (changed []string, rebuild bool, err error) {
	digests := make(map[string]string, len(old.Files))
	for _, f := range old.Files {
		digests[f.Path] = f.Digest
	}
	seen := make(map[string]bool, len(old.Files))
	err = r.ops.WalkFiles(ctx, "", func(p, rel string) error {
		b, e := os.ReadFile(p)
		if e != nil {
			return nil // as in a full refresh, an unreadable file is not indexed
		}
		seen[rel] = true
		d := sha256.Sum256(b)
		if digests[rel] != hex.EncodeToString(d[:]) {
			changed = append(changed, rel)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	for p := range digests {
		if !seen[p] {
			changed = append(changed, p)
		}
	}
	for _, c := range changed {
		if path.Base(c) == ".gitignore" {
			return nil, true, nil
		}
	}
	sort.Strings(changed)
	return changed, false, nil
}

// walkLess orders slash paths as filepath.WalkDir visits them: one component
// at a time, each in byte order. Plain string order differs, because it puts
// "a-b/x" before "a/x" and WalkDir visits a/ first.
func walkLess(a, b string) bool {
	for {
		ah, at, aMore := strings.Cut(a, "/")
		bh, bt, bMore := strings.Cut(b, "/")
		if ah != bh {
			return ah < bh
		}
		if !aMore || !bMore {
			return !aMore && bMore
		}
		a, b = at, bt
	}
}
