package triage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/testkit"
)

const svc = `import re


def scan(rows, cursor):
    for row in rows:
        cursor.execute("SELECT 1", row)
        re.compile("x+")
`

func analyze(t *testing.T, root string, include bool) codehealth.Report {
	t.Helper()
	entries, err := Open(root, config.Default()).Load()
	warn := ""
	if err != nil {
		warn, entries = err.Error(), nil
	}
	in := codehealth.Inputs{Ops: codeintel.NewOps(nil, root), Roots: []string{root}, Root: root, IncludeTriaged: include}
	in.Triage = Hook(root, entries)
	rep, err := codehealth.Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	rep.TriageWarning = warn
	return rep
}

func finding(rep codehealth.Report, marker string) *codehealth.Finding {
	for _, f := range rep.Files {
		for i := range f.Findings {
			if f.Findings[i].Biomarker == marker {
				return &f.Findings[i]
			}
		}
	}
	return nil
}

// TestTriageLifecycle covers every status (OKF-GZQ0FA2VP32F REQ-401–REQ-405).
func TestTriageLifecycle(t *testing.T) {
	testkit.WithNoNetwork(t)
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{"svc.py": svc})
	st := Open(root, config.Default())
	now := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)

	rep := analyze(t, root, false)
	q := finding(rep, "query_in_loop")
	if q == nil || q.Fingerprint == "" {
		t.Fatalf("expected a fingerprinted query_in_loop, got %+v", rep.Files)
	}
	again := analyze(t, root, false)
	if finding(again, "query_in_loop").Fingerprint != q.Fingerprint {
		t.Fatal("fingerprints must be stable across runs")
	}

	// false_positive: hidden by default, shown with its reason on request.
	if _, err := Record(st, root, rep, q.Fingerprint, FalsePositive, "batched upstream", now); err != nil {
		t.Fatal(err)
	}
	if finding(analyze(t, root, false), "query_in_loop") != nil {
		t.Error("false_positive must be omitted from default output")
	}
	inc := finding(analyze(t, root, true), "query_in_loop")
	if inc == nil || inc.Triage != "false_positive" || inc.TriageReason != "batched upstream" {
		t.Errorf("--include-triaged must show the false positive with its reason: %+v", inc)
	}

	// acknowledged: shown with its status.
	r := finding(rep, "regex_compile_in_loop")
	if _, err := Record(st, root, rep, r.Fingerprint, Acknowledged, "cold path", now); err != nil {
		t.Fatal(err)
	}
	if got := finding(analyze(t, root, false), "regex_compile_in_loop"); got == nil || got.Triage != "acknowledged" {
		t.Errorf("acknowledged finding must be shown with its status: %+v", got)
	}

	// resolved: hidden while the file is unchanged; open again after a change.
	if _, err := Record(st, root, rep, r.Fingerprint, Resolved, "fixed elsewhere", now); err != nil {
		t.Fatal(err)
	}
	if finding(analyze(t, root, false), "regex_compile_in_loop") != nil {
		t.Error("resolved finding on unchanged content must be hidden")
	}
	if err := os.WriteFile(filepath.Join(root, "svc.py"), []byte(svc+"\n# touched\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := finding(analyze(t, root, false), "regex_compile_in_loop"); got == nil || got.Triage != "" {
		t.Errorf("resolved finding must reopen after its file changes: %+v", got)
	}

	if _, err := Record(st, root, rep, "0123456789abcdef", Acknowledged, "x", now); err == nil {
		t.Error("recording an unknown fingerprint must fail")
	}
	if _, err := Record(st, root, rep, q.Fingerprint, Acknowledged, " ", now); err == nil {
		t.Error("a reason is required")
	}
	if _, err := ParseStatus("wontfix"); err == nil {
		t.Error("unknown statuses are rejected")
	}
}

// TestCorruptTriageFileIgnoredAndKept proves a corrupt file warns, is
// ignored for the run, and is never overwritten (REQ-409).
func TestCorruptTriageFileIgnoredAndKept(t *testing.T) {
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{"svc.py": svc, ".pyra/intelligence/triage.json": "{not json"})
	st := Open(root, config.Default())
	if _, err := st.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load = %v, want ErrCorrupt", err)
	}
	rep := analyze(t, root, false)
	if rep.TriageWarning == "" || finding(rep, "query_in_loop") == nil {
		t.Error("a corrupt file is reported and triage is ignored")
	}
	if err := st.Set(finding(rep, "query_in_loop").Fingerprint, Entry{Status: Acknowledged, Reason: "x"}); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Set on a corrupt file = %v, want ErrCorrupt", err)
	}
	data, _ := os.ReadFile(st.Path())
	if string(data) != "{not json" {
		t.Error("the corrupt file must be left in place unchanged")
	}
}

// TestNeverWritesUnderCanonRoot proves triage refuses a Canon root (REQ-408)
// and otherwise writes only .pyra/intelligence/triage.json.
func TestNeverWritesUnderCanonRoot(t *testing.T) {
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{"svc.py": svc})
	fp := strings.Repeat("a", 16)
	for _, roots := range [][]string{{"."}, {".pyra"}, {".pyra/intelligence"}} {
		cfg := config.Default()
		cfg.CanonRoots = roots
		if err := Open(root, cfg).Set(fp, Entry{Status: Acknowledged, Reason: "x"}); err == nil {
			t.Errorf("canon_roots %v: triage must refuse to write under a Canon root", roots)
		}
	}
	if err := Open(root, config.Default()).Set(fp, Entry{Status: Acknowledged, Reason: "x"}); err != nil {
		t.Fatal(err)
	}
	var written []string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(root, p)
			written = append(written, filepath.ToSlash(rel))
		}
		return nil
	})
	if strings.Join(written, ",") != ".pyra/intelligence/triage.json,svc.py" {
		t.Errorf("unexpected files: %v", written)
	}
	if err := Open(root, config.Default()).Set("not-a-fingerprint", Entry{}); err == nil {
		t.Error("malformed fingerprints are rejected")
	}
}
