package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/refactor"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// indexedServer indexes root and serves it, as `pyra serve` does, with
// --context-manifest when manifest is set.
func indexedServer(t *testing.T, root string, manifest bool) *Server {
	t.Helper()
	repo, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repo.WithAnalyzer(intelengine.New(root))
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: repo, MaxResultChars: 1 << 20, ToolProfile: "all", ContextManifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func fileSHA(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func sourcePaths(src []intelligence.SourceRef) []string {
	var out []string
	for _, s := range src {
		out = append(out, s.Path)
	}
	return out
}

func findSource(t *testing.T, src []intelligence.SourceRef, path string) intelligence.SourceRef {
	t.Helper()
	for _, s := range src {
		if s.Path == path {
			return s
		}
	}
	t.Fatalf("no source %s in %+v", path, src)
	return intelligence.SourceRef{}
}

// TestContextManifestListsEachCitedFile (OKF-GRGF6NN9NVWE REQ-1101): each
// intelligence tool lists, in path order, the files its result cites by path,
// evidence, symbol ID, or edge, each with its revision and SHA-256. A
// directory target is not a file and is not listed.
func TestContextManifestListsEachCitedFile(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, true)
	live := intelligence.WorkingRevision(root)
	for _, c := range []struct {
		tool string
		args map[string]any
		live bool
		want []string
	}{
		{"get_blast_radius", map[string]any{"target": "Put"}, true, []string{"app/app.go", "store/store_test.go"}},
		{"get_dependency_path", map[string]any{"from": "Run", "to": "Put"}, true, []string{"app/app.go", "store/store.go"}},
		{"get_change_risk", map[string]any{"mode": "staged"}, true, []string{"store/store.go"}},
		{"get_risk", map[string]any{"targets": []any{"store/store.go", "store"}}, true, []string{"store/store.go"}},
		{"search_codebase", map[string]any{"query": "Put"}, false, []string{"app/app.go", "store/store.go", "store/store_test.go"}},
		{"get_why", map[string]any{"query": "store/store.go"}, false, []string{"app/app.go", "store/store.go", "store/store_test.go"}},
		{"get_answer", map[string]any{"query": "store"}, false, nil},
	} {
		t.Run(c.tool, func(t *testing.T) {
			env := callEnvelope(t, s, c.tool, c.args)
			if len(env.Meta.Sources) == 0 {
				t.Fatalf("no sources: %+v", env.Result.Items)
			}
			if got := sourcePaths(env.Meta.Sources); c.want != nil && !reflect.DeepEqual(got, c.want) {
				t.Errorf("sources %v, want %v", got, c.want)
			}
			rev := env.Meta.IndexedRevision
			if c.live {
				rev = live
			}
			for _, src := range env.Meta.Sources {
				if src.Kind != intelligence.SourceFile || src.Repository != "" || src.Revision != rev || src.SHA256 != fileSHA(t, root, src.Path) {
					t.Errorf("source %+v, want a file at revision %s with its SHA-256", src, rev)
				}
			}
		})
	}
}

// TestContextManifestLiveToolsReadTheWorkingTree (design 3.10, as amended):
// after a file changes, a tool that analyzes the working tree reports the
// tree's revision and the file's new SHA-256, while a tool that answers from
// the index reports the index's revision and the content it indexed.
func TestContextManifestLiveToolsReadTheWorkingTree(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, true)
	indexed := fileSHA(t, root, "app/app.go")
	f, err := os.OpenFile(filepath.Join(root, "app", "app.go"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n// edited after indexing\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	blast := callEnvelope(t, s, "get_blast_radius", map[string]any{"target": "Put"})
	src := findSource(t, blast.Meta.Sources, "app/app.go")
	if src.SHA256 != fileSHA(t, root, "app/app.go") || src.SHA256 == indexed {
		t.Errorf("live source SHA-256 %s, want the edited file's", src.SHA256)
	}
	if src.Revision != intelligence.WorkingRevision(root) || src.Revision == blast.Meta.IndexedRevision {
		t.Errorf("live source revision %s, want the working tree's, not the index's %s", src.Revision, blast.Meta.IndexedRevision)
	}

	search := callEnvelope(t, s, "search_codebase", map[string]any{"query": "Run"})
	src = findSource(t, search.Meta.Sources, "app/app.go")
	if src.SHA256 != indexed || src.Revision != search.Meta.IndexedRevision {
		t.Errorf("index source %+v, want the indexed digest %s at %s", src, indexed, search.Meta.IndexedRevision)
	}
}

// TestContextManifestOnIndexBackedLegacyTools: get_context, get_health, and
// get_dead_code return a result without _meta, so their sources are a
// top-level list.
func TestContextManifestOnIndexBackedLegacyTools(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, true)
	rev := intelligence.WorkingRevision(root)
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"get_context", map[string]any{"query": "store"}},
		{"get_health", map[string]any{}},
		{"get_dead_code", map[string]any{}},
	} {
		t.Run(c.tool, func(t *testing.T) {
			var got struct {
				Items   []intelligence.QueryItem `json:"items"`
				Sources []intelligence.SourceRef `json:"sources"`
			}
			if err := json.Unmarshal([]byte(callCompatTool(t, s, c.tool, c.args)), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Items) == 0 || len(got.Sources) == 0 {
				t.Fatalf("items %d, sources %d", len(got.Items), len(got.Sources))
			}
			for _, it := range got.Items {
				if it.Path != "" {
					findSource(t, got.Sources, it.Path)
				}
			}
			for _, src := range got.Sources {
				if src.Revision != rev || src.SHA256 != fileSHA(t, root, src.Path) {
					t.Errorf("source %+v, want revision %s and the file's SHA-256", src, rev)
				}
			}
		})
	}
}

