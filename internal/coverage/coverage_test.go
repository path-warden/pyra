package coverage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAdaptersNormalizeFormats(t *testing.T) {
	cases := []struct {
		name   string
		parse  func([]byte, string) (CoverageRun, error)
		data   string
		format Format
	}{
		{"lcov", ParseLCOV, "TN:\nSF:pkg/a.go\nDA:2,1\nDA:2,0\nend_of_record\n", FormatLCOV},
		{"cobertura", ParseCobertura, `<coverage><packages><package><classes><class filename="pkg/a.go"><lines><line number="2" hits="1"/></lines></class></classes></package></packages></coverage>`, FormatCobertura},
		{"clover", ParseClover, `<coverage><project><package name="p"><file name="pkg/a.go"><line num="2" count="1"/></file></package></project></coverage>`, FormatClover},
		{"coverage.py", ParseCoveragePy, `<coverage><packages><package name="p"><classes><class filename="pkg/a.py"><lines><line number="3" hits="2"/></lines></class></classes></package></packages></coverage>`, FormatCoveragePy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := tc.parse([]byte(tc.data), ".")
			if err != nil {
				t.Fatal(err)
			}
			if r.Format != tc.format || len(r.Files) != 1 || len(r.Files[0].Lines) != 1 {
				t.Fatalf("unexpected normalized result: %#v", r)
			}
			if r.Files[0].Lines[0].Line < 1 || !r.Files[0].Lines[0].Covered {
				t.Fatal("line was not covered")
			}
			if r.Digest == "" {
				t.Fatal("missing digest")
			}
		})
	}
}

func TestImpactUsesExactBoundariesAndSeparatesInference(t *testing.T) {
	r := CoverageRun{Tests: []TestCoverage{{ID: "measured", Files: []FileCoverage{{Path: "a.go", Lines: []LineCoverage{{Line: 10, Hits: 1, Covered: true}}}}}}}
	measured, inferred := ImpactedWithInferred(r, map[string][]LineRange{"a.go": {{Start: 10, End: 10}}}, []string{"measured", "inferred", "inferred"})
	if len(measured) != 1 || measured[0] != "measured" || len(inferred) != 1 || inferred[0] != "inferred" {
		t.Fatalf("measured=%v inferred=%v", measured, inferred)
	}
	measured, _ = Impacted(r, map[string][]LineRange{"a.go": {{Start: 11, End: 11}}})
	if len(measured) != 0 {
		t.Fatalf("adjacent line incorrectly intersected: %v", measured)
	}
}

func TestMalformedAndUnresolved(t *testing.T) {
	if _, err := ParseCobertura([]byte(`<coverage>`), "."); err == nil {
		t.Fatal("malformed XML accepted")
	}
	r, err := ParseLCOV([]byte("SF:../escape.go\nDA:1,1\nend_of_record\n"), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unresolved) != 1 || !r.Files[0].Unresolved || r.Files[0].Path != "../escape.go" {
		t.Fatalf("unresolved path lost: %#v", r)
	}
}

func TestStorePersistsDeduplicatedAggregateAndDetectsCorruption(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	run := CoverageRun{
		Format: FormatLCOV,
		Files:  []FileCoverage{{Path: "a.go", Lines: []LineCoverage{{Line: 3, Hits: 1, Covered: true}}}},
		Tests:  []TestCoverage{{ID: "measured", Files: []FileCoverage{{Path: "a.go", Lines: []LineCoverage{{Line: 3, Hits: 1, Covered: true}}}}}},
	}
	if err := store.Publish(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := reloaded.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Runs) != 1 || len(snapshot.Aggregate.Files) != 1 || len(snapshot.Aggregate.Tests) != 1 {
		t.Fatalf("coverage persistence lost or duplicated data: %#v", snapshot)
	}
	manifest := filepath.Join(store.Dir, "manifest.json")
	info, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("manifest mode = %o", info.Mode().Perm())
	}
	if err := os.WriteFile(manifest, []byte(`{"schema":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.Read(context.Background()); err == nil {
		t.Fatal("corrupt manifest accepted")
	}
}

func TestStoreRejectsManifestSymlinkWithoutClobberingTarget(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ensureDir(); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err = os.WriteFile(outside, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(store.Dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if err = store.Publish(context.Background(), CoverageRun{Format: FormatLCOV}); err == nil {
		t.Fatal("manifest symlink accepted")
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "unchanged" {
		t.Fatalf("external target changed: %q (%v)", data, err)
	}
}
