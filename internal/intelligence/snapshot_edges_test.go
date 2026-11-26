package intelligence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/indexing"
)

// OKF-N3GWW3KZRC56 REQ-105: persisted snapshot edges carry kind, origin, and
// confidence from the code graph's origin table.
func TestSnapshotEdgesCarryResolutionMetadata(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("a/a.go", "package a\n\nfunc A() { B(); Dup() }\n\nfunc B() {}\n")
	writeFile("b/b.go", "package b\n\nfunc Dup() {}\n")
	writeFile("c/c.go", "package c\n\nfunc Dup() {}\n")
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Refresh(context.Background(), RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	snap, err := r.store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Schema != indexing.SchemaVersion || snap.Legacy {
		t.Fatalf("schema = %d legacy = %v", snap.Schema, snap.Legacy)
	}
	origins := map[string]string{}
	for _, e := range snap.Graph {
		if e.Kind != codegraph.KindReferences || e.Confidence != codegraph.Confidence(e.Origin) || e.Origin == "" {
			t.Fatalf("edge %+v lacks consistent metadata", e)
		}
		origins[e.To] = e.Origin
	}
	if origins["go:a/a.go#B@5"] != codegraph.OriginSameFile {
		t.Errorf("A → B origin = %q, want same_file (%v)", origins["go:a/a.go#B@5"], origins)
	}
	ambiguous := false
	for to, o := range origins {
		if o == codegraph.OriginNameAmbiguous && (to == "go:b/b.go#Dup@3" || to == "go:c/c.go#Dup@3") {
			ambiguous = true
		}
	}
	if !ambiguous {
		t.Errorf("A → Dup must be name_ambiguous: %v", origins)
	}
}

// OKF-N3GWW3KZRC56 REQ-106: a schema-1 snapshot is still served; its edges
// read as name_unique and tool results report evidence basis legacy_snapshot.
func TestLegacySnapshotIsLabelled(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".pyra", "intelligence")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"schema": 1, "revision": "r1", "repository": "x", "tool": "pyra-intelligence/1", "provider": "builtin",
		"files":   []any{map[string]any{"path": "a.go", "digest": "d", "bytes": 1, "symbols": 2}},
		"symbols": []any{map[string]any{"id": "go:a.go#A@1", "name": "A", "kind": "function", "file": "a.go", "line": 1, "definition": true}, map[string]any{"id": "go:a.go#B@2", "name": "B", "kind": "function", "file": "a.go", "line": 2, "definition": true}},
		"graph":   []any{map[string]any{"from": "go:a.go#A@1", "to": "go:a.go#B@2", "kind": "reference"}},
		"created": "1970-01-01T00:00:00Z",
	}
	data, _ := json.Marshal(legacy)
	sum := sha256.Sum256(data)
	c := hex.EncodeToString(sum[:])
	seg := "segment-" + c[:16] + ".json"
	manifest, _ := json.Marshal(map[string]any{"schema": 1, "revision": "r1", "repository": "x", "tool": "pyra-intelligence/1", "provider": "builtin", "segments": []any{map[string]any{"name": seg, "checksum": c, "bytes": len(data)}}, "checksum": c})
	if err := os.WriteFile(filepath.Join(dir, seg), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.readSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Legacy || len(snap.Graph) != 1 {
		t.Fatalf("legacy snapshot = %+v", snap)
	}
	if e := snap.Graph[0]; e.Kind != codegraph.KindReferences || e.Origin != codegraph.OriginNameUnique || e.Confidence != codegraph.ConfidenceNameUnique {
		t.Fatalf("legacy edge = %+v", e)
	}
	spec, _ := ToolSpecByName("get_architecture")
	env, err := CallTool(context.Background(), r, root, spec, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if env.Meta.EvidenceBasis != BasisLegacySnapshot {
		t.Fatalf("evidence basis = %q, want %q", env.Meta.EvidenceBasis, BasisLegacySnapshot)
	}
	st, _ := r.Status(context.Background(), StatusRequest{Operation: OperationStatus})
	if !st.Available || st.Provenance.Source != SourceLegacySnapshot {
		t.Fatalf("status = %+v", st)
	}
}