// TestContextManifestOnTheCanonPack: a Canon artifact is a `canon` source with
// its artifact ID, a Reference document a `reference` source, each with the
// SHA-256 of the bytes the server loaded and the revision of the tree it
// loaded them from.
func TestContextManifestOnTheCanonPack(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	testkit.WriteTree(t, root, map[string]string{"notes/store-notes.md": "---\ntitle: Store notes\n---\nThe store keeps every value.\n"})
	s, err := NewServer(ServerOptions{BundleDir: root, MaxResultChars: 1 << 20, ContextManifest: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	rev := intelligence.WorkingRevision(root)
	var got struct {
		Sources []intelligence.SourceRef `json:"sources"`
	}
	if err := json.Unmarshal([]byte(callCompatTool(t, s, "get_context", map[string]any{"query": "store", "token_budget": float64(2000)})), &got); err != nil {
		t.Fatal(err)
	}
	want := []intelligence.SourceRef{
		{Kind: intelligence.SourceCanon, Path: "canon/store.md", ArtifactID: "OKF-0000000C0G01", Revision: rev, SHA256: fileSHA(t, root, "canon/store.md")},
		{Kind: intelligence.SourceReference, Path: "notes/store-notes.md", Revision: rev, SHA256: fileSHA(t, root, "notes/store-notes.md")},
	}
	if !reflect.DeepEqual(got.Sources, want) {
		t.Errorf("pack sources %+v\nwant %+v", got.Sources, want)
	}
}

// TestContextManifestOffByDefault (REQ-1104): without the flag no result has
// sources. The compatibility goldens pin five of these results byte for byte.
func TestContextManifestOffByDefault(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, false)
	canon, err := NewServer(ServerOptions{BundleDir: root, MaxResultChars: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = canon.Close() })
	for _, c := range []struct {
		server *Server
		tool   string
		args   map[string]any
	}{
		{s, "get_blast_radius", map[string]any{"target": "Put"}},
		{s, "search_codebase", map[string]any{"query": "Put"}},
		{s, "get_why", map[string]any{"query": "store/store.go"}},
		{s, "generate_refactoring_code", map[string]any{"plan_id": "proposal:go:store/store.go#Delete@11"}},
		{s, "get_context", map[string]any{"query": "store"}},
		{s, "get_health", map[string]any{}},
		{s, "get_dead_code", map[string]any{}},
		{canon, "get_context", map[string]any{"query": "store"}},
	} {
		if text := callCompatTool(t, c.server, c.tool, c.args); strings.Contains(text, `"sources":`) {
			t.Errorf("%s %v has sources without --context-manifest", c.tool, c.args)
		}
	}
}

// TestContextManifestOnARefactoringPatch: a patch is computed from the
// working tree, so its sources carry the tree's revision.
func TestContextManifestOnARefactoringPatch(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, true)
	env := callEnvelope(t, s, "generate_refactoring_code", map[string]any{"plan_id": "proposal:go:store/store.go#Delete@11"})
	want := []intelligence.SourceRef{{Kind: intelligence.SourceFile, Path: "store/store.go", Revision: intelligence.WorkingRevision(root), SHA256: fileSHA(t, root, "store/store.go")}}
	if !reflect.DeepEqual(env.Meta.Sources, want) {
		t.Errorf("patch sources %+v\nwant %+v", env.Meta.Sources, want)
	}
}

// TestPatchSources: a plan cites its file, its spans' files, and the files of
// its target and symbols.
func TestPatchSources(t *testing.T) {
	testkit.HermeticGit(t)
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n", "d.go": "package d\n", "e.go": "package e\n", "f.go": "package f\n"})
	s := &Server{bundleDir: root}
	plan := &refactor.Plan{File: "a.go", Steps: []refactor.Step{
		{Target: "go:b.go#F@1", Symbols: []string{"go:c.go#G@1"}, Spans: []refactor.Span{{File: "d.go"}}},
		{Target: "e.go"},
	}}
	got, err := s.patchSources("proposal:go:f.go#H@1", plan)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"}; !reflect.DeepEqual(sourcePaths(got), want) {
		t.Errorf("patch sources %v, want %v", sourcePaths(got), want)
	}
}
