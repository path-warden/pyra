package codehealth

// The health policy is intentionally small and auditable. Severity determines
// the base deduction, all biomarkers have unit weight, and independent category
// caps prevent many correlated findings from overwhelming the 1–10 score.
// These values are Pyra-owned policy parameters, not trained model constants.
var severityDeduction = map[string]float64{
	"low": 0.25, "medium": 0.5, "high": 1.0, "critical": 2.0,
}

var defectCaps = map[string]float64{
	"organizational": 3.0, "structural_complexity": 3.0,
	"test_coverage": 2.0, "size_and_complexity": 2.0,
	"duplication": 1.0, "test_quality": 1.0, "error_handling": 1.0,
}

// Unit weights keep each reported deduction explainable from severity alone.
var defectWeight = map[string]float64{}

var defectCategory = map[string]string{
	"brain_method": "structural_complexity", "low_cohesion": "structural_complexity",
	"god_class": "structural_complexity", "nested_complexity": "structural_complexity",
	"bumpy_road": "structural_complexity", "complex_conditional": "structural_complexity",
	"complex_method": "size_and_complexity", "large_method": "size_and_complexity",
	"primitive_obsession": "size_and_complexity", "god_file": "size_and_complexity",
	"dry_violation": "duplication", "untested_hotspot": "test_coverage",
	"coverage_gap": "test_coverage", "coverage_gradient": "test_coverage",
	"large_assertion_block": "test_quality", "duplicated_assertion_block": "test_quality",
	"error_handling":       "error_handling",
	"developer_congestion": "organizational", "knowledge_loss": "organizational",
	"hidden_coupling": "organizational", "function_hotspot": "organizational",
	"code_age_volatility": "organizational", "ownership_risk": "organizational",
	"churn_risk": "organizational", "change_entropy": "organizational",
	"co_change_scatter": "organizational", "prior_defect": "organizational",
	"ungoverned_hotspot": "organizational", "stale_governance": "organizational",
	"contradictory_decision": "organizational",
}

var dimensions = map[string][]string{
	"low_cohesion": {"defect", "maintainability"}, "brain_method": {"defect", "maintainability"},
	"primitive_obsession": {"defect", "maintainability"}, "dry_violation": {"defect", "maintainability"},
	"error_handling": {"defect", "maintainability"}, "god_class": {"defect", "maintainability"},
	"large_method": {"defect", "maintainability"}, "nested_complexity": {"defect", "maintainability"},
}

var maintWeight = map[string]float64{}
var maintCategory = map[string]string{
	"brain_method": "structural_complexity", "low_cohesion": "structural_complexity",
	"god_class": "structural_complexity", "nested_complexity": "structural_complexity",
	"large_method": "structural_complexity", "primitive_obsession": "size_and_complexity",
	"dry_violation": "duplication", "error_handling": "error_handling",
}
var maintCaps = map[string]float64{
	"structural_complexity": 4.0, "size_and_complexity": 2.0,
	"duplication": 2.0, "error_handling": 2.0,
}

// Performance markers (OKF-GZQ0FA2VP32F Requirement 1) deduct only from the
// performance dimension (REQ-112, C3); their `dimensions` entries below are
// performance-only. The category cap starts at 2.0, below the
// maintainability structural cap, until the weights are calibrated.
var perfWeight = map[string]float64{}
var perfCategory = map[string]string{
	"io_in_loop": "performance", "query_in_loop": "performance", "regex_compile_in_loop": "performance",
	"string_concat_in_loop": "performance", "sequential_await_in_loop": "performance",
}
var perfCaps = map[string]float64{"performance": 2.0}

func init() {
	for bm := range perfCategory {
		dimensions[bm] = []string{"performance"}
	}
}
