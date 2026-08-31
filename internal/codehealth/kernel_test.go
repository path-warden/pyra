package codehealth

import (
	"math"
	"testing"
)

func fptr(v float64) *float64 { return &v }

// caseFindings builds representative independent policy cases.
func caseFindings(i int) []Finding {
	switch i {
	case 0:
		return []Finding{{Biomarker: "god_class", Severity: "high"}}
	case 1:
		return []Finding{
			{Biomarker: "large_method", Severity: "medium"},
			{Biomarker: "complex_method", Severity: "high"},
			{Biomarker: "nested_complexity", Severity: "high"},
		}
	case 2:
		return []Finding{
			{Biomarker: "co_change_scatter", Severity: "critical"},
			{Biomarker: "change_entropy", Severity: "high"},
			{Biomarker: "churn_risk", Severity: "high"},
			{Biomarker: "ownership_risk", Severity: "medium"},
		}
	case 3:
		return []Finding{{Biomarker: "coverage_gradient", Severity: "medium", Deduction: fptr(0.8)}}
	case 4:
		return []Finding{
			{Biomarker: "god_class", Severity: "critical"},
			{Biomarker: "large_method", Severity: "high"},
			{Biomarker: "dry_violation", Severity: "medium"},
			{Biomarker: "error_handling", Severity: "low"},
		}
	default:
		return nil
	}
}

func TestScoreFile_BoundedAndFindingsReduceRelevantScores(t *testing.T) {
	empty, _ := ScoreFile(nil)
	if empty != (Scores{Defect: 10, Maintainability: 10, Performance: 10}) {
		t.Fatalf("empty findings = %+v", empty)
	}
	for i := range 5 {
		scores, impact := ScoreFile(caseFindings(i))
		if scores.Defect < 1 || scores.Defect > 10 || scores.Maintainability < 1 || scores.Maintainability > 10 || scores.Performance < 1 || scores.Performance > 10 {
			t.Fatalf("case %d outside score bounds: %+v", i, scores)
		}
		if scores.Defect >= 10 {
			t.Errorf("case %d finding did not reduce defect score", i)
		}
		if len(impact) != len(caseFindings(i)) {
			t.Errorf("case %d impacts = %d, want %d", i, len(impact), len(caseFindings(i)))
		}
	}
}

func TestScoreFile_CategoryCapScalesProportionally(t *testing.T) {
	// Three organizational criticals exceed the independent 3.0 category cap.
	fs := []Finding{
		{Biomarker: "churn_risk", Severity: "critical"},
		{Biomarker: "change_entropy", Severity: "critical"},
		{Biomarker: "co_change_scatter", Severity: "critical"},
	}
	s, impact := ScoreFile(fs)
	if math.Abs(s.Defect-(10.0-3.0)) > 1e-9 {
		t.Errorf("capped organizational defect = %v, want 7.0", s.Defect)
	}
	// Per-finding impacts sum to the cap.
	sum := 0.0
	for _, d := range impact {
		sum += d
	}
	if math.Abs(sum-3.0) > 1e-9 {
		t.Errorf("impacts sum = %v, want 3.0 (the cap)", sum)
	}
}

func TestScoreFile_PerformanceEmpty(t *testing.T) {
	s, _ := ScoreFile([]Finding{{Biomarker: "god_class", Severity: "critical"}})
	if s.Performance != 10.0 {
		t.Errorf("performance = %v, want 10.0 (no detectors)", s.Performance)
	}
}
