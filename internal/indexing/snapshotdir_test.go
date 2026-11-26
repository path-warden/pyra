package indexing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func publishTest(t *testing.T, revision string) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{Revision: revision, Repository: RepositoryID(s.Root), Tool: "pyra-intelligence/1", Provider: "builtin",
		Files: []FileFact{{Path: "a.go", Digest: "d", Bytes: 1, Source: "package a\n"}}}
	if err := s.Publish(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
	return s
}

func readManifest(t *testing.T, dir string) (Manifest, []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m, b
}

func writeManifest(t *testing.T, dir string, m Manifest) {
	t.Helper()
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestReadChecksManifestFieldsAgainstTheSegment: a manifest edited to name
// another commit, repository, tool, or provider than its segment holds is
// refused (OKF-GRGF6NN9NVWE design 3.9, fact 3).
func TestReadChecksManifestFieldsAgainstTheSegment(t *testing.T) {
	for _, field := range []string{"revision", "repository", "tool", "provider"} {
		t.Run(field, func(t *testing.T) {
			s := publishTest(t, testCommit)
			m, _ := readManifest(t, s.Dir)
			switch field {
			case "revision":
				m.Revision = strings.Repeat("f", 40)
			case "repository":
				m.Repository = "other"
			case "tool":
				m.Tool = "pyra-intelligence/0"
			case "provider":
				m.Provider = "lsp"
			}
			writeManifest(t, s.Dir, m)
			if _, err := s.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "does not match its segment: "+field) {
				t.Fatalf("Read = %v, want a %s mismatch", err, field)
			}
		})
	}
}

// TestReadRefusesAnInvalidSegmentName: the manifest cannot point the read
// outside the snapshot directory.
func TestReadRefusesAnInvalidSegmentName(t *testing.T) {
	s := publishTest(t, testCommit)
	m, _ := readManifest(t, s.Dir)
	m.Segments[0].Name = "../segment-0123456789abcdef.json"
	writeManifest(t, s.Dir, m)
	if _, err := s.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid segment") {
		t.Fatalf("Read = %v, want an invalid segment name", err)
	}
}

// TestReadRefusesASymlinkedManifest: a snapshot file must be a regular file.
func TestReadRefusesASymlinkedManifest(t *testing.T) {
	s := publishTest(t, testCommit)
	real := filepath.Join(t.TempDir(), "manifest.json")
	data, _ := os.ReadFile(filepath.Join(s.Dir, "manifest.json"))
	if err := os.WriteFile(real, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(s.Dir, "manifest.json"))
	if err := os.Symlink(real, filepath.Join(s.Dir, "manifest.json")); err != nil {
		t.Skip(err)
	}
	if _, err := s.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("Read = %v, want a refusal", err)
	}
}

// TestExportCopiesTheSnapshotByteForByte (REQ-1001).
func TestExportCopiesTheSnapshotByteForByte(t *testing.T) {
	s := publishTest(t, testCommit)
	for name, out := range map[string]string{"absent": filepath.Join(t.TempDir(), "new", "snap"), "empty": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			m, err := s.Export(context.Background(), out)
			if err != nil {
				t.Fatal(err)
			}
			if m.Revision != testCommit {
				t.Errorf("revision = %q", m.Revision)
			}
			entries, _ := os.ReadDir(out)
			if len(entries) != 2 {
				t.Fatalf("out holds %d entries, want the segment and the manifest", len(entries))
			}
			for _, name := range []string{"manifest.json", m.Segments[0].Name} {
				want, _ := os.ReadFile(filepath.Join(s.Dir, name))
				got, err := os.ReadFile(filepath.Join(out, name))
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s differs from the state directory's copy (%v)", name, err)
				}
			}
			if v, err := readSnapshotDir(out); err != nil || v.Snapshot.Revision != testCommit {
				t.Errorf("the exported directory does not verify: %v", err)
			}
		})
	}
}

// TestExportRefusals: nothing is written for a snapshot an import could not
// check, or for a destination that holds anything.
func TestExportRefusals(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(file, []byte("x"), 0o600)
	full := t.TempDir()
	_ = os.WriteFile(filepath.Join(full, "keep"), []byte("x"), 0o600)
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(t.TempDir(), link)

	missing, _ := NewStore(t.TempDir())
	cases := []struct {
		name, reason string
		store        *Store
		out          string
	}{
		{"missing", ExportMissing, missing, ""},
		{"dirty", ExportNotCommit, publishTest(t, testCommit+"-dirty-abc"), ""},
		{"working tree", ExportNotCommit, publishTest(t, "working-tree"), ""},
		{"short", ExportNotCommit, publishTest(t, testCommit[:12]), ""},
		{"file", ExportDestination, publishTest(t, testCommit), file},
		{"not empty", ExportDestination, publishTest(t, testCommit), full},
		{"symlink", ExportDestination, publishTest(t, testCommit), link},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := c.out
			if out == "" {
				out = filepath.Join(t.TempDir(), "snap")
			}
			_, err := c.store.Export(context.Background(), out)
			var ee *ExportError
			if !errors.As(err, &ee) || ee.Reason != c.reason {
				t.Fatalf("Export = %v, want reason %s", err, c.reason)
			}
			if c.out == "" {
				if _, err := os.Lstat(out); !os.IsNotExist(err) {
					t.Errorf("a refused export created %s", out)
				}
			}
		})
	}
	if entries, _ := os.ReadDir(full); len(entries) != 1 {
		t.Error("a refused export changed a non-empty destination")
	}
}

// TestExportRefusesALegacySnapshot: an import would refuse schema 1.
func TestExportRefusesALegacySnapshot(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seg, _ := json.Marshal(map[string]any{"schema": 1, "revision": testCommit, "repository": "x", "tool": "t", "provider": "p", "files": []any{}, "symbols": []any{}, "created": ""})
	c := checksum(seg)
	name := "segment-" + c[:16] + ".json"
	_ = os.WriteFile(filepath.Join(s.Dir, name), seg, 0o600)
	writeManifest(t, s.Dir, Manifest{Schema: 1, Revision: testCommit, Repository: "x", Tool: "t", Provider: "p", Segments: []Segment{{Name: name, Checksum: c, Bytes: int64(len(seg))}}, Checksum: c})
	var ee *ExportError
	if _, err := s.Export(context.Background(), filepath.Join(t.TempDir(), "snap")); !errors.As(err, &ee) || ee.Reason != ExportLegacy {
		t.Fatalf("Export = %v, want reason legacy", err)
	}
}
