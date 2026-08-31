package indexing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testSnapshot() Snapshot {
	return Snapshot{Revision: "r1", Repository: "repo", Tool: "tool", Provider: "provider",
		Files:   []FileFact{{Path: "z.go"}, {Path: "a.go"}},
		Symbols: []SymbolFact{{ID: "z", Name: "z"}, {ID: "a", Name: "a"}}}
}

func TestStorePublishesStableOrderAndReads(t *testing.T) {
	root := t.TempDir()
	s, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(context.Background(), testSnapshot()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Schema != SchemaVersion || got.Files[0].Path != "a.go" || got.Symbols[0].ID != "a" {
		t.Fatalf("unstable snapshot: %+v", got)
	}
}

func TestStoreCancellationPreservesLastGoodSnapshot(t *testing.T) {
	root := t.TempDir()
	s, _ := NewStore(root)
	if err := s.Publish(context.Background(), testSnapshot()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Publish(ctx, Snapshot{Revision: "bad"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Publish error = %v", err)
	}
	got, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != "r1" {
		t.Fatalf("last good snapshot replaced: %q", got.Revision)
	}
}

func TestStoreFailedPublicationLeavesManifestUsable(t *testing.T) {
	root := t.TempDir()
	s, _ := NewStore(root)
	if err := s.Publish(context.Background(), testSnapshot()); err != nil {
		t.Fatal(err)
	}
	before, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	candidate := Snapshot{Schema: SchemaVersion, Revision: "r2", Created: "1970-01-01T00:00:00Z"}
	data, _ := StableJSON(candidate)
	name := "segment-" + checksum(data)[:16] + ".json"
	old := filepath.Join(s.Dir, name)
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(context.Background(), candidate); err == nil {
		t.Fatal("expected failed publication")
	}
	after, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision {
		t.Fatalf("manifest did not preserve last good snapshot: %q", after.Revision)
	}
}

func TestStoreRejectsConcurrentWriter(t *testing.T) {
	root := t.TempDir()
	s, _ := NewStore(root)
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(s.Dir, ".lock")
	if err := os.WriteFile(lock, []byte("held"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(context.Background(), testSnapshot()); err == nil {
		t.Fatal("concurrent writer accepted")
	}
}

func TestStoreRejectsCorruptManifestSegmentAndSchema(t *testing.T) {
	root := t.TempDir()
	s, _ := NewStore(root)
	if err := s.Publish(context.Background(), testSnapshot()); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(s.Dir, "manifest.json")
	original, _ := os.ReadFile(manifest)
	if err := os.WriteFile(manifest, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background()); err == nil {
		t.Fatal("corrupt manifest accepted")
	}
	if err := os.WriteFile(manifest, original, 0600); err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(original, &m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, m.Segments[0].Name), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background()); err == nil {
		t.Fatal("corrupt segment accepted")
	}
	if err := os.WriteFile(manifest, []byte(`{"schema":99,"segments":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background()); err == nil {
		t.Fatal("unsupported schema accepted")
	}
}
