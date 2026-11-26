package cli

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/healthsession"
	"github.com/chasedputnam/pyra/internal/sarif"
	"github.com/chasedputnam/pyra/internal/triage"
)

// updateGateGolden rewrites the committed gate goldens. Run it only when a gate
// change is intended and approved:
//
//	go test ./internal/cli -run TestGateGolden -update-gate-golden
var updateGateGolden = flag.Bool("update-gate-golden", false, "rewrite internal/cli/testdata/gate-golden")

// TestGateGolden pins `pyra gate` and `pyra gate --risk` output byte for byte
// (JSON and SARIF) on fixed fixtures. Intelligence-plane work must never change
// these (OKF-27TJ9XVBF6DY REQ-703, OKF-3YZWFZ1FF1C3 REQ-504, OKF-1S8PK4X03JRA REQ-103).
func TestGateGolden(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) string
		src   changegate.Source
		on    bool
		risk  bool
	}{
		{name: "corpus", setup: governedStore, on: false},
		{name: "change-aware", setup: governedStore, src: changegate.Source{Kind: changegate.SourceExplicit, Files: []string{"internal/cache/store.go"}}, on: true},
		{name: "risk-staged", setup: stageRiskRepo, src: changegate.Source{Kind: changegate.SourceStaged}, on: true, risk: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.setup(t)
			res, _, err := computeGate(root, config.Default(), tc.src, tc.on, tc.risk)
			if err != nil {
				t.Fatal(err)
			}
			jsonOut, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			sarifOut, err := json.MarshalIndent(sarif.FromIssues("pyra", "golden", res.Issues), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			compareGateGolden(t, filepath.Join("testdata", "gate-golden", tc.name+".json"), normalizeGateRoot(root, jsonOut))
			compareGateGolden(t, filepath.Join("testdata", "gate-golden", tc.name+".sarif"), normalizeGateRoot(root, sarifOut))
		})
	}
}

func governedStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeGateFile(t, root, "canon/d.md", governedDecision("OKF-000000000AAA"))
	return root
}

// normalizeGateRoot replaces the per-run temporary root (in both its given and
// symlink-resolved forms) so goldens are independent of the temp directory.
func normalizeGateRoot(root string, data []byte) []byte {
	out := string(data)
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		out = strings.ReplaceAll(out, real, "$ROOT")
	}
	out = strings.ReplaceAll(out, root, "$ROOT")
	return []byte(out + "\n")
}

func compareGateGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	compareGoldenFile(t, path, got, *updateGateGolden, "-update-gate-golden")
}

// compareGoldenFile fails the test unless got equals the golden at path. With
// update set it rewrites the golden instead. updateFlag names the flag in the
// failure message.
func compareGoldenFile(t *testing.T, path string, got []byte, update bool, updateFlag string) {
	t.Helper()
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run with %s only for an approved output change): %v", path, updateFlag, err)
	}
	if string(want) != string(got) {
		t.Fatalf("output drifted from %s\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

// TestGateGoldenIgnoresTriage proves triage state never changes gate output
// (OKF-GZQ0FA2VP32F REQ-407): the same fixtures with a triage file present
// match the same goldens, with and without --risk.
func TestGateGoldenIgnoresTriage(t *testing.T) {
	triageFile := `{"schema_version":1,"entries":{"0123456789abcdef":{"status":"false_positive","reason":"x","marker":"canon-governed-change","file":"internal/cache/store.go","file_sha":"","recorded_at":"2026-09-28T00:00:00Z"}}}`
	cases := []struct {
		name  string
		setup func(t *testing.T) string
		src   changegate.Source
		on    bool
		risk  bool
	}{
		{name: "corpus", setup: governedStore},
		{name: "change-aware", setup: governedStore, src: changegate.Source{Kind: changegate.SourceExplicit, Files: []string{"internal/cache/store.go"}}, on: true},
		{name: "risk-staged", setup: stageRiskRepo, src: changegate.Source{Kind: changegate.SourceStaged}, on: true, risk: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.setup(t)
			writeGateFile(t, root, ".pyra/intelligence/triage.json", triageFile)
			recordRealTriage(t, root)
			res, _, err := computeGate(root, config.Default(), tc.src, tc.on, tc.risk)
			if err != nil {
				t.Fatal(err)
			}
			jsonOut, _ := json.MarshalIndent(res, "", "  ")
			sarifOut, _ := json.MarshalIndent(sarif.FromIssues("pyra", "golden", res.Issues), "", "  ")
			compareGateGolden(t, filepath.Join("testdata", "gate-golden", tc.name+".json"), normalizeGateRoot(root, jsonOut))
			compareGateGolden(t, filepath.Join("testdata", "gate-golden", tc.name+".sarif"), normalizeGateRoot(root, sarifOut))
		})
	}
}

// recordRealTriage replaces the placeholder triage file with one recorded
// through the real path: the fingerprint of an actual code-health finding,
// computed in a scratch repository so the gate fixture's own inputs are
// unchanged apart from the triage file.
func recordRealTriage(t *testing.T, root string) {
	t.Helper()
	scratch := t.TempDir()
	writeGateFile(t, scratch, "scan.py", "def scan(rows, cursor):\n    for row in rows:\n        cursor.execute(\"SELECT 1\", row)\n")
	h, err := healthsession.New(scratch, healthsession.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.In.IncludeTriaged = true
	rep, err := h.Analyze()
	if err != nil {
		t.Fatal(err)
	}
	var fp string
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Biomarker == "query_in_loop" {
				fp = fd.Fingerprint
			}
		}
	}
	if fp == "" {
		t.Fatal("expected a real query_in_loop finding")
	}
	if _, err := triage.Record(h.Triage, scratch, rep, fp, triage.FalsePositive, "golden", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(h.Triage.Path())
	if err != nil {
		t.Fatal(err)
	}
	writeGateFile(t, root, ".pyra/intelligence/triage.json", string(data))
}
