package indexing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// exportTest publishes a snapshot at testCommit and exports it.
func exportTest(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "snap")
	if _, err := publishTest(t, testCommit).Export(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	return out
}

// stateFiles returns every file in the store's directory and its bytes.
func stateFiles(t *testing.T, s *Store) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

// TestImportPublishesWithTheLocalRepositoryID (REQ-1002, design 3.9).
func TestImportPublishesWithTheLocalRepositoryID(t *testing.T) {
	dir := exportTest(t)
	dst := publishTest(t, strings.Repeat("e", 40))
	m, err := dst.Import(context.Background(), dir, "local-id", nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := dst.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Revision != testCommit || snap.Repository != "local-id" || m.Repository != "local-id" || len(snap.Files) != 1 || snap.Files[0].Source != "package a\n" {
		t.Fatalf("imported snapshot = %+v", snap)
	}
	if rev, ok := dst.ImportedRevision(); !ok || rev != testCommit {
		t.Errorf("marker = %q, %v; want %s", rev, ok, testCommit)
	}
	if err := dst.ClearImported(); err != nil {
		t.Fatal(err)
	}
	if _, ok := dst.ImportedRevision(); ok {
		t.Error("ClearImported left the marker")
	}
	if err := dst.ClearImported(); err != nil {
		t.Errorf("ClearImported without a marker = %v", err)
	}
}

// TestImportRefusalsLeaveTheStateUnchanged (REQ-1002, REQ-1003).
func TestImportRefusalsLeaveTheStateUnchanged(t *testing.T) {
	segment := func(dir string) string {
		m, _ := readManifest(t, dir)
		return filepath.Join(dir, m.Segments[0].Name)
	}
	cases := []struct {
		name, reason string
		tamper       func(t *testing.T, dir string)
		check        func(Manifest) error
		readOnly     bool
	}{
		{name: "tampered segment", reason: ImportInvalid, tamper: func(t *testing.T, dir string) {
			p := segment(dir)
			b, _ := os.ReadFile(p)
			_ = os.WriteFile(p, []byte(strings.Replace(string(b), "package a", "package b", 1)), 0o600)
		}},
		{name: "tampered manifest revision", reason: ImportInvalid, tamper: func(t *testing.T, dir string) {
			m, _ := readManifest(t, dir)
			m.Revision = strings.Repeat("f", 40)
			writeManifest(t, dir, m)
		}},
		{name: "tampered manifest checksum", reason: ImportInvalid, tamper: func(t *testing.T, dir string) {
			m, _ := readManifest(t, dir)
			m.Checksum = strings.Repeat("0", 64)
			writeManifest(t, dir, m)
		}},
		{name: "missing segment", reason: ImportInvalid, tamper: func(t *testing.T, dir string) { _ = os.Remove(segment(dir)) }},
		{name: "legacy", reason: ImportLegacy, tamper: func(t *testing.T, dir string) {
			p := segment(dir)
			var raw map[string]any
			b, _ := os.ReadFile(p)
			_ = json.Unmarshal(b, &raw)
			raw["schema"] = 1
			seg, _ := json.Marshal(raw)
			_ = os.Remove(p)
			c := checksum(seg)
			name := "segment-" + c[:16] + ".json"
			_ = os.WriteFile(filepath.Join(dir, name), seg, 0o600)
			m, _ := readManifest(t, dir)
			m.Schema, m.Segments, m.Checksum = 1, []Segment{{Name: name, Checksum: c, Bytes: int64(len(seg))}}, c
			writeManifest(t, dir, m)
		}},
		{name: "check refuses", reason: ImportNotAncestor, check: func(Manifest) error {
			return &ImportError{ImportNotAncestor, errors.New("not an ancestor")}
		}},
		{name: "check fails", reason: ImportInvalid, check: func(Manifest) error { return errors.New("boom") }},
		{name: "read-only", reason: ImportReadOnly, readOnly: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := exportTest(t)
			if c.tamper != nil {
				c.tamper(t, dir)
			}
			dst := publishTest(t, strings.Repeat("e", 40))
			before := stateFiles(t, dst)
			if c.readOnly {
				statepath.SetReadOnly(true)
				t.Cleanup(func() { statepath.SetReadOnly(false) })
			}
			_, err := dst.Import(context.Background(), dir, "local-id", c.check)
			var ie *ImportError
			if !errors.As(err, &ie) || ie.Reason != c.reason {
				t.Fatalf("Import = %v, want reason %s", err, c.reason)
			}
			if c.readOnly && !errors.Is(err, statepath.ErrReadOnly) {
				t.Error("a read-only refusal must wrap statepath.ErrReadOnly")
			}
			if after := stateFiles(t, dst); !reflect.DeepEqual(after, before) {
				t.Errorf("a refused import changed the state directory")
			}
		})
	}
}

// TestImportStoppedBeforeTheManifestKeepsTheOldSnapshot: an import that stops
// before the manifest's rename leaves the old snapshot in force and writes no
// marker (REQ-1003).
func TestImportStoppedBeforeTheManifestKeepsTheOldSnapshot(t *testing.T) {
	dir := exportTest(t)
	old := strings.Repeat("e", 40)
	dst := publishTest(t, old)
	publishHook = func(stage string) error {
		if stage == "manifest" {
			return errors.New("interrupted")
		}
		return nil
	}
	t.Cleanup(func() { publishHook = nil })
	if _, err := dst.Import(context.Background(), dir, "local-id", nil); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("Import = %v, want the interruption", err)
	}
	snap, err := dst.Read(context.Background())
	if err != nil || snap.Revision != old {
		t.Fatalf("after an interrupted import: %v, revision %q, want the old %s", err, snap.Revision, old)
	}
	if _, ok := dst.ImportedRevision(); ok {
		t.Error("an interrupted import wrote the marker")
	}
}
