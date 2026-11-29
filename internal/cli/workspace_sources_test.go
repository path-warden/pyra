package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/workspace"
)

// TestWorkspaceContextManifest (OKF-GRGF6NN9NVWE REQ-1101, design 3.10 as
// amended): a repo=all result names each source's member. A federated search
// reports each member's index, and a cross-repository blast radius each
// member's working tree. A repo=<member> result names no member.
func TestWorkspaceContextManifest(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	for _, r := range loadManifest(t, root).Repositories {
		repo, err := newIntelRepository(r.Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(r string) (intelligence.Repository, error) { return newIntelRepository(r) }
	opts := intelligence.CallOptions{Sources: true}
	call := func(tool string, args map[string]any) []intelligence.SourceRef {
		t.Helper()
		spec, _ := intelligence.ToolSpecByName(tool)
		env, handled, err := workspace.CallToolWith(context.Background(), root, spec, args, open, opts)
		if err != nil || !handled {
			t.Fatalf("%s %v: handled=%v err=%v", tool, args, handled, err)
		}
		return env.Meta.Sources
	}
	check := func(src intelligence.SourceRef) {
		t.Helper()
		member := filepath.Join(root, src.Repository)
		b, err := os.ReadFile(filepath.Join(member, filepath.FromSlash(src.Path)))
		if err != nil {
			t.Fatalf("source %+v: %v", src, err)
		}
		sum := sha256.Sum256(b)
		if src.Kind != intelligence.SourceFile || src.SHA256 != hex.EncodeToString(sum[:]) || src.Revision != intelligence.WorkingRevision(member) {
			t.Errorf("source %+v, want the member file's SHA-256 at revision %s", src, intelligence.WorkingRevision(member))
		}
	}
	ordered := func(src []intelligence.SourceRef) bool {
		return sort.SliceIsSorted(src, func(i, j int) bool {
			if src[i].Repository != src[j].Repository {
				return src[i].Repository < src[j].Repository
			}
			return src[i].Path < src[j].Path
		})
	}

	search := call("search_codebase", map[string]any{"repo": "all", "query": "e", "limit": float64(100)})
	members := map[string]bool{}
	for _, src := range search {
		members[src.Repository] = true
		check(src)
	}
	if len(members) < 2 || members[""] {
		t.Errorf("federated search sources name members %v, want at least two and no empty name", members)
	}
	if !ordered(search) {
		t.Errorf("sources out of order: %+v", search)
	}

	blast := call("get_blast_radius", map[string]any{"repo": "all", "target": "api:main.go"})
	found := map[string]bool{}
	for _, src := range blast {
		found[src.Repository+":"+src.Path] = true
		check(src)
	}
	for _, want := range []string{"api:main.go", "web:src/client.ts"} {
		if !found[want] {
			t.Errorf("blast radius sources %+v lack %s", blast, want)
		}
	}

	member := call("search_codebase", map[string]any{"repo": "api", "query": "main"})
	if len(member) == 0 {
		t.Fatal("repo=api search lists no sources")
	}
	for _, src := range member {
		if src.Repository != "" {
			t.Errorf("repo=api source names a member: %+v", src)
		}
	}

	// After a member file changes, the federated search still reports what the
	// member's index holds, and the blast radius the file as it is now.
	find := func(src []intelligence.SourceRef, repo, path string) intelligence.SourceRef {
		t.Helper()
		for _, s := range src {
			if s.Repository == repo && s.Path == path {
				return s
			}
		}
		t.Fatalf("no source %s:%s in %+v", repo, path, src)
		return intelligence.SourceRef{}
	}
	indexed := find(search, "api", "main.go")
	f, err := os.OpenFile(filepath.Join(root, "api", "main.go"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n// edited after indexing\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := find(call("search_codebase", map[string]any{"repo": "all", "query": "e", "limit": float64(100)}), "api", "main.go"); got != indexed {
		t.Errorf("search source after the edit %+v, want the indexed %+v", got, indexed)
	}
	live := find(call("get_blast_radius", map[string]any{"repo": "all", "target": "api:main.go"}), "api", "main.go")
	check(live)
	if live.SHA256 == indexed.SHA256 || live.Revision == indexed.Revision {
		t.Errorf("blast radius source %+v still matches the index %+v", live, indexed)
	}
}
