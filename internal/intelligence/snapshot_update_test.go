package intelligence

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/chasedputnam/pyra/internal/indexing"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// countExtractions records the files Refresh extracts until the test ends.
func countExtractions(t *testing.T) *[]string {
	t.Helper()
	var got []string
	extractHook = func(rel string) { got = append(got, rel) }
	t.Cleanup(func() { extractHook = nil })
	return &got
}

func refresh(t *testing.T, r *RepositoryBackend, req RefreshRequest) {
	t.Helper()
	if _, err := r.Refresh(context.Background(), req); err != nil {
		t.Fatal(err)
	}
}

// segmentBytes returns the bytes of the segment that the published manifest
// names, after Store.Read has verified them.
func segmentBytes(t *testing.T, r *RepositoryBackend) []byte {
	t.Helper()
	if _, err := r.store.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := statepath.Intelligence(r.root)
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m indexing.Manifest
	if err := json.Unmarshal(b, &m); err != nil || len(m.Segments) != 1 {
		t.Fatalf("manifest %s: %v", b, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, m.Segments[0].Name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The fixture names directories so that walk order and string order differ
// ("a-b/" sorts before "a/" as a string), gives one file two definitions of
// one name on separate lines, and references two names on one line.
var snapshotFixture = map[string]string{
	"a/a.go":   "package a\n\nfunc Alpha() { Beta(); Dup() }\n\nfunc Beta() {}\n",
	"a-b/b.go": "package b\n\nfunc Dup() {}\n\ntype X struct{}\n\nfunc (X) String() string { return \"\" }\n",
	"c/c.go":   "package c\n\ntype Y struct{}\n\nfunc (Y) String() string { return \"\" }\n\nfunc Keep() { String(); Dup() }\n",
	"d/d.py":   "def helper():\n    return 1\n",
}

// importedClone builds a repository from snapshotFixture, indexes and exports
// it, and imports the snapshot into a fresh clone.
func importedClone(t *testing.T) *RepositoryBackend {
	t.Helper()
	testkit.HermeticGit(t)
	t.Setenv(statepath.StateDirEnv, t.TempDir())
	src := testkit.NewGitRepo(t)
	src.Commit("seed", snapshotFixture)
	a, err := NewRepository(src.Root)
	if err != nil {
		t.Fatal(err)
	}
	refresh(t, a, RefreshRequest{Full: true})
	out := filepath.Join(t.TempDir(), "snap")
	if _, err := a.ExportSnapshot(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	clone := src.Clone(t)
	b, err := NewRepository(clone.Root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ImportSnapshot(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	return b
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if content == "" {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestUpdateAfterImportMatchesAFullIndex (OKF-GRGF6NN9NVWE REQ-1004): after an
// import, `intel update` re-extracts only the files whose content changed, and
// the snapshot it publishes is byte for byte the one a full rebuild publishes.
func TestUpdateAfterImportMatchesAFullIndex(t *testing.T) {
	b := importedClone(t)
	writeTree(t, b.root, map[string]string{
		"c/c.go":       snapshotFixture["c/c.go"] + "\nfunc Beta() {}\n", // a second Beta: Alpha's reference becomes ambiguous
		"d/d.py":       "",                                               // deleted
		"a-b/new.go":   "package b\n\nfunc Fresh() { Keep() }\n",         // added
		"e/untouch.go": "package e\n",                                    // added, untracked
	})
	got := countExtractions(t)
	refresh(t, b, RefreshRequest{})
	sort.Strings(*got)
	if want := []string{"a-b/new.go", "c/c.go", "e/untouch.go"}; !reflect.DeepEqual(*got, want) {
		t.Errorf("re-extracted %v, want only the changed files %v", *got, want)
	}
	if _, ok := b.store.ImportedRevision(); ok {
		t.Error("the update left the import marker")
	}
	incremental := segmentBytes(t, b)

	// The tree now holds 5 files: the 4 seeded, less d/d.py, plus 2 added.
	*got = nil
	refresh(t, b, RefreshRequest{Full: true})
	if len(*got) != 5 {
		t.Fatalf("a full rebuild extracted %v, want all 5 files", *got)
	}
	if full := segmentBytes(t, b); string(incremental) != string(full) {
		t.Errorf("the updated snapshot differs from a full rebuild:\n%s\n---\n%s", incremental, full)
	}

	// The next no-path update, with no marker, is a full rebuild again.
	*got = nil
	refresh(t, b, RefreshRequest{})
	if len(*got) != 5 {
		t.Errorf("update without the marker extracted %v, want all 5 files", *got)
	}
}

// TestUpdateAfterImportWithNoChanges re-extracts nothing.
func TestUpdateAfterImportWithNoChanges(t *testing.T) {
	b := importedClone(t)
	imported := segmentBytes(t, b)
	got := countExtractions(t)
	refresh(t, b, RefreshRequest{})
	if len(*got) != 0 {
		t.Errorf("re-extracted %v with no changes", *got)
	}
	if string(segmentBytes(t, b)) != string(imported) {
		t.Error("an update with no changes changed the snapshot")
	}
}

// TestUpdateAfterImportRebuildsWhenAGitignoreChanges: a changed .gitignore
// changes which files a full index visits.
func TestUpdateAfterImportRebuildsWhenAGitignoreChanges(t *testing.T) {
	b := importedClone(t)
	writeTree(t, b.root, map[string]string{".gitignore": "c/\n"})
	got := countExtractions(t)
	refresh(t, b, RefreshRequest{})
	updated := segmentBytes(t, b)
	refresh(t, b, RefreshRequest{Full: true})
	if string(updated) != string(segmentBytes(t, b)) {
		t.Error("the update after a .gitignore change differs from a full rebuild")
	}
	for _, f := range *got {
		if f == "c/c.go" {
			t.Fatal("an ignored file was indexed")
		}
	}
	if len(*got) < 4 {
		t.Errorf("a .gitignore change should rebuild in full, extracted %v", *got)
	}
}

// TestUpdateAfterImportWithAnUnusableSnapshot (design 3.9): with the marker
// present and the snapshot missing or from another tool, the update runs in
// full and removes the marker.
func TestUpdateAfterImportWithAnUnusableSnapshot(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, r *RepositoryBackend){
		"missing": func(t *testing.T, r *RepositoryBackend) {
			if err := os.Remove(filepath.Join(statepath.Intelligence(r.root), "manifest.json")); err != nil {
				t.Fatal(err)
			}
		},
		"another tool": func(t *testing.T, r *RepositoryBackend) {
			snap, err := r.store.Read(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			snap.Tool = "pyra-intelligence/0"
			if err := r.store.Publish(context.Background(), snap); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := importedClone(t)
			spoil(t, b)
			if _, ok := b.store.ImportedRevision(); !ok {
				t.Fatal("the setup removed the import marker")
			}
			got := countExtractions(t)
			refresh(t, b, RefreshRequest{})
			if len(*got) != len(snapshotFixture) {
				t.Errorf("extracted %v, want a full rebuild of %d files", *got, len(snapshotFixture))
			}
			if _, ok := b.store.ImportedRevision(); ok {
				t.Error("the update left the import marker")
			}
			snap, err := b.store.Read(context.Background())
			if err != nil || snap.Tool != intelligenceToolVersion {
				t.Errorf("published tool %q, err %v", snap.Tool, err)
			}
		})
	}
}

// TestUpdateOfPathsKeepsTheImportMarker: an update of named paths brings only
// those paths up to date, so the next no-path update still runs from the
// snapshot.
func TestUpdateOfPathsKeepsTheImportMarker(t *testing.T) {
	b := importedClone(t)
	writeTree(t, b.root, map[string]string{"a/a.go": snapshotFixture["a/a.go"] + "\nfunc More() {}\n"})
	refresh(t, b, RefreshRequest{Paths: []string{"a/a.go"}})
	if _, ok := b.store.ImportedRevision(); !ok {
		t.Error("an update of named paths removed the import marker")
	}
}

// TestIncrementalRefreshRebuildsStaleEdges (design 3.9, fact 1): a changed
// file that adds a second definition of a name an unchanged file references
// makes the reference ambiguous, as a full index does.
func TestIncrementalRefreshRebuildsStaleEdges(t *testing.T) {
	inc, full := t.TempDir(), t.TempDir()
	base := map[string]string{
		"a/a.go": "package a\n\nfunc A() { Dup() }\n",
		"b/b.go": "package b\n\nfunc Dup() {}\n",
		"c/c.go": "package c\n\nfunc Keep() {}\n",
	}
	change := map[string]string{"c/c.go": "package c\n\nfunc Keep() {}\n\nfunc Dup() {}\n"}
	writeTree(t, inc, base)
	writeTree(t, full, base)
	ri, _ := NewRepository(inc)
	rf, _ := NewRepository(full)
	refresh(t, ri, RefreshRequest{Full: true, Revision: "r1"})
	writeTree(t, inc, change)
	writeTree(t, full, change)
	refresh(t, ri, RefreshRequest{Paths: []string{"c/c.go"}, Revision: "r2"})
	refresh(t, rf, RefreshRequest{Full: true, Revision: "r2"})
	si, _ := ri.store.Read(context.Background())
	sf, _ := rf.store.Read(context.Background())
	if !reflect.DeepEqual(si.Graph, sf.Graph) {
		t.Errorf("incremental graph %+v\nfull graph %+v", si.Graph, sf.Graph)
	}
}

// TestWalkLess: walkLess orders paths as the indexing walk visits them.
// filepath.WalkDir reads each directory in name order and enters a
// subdirectory where its name falls, so a/ comes before a-b/ and a.go, because
// "a" sorts before every longer name that begins with it.
func TestWalkLess(t *testing.T) {
	ordered := []string{"a/x.go", "a/y/z.go", "a-b/x.go", "a.go", "b.go"}
	for i := range ordered {
		for j := range ordered {
			if got, want := walkLess(ordered[i], ordered[j]), i < j; got != want {
				t.Errorf("walkLess(%q, %q) = %v, want %v", ordered[i], ordered[j], got, want)
			}
		}
	}
	root := t.TempDir()
	tree := map[string]string{}
	for _, p := range ordered {
		tree[p] = "package p\n"
	}
	writeTree(t, root, tree)
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	var walked []string
	if err := r.ops.WalkFiles(context.Background(), "", func(_, rel string) error {
		walked = append(walked, rel)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(walked, ordered) {
		t.Errorf("the walk visited %v, want %v", walked, ordered)
	}
}
