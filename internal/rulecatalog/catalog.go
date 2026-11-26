// Package rulecatalog lists every rule code a Pyra command can put on a
// finding, so that a consumer can hold the codes it records to a closed set
// (OKF-GRGF6NN9NVWE Requirement 4).
//
// A rule code is the Code of a Canon gate, relationship, projection,
// change-aware, change-risk, trusted-input, workspace-check, or bundle-
// validation finding. Intelligence API error codes and code-health markers are
// other namespaces and are not listed. A test scans the packages that
// cmd/pyra links and fails when a code they can emit is missing here, or when a
// code here is no longer emitted.
package rulecatalog

import (
	"sort"

	"github.com/chasedputnam/pyra/internal/canon/model"
)

// Version changes whenever a rule is added, removed, or changes meaning, so a
// consumer can tell that it may meet a code it does not know (REQ-404). A code
// is never reused for a different meaning.
const Version = "1"

// Rule describes one rule code.
type Rule struct {
	Code string `json:"code"`
	// DefaultSeverity is "error" (blocking unless the enforcement policy says
	// otherwise) or "warning" (advisory).
	DefaultSeverity string `json:"default_severity"`
	// Since is the first Pyra release whose catalog lists the code. Codes that
	// existed before the catalog list 1.2.0.
	Since string `json:"since"`
	// Components are the packages, under internal/, that emit the code.
	Components []string `json:"components"`
	// Deterministic is true when the same inputs always produce the finding.
	Deterministic bool `json:"deterministic"`
}

var rules = []Rule{
	{Code: "requirement-ungrounded", DefaultSeverity: model.SeverityWarning, Since: "1.3.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "change-outside-plan", DefaultSeverity: model.SeverityError, Since: "1.3.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "plan-digest-mismatch", DefaultSeverity: model.SeverityError, Since: "1.3.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "plan-unavailable", DefaultSeverity: model.SeverityError, Since: "1.3.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "ambiguous-verb", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "bad_field_shape", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "broken_internal_link", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "bundle_unreadable", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "canon-governed-change", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "canon-ref-unsafe-entry", DefaultSeverity: model.SeverityError, Since: "1.3.0", Components: []string{"trusted"}, Deterministic: true},
	{Code: "change-risk", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "config-invalid-test-mapping", DefaultSeverity: model.SeverityError, Since: "1.3.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "duplicate-artifact-identifier", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "duplicate-req-id", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "duplicate-req-text", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "empty-problem", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "empty-req-text", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "frontmatter_bomb", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter"}, Deterministic: true},
	{Code: "frontmatter_duplicate_key", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter"}, Deterministic: true},
	{Code: "frontmatter_too_large", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter"}, Deterministic: true},
	{Code: "frontmatter_unknown_field", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter"}, Deterministic: true},
	{Code: "governed-symbol-unresolved", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changegate"}, Deterministic: true},
	{Code: "invalid-roadmap-horizon", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "invalid_id", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon"}, Deterministic: true},
	{Code: "invalid_index_structure", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "invalid_log_date", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "invalid_log_structure", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "malformed-req-id", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "malformed-ticket-reference", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "malformed_frontmatter", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter", "validate"}, Deterministic: true},
	{Code: "missing-problem", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "missing-requirements", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "missing-risks", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "missing-success-metrics", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "missing-title", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "missing_folder_index", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "missing_frontmatter", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon", "validate"}, Deterministic: true},
	{Code: "missing_summary", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "missing_type", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "multiple-titles", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "relationship-cycle", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-edge-unsupported", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-self-reference", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-target-ambiguous", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-target-not-found", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-target-superseded", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "relationship-target-type-mismatch", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/relate"}, Deterministic: true},
	{Code: "req-missing-id", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "requirement-ears-clause", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "requirement-non-ears", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "requirement-normative-keyword", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "requirement-not-singular", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "reserved_index_frontmatter", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "reserved_log_frontmatter", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "risk-governance", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "risk-insufficient-history", DefaultSeverity: model.SeverityWarning, Since: "1.3.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "risk-missing-cochanges", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "risk-missing-tests", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "risk-will-break", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"changerisk"}, Deterministic: true},
	{Code: "roadmap-no-advancement-link", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "scale_ceiling_exceed", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "scale_ceiling_warn", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "summary_too_long", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "too-many-requirements", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon/validate"}, Deterministic: true},
	{Code: "unresolved_id", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"canon"}, Deterministic: true},
	{Code: "unsafe_path", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"validate"}, Deterministic: true},
	{Code: "unsupported_schema_version", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"canon/frontmatter"}, Deterministic: true},
	{Code: "workspace-cycle", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"cli"}, Deterministic: true},
	{Code: "workspace-forbidden-edge", DefaultSeverity: model.SeverityError, Since: "1.2.0", Components: []string{"cli"}, Deterministic: true},
	{Code: "workspace-member-unavailable", DefaultSeverity: model.SeverityWarning, Since: "1.2.0", Components: []string{"cli"}, Deterministic: true},
}

// All returns every rule, sorted by code.
func All() []Rule {
	out := make([]Rule, len(rules))
	copy(out, rules)
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Lookup returns the rule for code.
func Lookup(code string) (Rule, bool) {
	for _, r := range rules {
		if r.Code == code {
			return r, true
		}
	}
	return Rule{}, false
}
