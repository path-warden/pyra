package intelligence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// TestCitedPaths (OKF-GRGF6NN9NVWE REQ-1101): paths and symbol IDs of items,
// evidence, and provenance, both ends of an edge, and no plain names or
// external packages.
func TestCitedPaths(t *testing.T) {
	res := QueryResult{
		Items: []QueryItem{
			{Path: "b/b.go", Symbol: "Name", Evidence: []Evidence{{Path: "c/c.go"}, {Symbol: "go:d/d.go#F@3"}}},
			{Symbol: "go:a/a.go#G@1"},
			{Symbol: "go:f/f.go#From@1 -> go:g/g.go#To@2"},
			{Path: "b/b.go"},
			{Symbol: "external:go:github.com/x/y"},
		},
		Provenance: Provenance{Evidence: []Evidence{{Path: "e/e.go"}}},
	}
	want := []string{"a/a.go", "b/b.go", "c/c.go", "d/d.go", "e/e.go", "f/f.go", "g/g.go"}
	if got := CitedPaths(res); !reflect.DeepEqual(got, want) {
		t.Errorf("CitedPaths = %v, want %v", got, want)
	}
}

// TestWorkingTreeSources hashes the files as they are now, and leaves out a
// directory, a missing file, a path outside the root, and a link whose target
// lies outside it. A link inside the root counts, as in the index walk.
func TestWorkingTreeSources(t *testing.T) {
	testkit.HermeticGit(t)
	root, outside := t.TempDir(), t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n", "dir/x.go": "package dir\n"})
	writeTree(t, outside, map[string]string{"secret.go": "package secret\n"})
	if err := os.Symlink(filepath.Join(root, "a.go"), filepath.Join(root, "in.go")); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "out.go")); err != nil {
		t.Fatal(err)
	}
	paths := []string{"a.go", "dir", "missing.go", "../" + filepath.Base(outside) + "/secret.go", filepath.ToSlash(filepath.Join(outside, "secret.go")), "in.go", "out.go"}
	got, err := WorkingTreeSources(root, "rev-1", paths)
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceRef{
		{Kind: SourceFile, Path: "a.go", Revision: "rev-1", SHA256: sha("package a\n")},
		{Kind: SourceFile, Path: "in.go", Revision: "rev-1", SHA256: sha("package a\n")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WorkingTreeSources = %+v\nwant %+v", got, want)
	}
	// Without a revision, the tree's own is used: here, no git repository.
	got, err = WorkingTreeSources(root, "", []string{"a.go"})
	if err != nil || len(got) != 1 || got[0].Revision != "working-tree" {
		t.Errorf("WorkingTreeSources without a revision = %+v, %v", got, err)
	}
}

// TestResultSourcesFollowWhatTheResultRead (design 3.10, as amended): a result
// from the index reports the index's revision and the digest of the content
// it indexed; a result the analysis engines computed from the working tree
// reports that tree's revision and the file as it is now.
func TestResultSourcesFollowWhatTheResultRead(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	root := t.TempDir()
	indexed, edited := "package a\n\nfunc Alpha() {}\n", "package a\n\nfunc Alpha() {}\n\nfunc Beta() {}\n"
	writeTree(t, root, map[string]string{"a/a.go": indexed, "b/b.go": "package b\n"})
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, r, RefreshRequest{Full: true, Revision: "indexed-rev"})
	writeTree(t, root, map[string]string{"a/a.go": edited})
	ctx := context.Background()

	cites := []QueryItem{{Path: "a/a.go"}, {Path: "a"}, {Path: "gone.go"}}
	fromIndex, err := ResultSources(ctx, root, QueryResult{Items: cites, Provenance: Provenance{Source: "snapshot"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []SourceRef{{Kind: SourceFile, Path: "a/a.go", Revision: "indexed-rev", SHA256: sha(indexed)}}; !reflect.DeepEqual(fromIndex, want) {
		t.Errorf("index-backed sources = %+v\nwant %+v", fromIndex, want)
	}
	live, err := ResultSources(ctx, root, QueryResult{Items: cites, Provenance: Provenance{Source: sourceLiveAnalysis, Revision: "live-rev"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []SourceRef{{Kind: SourceFile, Path: "a/a.go", Revision: "live-rev", SHA256: sha(edited)}}; !reflect.DeepEqual(live, want) {
		t.Errorf("live sources = %+v\nwant %+v", live, want)
	}
}

// TestCallToolWithSources: the option fills _meta.sources, and CallTool
// leaves it nil, so the envelope is unchanged without it (REQ-1104).
func TestCallToolWithSources(t *testing.T) {
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a/a.go": "package a\n\nfunc Alpha() {}\n"})
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, r, RefreshRequest{Full: true, Revision: "rev"})
	spec, _ := ToolSpecByName("search_codebase")
	args := map[string]any{"query": "Alpha"}
	off, err := CallTool(context.Background(), r, root, spec, args)
	if err != nil {
		t.Fatal(err)
	}
	if off.Meta.Sources != nil {
		t.Errorf("CallTool filled sources: %+v", off.Meta.Sources)
	}
	on, err := CallToolWith(context.Background(), r, root, spec, args, CallOptions{Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceRef{{Kind: SourceFile, Path: "a/a.go", Revision: "rev", SHA256: sha("package a\n\nfunc Alpha() {}\n")}}
	if !reflect.DeepEqual(on.Meta.Sources, want) {
		t.Errorf("sources = %+v\nwant %+v", on.Meta.Sources, want)
	}
}
