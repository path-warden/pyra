package codehealth

import (
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

func goldenReport(t *testing.T, mutate func(*Inputs)) Report {
	t.Helper()
	root := goldenFixture(t)
	in := Inputs{Ops: codeintel.NewOps(nil, root), Roots: []string{root}, Root: root}
	if mutate != nil {
		mutate(&in)
	}
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// TestPerformanceScoresOnlyPerformance proves performance findings deduct
// only from the performance dimension (OKF-GZQ0FA2VP32F REQ-112): files
// without sinks score exactly 10.0 on it, and the defect and maintainability
// scores match the pre-slice golden (TestHealthGolden).
func TestPerformanceScoresOnlyPerformance(t *testing.T) {
	rep := goldenReport(t, nil)
	perfScore := map[string]float64{}
	for _, f := range rep.Files {
		perfScore[f.Path] = f.Performance
	}
	for _, clean := range []string{"good.go", "web/a.js", "web/b.js", "web/a.test.js"} {
		if s, ok := perfScore[clean]; ok && s != 10.0 {
			t.Errorf("%s has no sinks but scores %.2f on performance", clean, s)
		}
	}
	// svc.py: query (actionable, grows) and regex compile per row.
	if perfScore["svc.py"] >= 10.0 {
		t.Errorf("svc.py should lose performance points, got %.2f", perfScore["svc.py"])
	}
	// bad.go only reads files per path: expected, so reported but not scored.
	if perfScore["bad.go"] != 10.0 {
		t.Errorf("bad.go's expected fs loop must not deduct, got %.2f", perfScore["bad.go"])
	}
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if isPerformance(fd.Biomarker) && (fd.Actionability == "" || fd.Magnitude == "" || fd.Remediation[:9] != "advisory:") {
				t.Errorf("%s: unlabelled performance finding %+v", f.Path, fd)
			}
		}
	}
}

// TestExpectedFindingsHiddenByDefault proves `expected` findings are hidden
// and counted unless ShowExpected is set (REQ-110).
func TestExpectedFindingsHiddenByDefault(t *testing.T) {
	has := func(r Report, path, marker string) bool {
		for _, f := range r.Files {
			if f.Path != path {
				continue
			}
			for _, fd := range f.Findings {
				if fd.Biomarker == marker {
					return true
				}
			}
		}
		return false
	}
	def := goldenReport(t, nil)
	if has(def, "bad.go", "io_in_loop") || def.ExpectedHidden != 1 {
		t.Errorf("default listing must hide the expected io_in_loop (hidden=%d)", def.ExpectedHidden)
	}
	if !has(def, "svc.py", "query_in_loop") || !has(def, "svc.py", "regex_compile_in_loop") {
		t.Error("actionable findings must be listed by default")
	}
	all := goldenReport(t, func(in *Inputs) { in.ShowExpected = true })
	if !has(all, "bad.go", "io_in_loop") || all.ExpectedHidden != 0 {
		t.Errorf("--all must show expected findings (hidden=%d)", all.ExpectedHidden)
	}
}

// TestTriageHookSemantics covers false_positive, acknowledged, and resolved
// statuses applied through the Triage hook (REQ-402–REQ-405).
func TestTriageHookSemantics(t *testing.T) {
	status := map[string]string{"low_cohesion": TriageFalsePositive, "error_handling": TriageAcknowledged, "dry_violation": TriageResolved}
	hook := func(f Finding) (string, string, string) {
		return "fp-" + f.Biomarker, status[f.Biomarker], "reviewed"
	}
	base := goldenReport(t, nil)
	rep := goldenReport(t, func(in *Inputs) { in.Triage = hook })
	find := func(r Report, path string) *FileHealth {
		for i := range r.Files {
			if r.Files[i].Path == path {
				return &r.Files[i]
			}
		}
		t.Fatalf("%s missing", path)
		return nil
	}
	svc, svcBase := find(rep, "svc.py"), find(base, "svc.py")
	for _, fd := range svc.Findings {
		if fd.Biomarker == "low_cohesion" {
			t.Error("false_positive findings are hidden by default")
		}
		if fd.Biomarker == "error_handling" && fd.Triage != TriageAcknowledged {
			t.Errorf("acknowledged finding must show its status, got %q", fd.Triage)
		}
		if fd.Fingerprint == "" {
			t.Error("every finding carries its fingerprint when triage is on")
		}
	}
	if svc.TriagedHidden != 1 || svc.Defect <= svcBase.Defect {
		t.Errorf("false positive is hidden and unscored: hidden=%d defect %.2f vs %.2f", svc.TriagedHidden, svc.Defect, svcBase.Defect)
	}
	if a := find(rep, "web/a.js"); a.Defect != 10.0 || a.TriagedHidden != 1 {
		t.Errorf("resolved finding on unchanged content is hidden and unscored: %+v", a)
	}
	inc := goldenReport(t, func(in *Inputs) { in.Triage = hook; in.IncludeTriaged = true })
	found := false
	for _, fd := range find(inc, "svc.py").Findings {
		if fd.Biomarker == "low_cohesion" && fd.Triage == TriageFalsePositive && fd.TriageReason == "reviewed" {
			found = true
		}
	}
	if !found {
		t.Error("IncludeTriaged must show false positives with their reason")
	}
}

// TestIncludeTriagedKeepsExpectedHidden proves --include-triaged shows
// triaged findings but still needs --all for `expected` ones.
func TestIncludeTriagedKeepsExpectedHidden(t *testing.T) {
	hook := func(f Finding) (string, string, string) {
		if f.Biomarker == "io_in_loop" {
			return "fp", TriageFalsePositive, "x"
		}
		return "fp", "", ""
	}
	rep := goldenReport(t, func(in *Inputs) { in.Triage = hook; in.IncludeTriaged = true })
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Biomarker == "io_in_loop" {
				t.Errorf("an expected finding must stay hidden without --all: %+v", fd)
			}
		}
	}
	all := goldenReport(t, func(in *Inputs) { in.Triage = hook; in.IncludeTriaged = true; in.ShowExpected = true })
	found := false
	for _, f := range all.Files {
		for _, fd := range f.Findings {
			found = found || (fd.Biomarker == "io_in_loop" && fd.Triage == TriageFalsePositive)
		}
	}
	if !found {
		t.Error("--include-triaged --all must show the triaged expected finding")
	}
}
