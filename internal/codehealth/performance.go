package codehealth

import (
	"fmt"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/perf"
)

// performanceDetectors report the loop-scoped performance markers
// (OKF-GZQ0FA2VP32F Requirement 1), precomputed once per run because call
// chains cross files.
func performanceDetectors() []Detector {
	return []Detector{func(fc *FileContext, in *Inputs) []Finding { return in.perfFindings[fc.Path] }}
}

// detectPerformance runs internal/perf over every file and adapts its
// findings. Without Ops there is nothing to parse; without a graph only
// direct findings are reported.
func detectPerformance(in *Inputs, contexts []*FileContext) map[string][]Finding {
	if in.Ops == nil {
		return nil
	}
	files := make([]string, 0, len(contexts))
	for _, fc := range contexts {
		if fc.Metrics.Supported {
			files = append(files, fc.Path)
		}
	}
	a := perf.New(in.Ops, in.Graph)
	a.Prepare(files)
	out := map[string][]Finding{}
	for _, path := range files {
		for _, pf := range a.File(path) {
			out[path] = append(out[path], adaptPerf(pf))
		}
	}
	return out
}

func adaptPerf(pf perf.Finding) Finding {
	f := Finding{
		Biomarker: pf.Marker, Severity: perfSeverity(pf), File: pf.File, Function: pf.Function,
		LineStart: pf.Line, LineEnd: pf.Line, Chain: pf.Chain,
		Actionability: pf.Actionability, Magnitude: pf.Magnitude, Remediation: pf.Remediation,
	}
	if pf.Actionability == perf.Expected {
		zero := 0.0
		f.Deduction = &zero // expected repetition is reported, never scored
	}
	switch {
	case len(pf.Chain) > 0:
		var names []string
		for _, id := range pf.Chain {
			if _, name, _, ok := codeintel.ParseID(id); ok {
				names = append(names, name)
			} else {
				names = append(names, id)
			}
		}
		f.Details = fmt.Sprintf("loop at line %d calls %s, which runs %s", pf.LoopLine, strings.Join(names, " → "), pf.SinkCallee)
	case pf.Marker == perf.MarkerStringConcat:
		f.Details = fmt.Sprintf("string accumulated with += in the loop at line %d", pf.LoopLine)
	case pf.Marker == perf.MarkerSequentialAwt:
		f.Details = fmt.Sprintf("await inside the loop at line %d runs the calls one after another", pf.LoopLine)
	default:
		f.Details = fmt.Sprintf("%s inside the loop at line %d", pf.Callee, pf.LoopLine)
	}
	return f
}

// perfSeverity grades a finding by actionability and magnitude.
func perfSeverity(pf perf.Finding) string {
	switch {
	case pf.Actionability == perf.Expected:
		return "low"
	case pf.Actionability == perf.Actionable && pf.Magnitude == perf.GrowsWithData:
		return "high"
	case pf.Actionability == perf.Actionable, pf.Magnitude == perf.GrowsWithData:
		return "medium"
	}
	return "low"
}

// nonPerformance drops performance-only findings.
func nonPerformance(fs []Finding) []Finding {
	out := make([]Finding, 0, len(fs))
	for _, f := range fs {
		if !isPerformance(f.Biomarker) {
			out = append(out, f)
		}
	}
	return out
}

// isPerformance reports a performance marker.
func isPerformance(biomarker string) bool {
	_, ok := perfCategory[biomarker]
	return ok
}
