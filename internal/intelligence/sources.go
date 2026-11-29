package intelligence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/indexing"
)

// Source kinds reported in SourceRef.Kind.
const (
	SourceFile      = "file"      // a repository file
	SourceCanon     = "canon"     // a Canon artifact
	SourceReference = "reference" // a Reference-tier document
)

// SourceRef identifies one source a result drew from (OKF-GRGF6NN9NVWE
// REQ-1101, design 3.10). `pyra serve --context-manifest` fills them.
type SourceRef struct {
	Kind string `json:"kind"`
	// Repository names the workspace member of a repo=all source.
	Repository string `json:"repository,omitempty"`
	Path       string `json:"path,omitempty"`
	ArtifactID string `json:"artifact_id,omitempty"`
	Revision   string `json:"revision"`
	SHA256     string `json:"sha256"`
}

// CallOptions are the server's settings for a tool call.
type CallOptions struct {
	// Sources fills ToolMeta.Sources (`pyra serve --context-manifest`).
	Sources bool
	// MaxIndexAge, when positive, refuses the call with an
	// *IndexTooOldError unless the index is current and at most this many
	// seconds old (`pyra serve --max-index-age`, REQ-1102).
	MaxIndexAge int64
}

// SourcedResult is a query result that has no _meta envelope, followed by its
// sources: get_context, get_health, and get_dead_code under
// `--context-manifest` (design 3.10).
type SourcedResult struct {
	QueryResult
	Sources []SourceRef `json:"sources,omitempty"`
}

const sourceLiveAnalysis = "live_analysis"

// ResultSources lists the files res cites in the repository at root, in path
// order. A result the analysis engines computed from the working tree gets
// that tree's revision and file digests; any other result came from the index
// and gets the index's revision and digests (design 3.10).
func ResultSources(ctx context.Context, root string, res QueryResult) ([]SourceRef, error) {
	paths := CitedPaths(res)
	if res.Provenance.Source == sourceLiveAnalysis {
		return WorkingTreeSources(root, res.Provenance.Revision, paths)
	}
	return IndexedSources(ctx, root, paths)
}

// CitedPaths returns, sorted and without duplicates, the paths res cites: each
// item's path and symbol ID, and each evidence entry's path and symbol ID,
// those of the provenance included. An edge's symbol, `<from> -> <to>`, cites
// the files of both ends. A symbol name that is not an ID cites no file.
func CitedPaths(res QueryResult) []string {
	seen := map[string]bool{}
	add := func(path, symbol string) {
		if path != "" {
			seen[path] = true
		}
		for _, id := range strings.Split(symbol, " -> ") {
			if p, _, _, ok := codeintel.ParseID(strings.TrimSpace(id)); ok {
				seen[p] = true
			}
		}
	}
	for _, ev := range res.Provenance.Evidence {
		add(ev.Path, ev.Symbol)
	}
	for _, it := range res.Items {
		add(it.Path, it.Symbol)
		for _, ev := range it.Evidence {
			add(ev.Path, ev.Symbol)
		}
	}
	return sortedKeys(seen)
}

// IndexedSources looks paths up in the index of the repository at root. A
// path the index holds no file for, such as a directory, is left out.
func IndexedSources(ctx context.Context, root string, paths []string) ([]SourceRef, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	store, err := indexing.NewStore(root)
	if err != nil {
		return nil, err
	}
	snap, err := store.Read(ctx)
	if err != nil {
		return nil, NewError("unavailable", OpQuery, err, "context manifest: read the index: %v", err)
	}
	digests := make(map[string]string, len(snap.Files))
	for _, f := range snap.Files {
		digests[f.Path] = f.Digest
	}
	var out []SourceRef
	for _, p := range paths {
		if d, ok := digests[p]; ok {
			out = append(out, SourceRef{Kind: SourceFile, Path: p, Revision: snap.Revision, SHA256: d})
		}
	}
	return sortSources(out), nil
}

// WorkingTreeSources hashes each of paths in the working tree at root. An
// empty revision is computed as the index computes its own. A path that is not
// a readable regular file inside root is left out, as the index leaves it out;
// a symbolic link counts when its target lies inside root, as in the index
// walk.
func WorkingTreeSources(root, revision string, paths []string) ([]SourceRef, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if revision == "" {
		revision = gitRevision(root)
	}
	var out []SourceRef
	for _, p := range paths {
		if d, ok := fileDigest(realRoot, p); ok {
			out = append(out, SourceRef{Kind: SourceFile, Path: p, Revision: revision, SHA256: d})
		}
	}
	return sortSources(out), nil
}

// WorkingRevision is the revision of the working tree at root: HEAD, with
// `-dirty-<digest>` when the tree has changes, or `working-tree` without git.
// The index records the same value for the tree it was built from.
func WorkingRevision(root string) string { return gitRevision(root) }

// fileDigest returns the SHA-256 of the slash path rel under realRoot.
func fileDigest(realRoot, rel string) (string, bool) {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) {
		return "", false
	}
	real, err := filepath.EvalSymlinks(filepath.Join(realRoot, local))
	if err != nil {
		return "", false
	}
	if r, err := filepath.Rel(realRoot, real); err != nil || !filepath.IsLocal(r) {
		return "", false
	}
	f, err := os.Open(real)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// SortSources orders sources by repository, path, and artifact ID.
func SortSources(s []SourceRef) []SourceRef { return sortSources(s) }

func sortSources(s []SourceRef) []SourceRef {
	sort.Slice(s, func(i, j int) bool {
		a, b := s[i], s[j]
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.ArtifactID < b.ArtifactID
	})
	return s
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if strings.TrimSpace(k) != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
