// Package codehealth scores every source file by running deterministic
// biomarker detectors over layers Pyra already owns (codeintel, gitint,
// codegraph, and Canon) and aggregating findings with an auditable Pyra-owned
// policy into three independently capped dimensions.
//
// It lives outside internal/canon/...; a boundary test prevents the authority
// path from depending on this advisory package.
package codehealth

import (
	"sort"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/store"
)

// FileContext is the per-file input a biomarker detector reads.
type FileContext struct {
	Path      string
	NLOC      int
	Metrics   codeintel.FileMetrics
	TopLevel  int // top-level definitions in the file (for god_file)
	Git       *gitint.FileHistory
	IsHotspot bool
	Governed  bool
	Coverage  *FileCoverage
}

// Inputs bundles the whole-run analysis inputs.
type Inputs struct {
	Ops      *codeintel.Ops
	History  *gitint.History
	Graph    *codegraph.Graph
	Store    *store.Store
	Roots    []string
	Root     string // store root, for reading source (clone detection)
	Coverage map[string]FileCoverage
	// detectors is the registered biomarker roster; nil uses DefaultDetectors().
	detectors []Detector
	// cloneFindings is precomputed once per run (clones are cross-file).
	cloneFindings map[string][]Finding
	// perfFindings is precomputed once per run (call chains cross files).
	perfFindings map[string][]Finding
	// ShowExpected keeps performance findings labelled `expected` in the
	// listing (`pyra health --all`); by default they are hidden and counted
	// (OKF-GZQ0FA2VP32F REQ-110).
	ShowExpected bool
	// Triage, when set, returns each finding's fingerprint and recorded
	// triage status ("false_positive", "acknowledged", "resolved", or "")
	// with its reason (OKF-GZQ0FA2VP32F Requirement 4). Findings that are
	// false_positive, or resolved on unchanged content, are not scored and are
	// hidden unless IncludeTriaged is set.
	Triage func(f Finding) (fingerprint, status, reason string)
	// IncludeTriaged shows hidden triaged findings with their status.
	IncludeTriaged bool
}

// Triage statuses a Triage function may report.
const (
	TriageFalsePositive = "false_positive"
	TriageAcknowledged  = "acknowledged"
	TriageResolved      = "resolved"
)

// Detector is one biomarker: it inspects a file context (and shared inputs) and
// returns any findings.
type Detector func(fc *FileContext, in *Inputs) []Finding

// FileHealth is a scored file.
type FileHealth struct {
	Path            string    `json:"path"`
	NLOC            int       `json:"nloc"`
	Defect          float64   `json:"defect"`
	Maintainability float64   `json:"maintainability"`
	Performance     float64   `json:"performance"`
	IsHotspot       bool      `json:"is_hotspot"`
	Findings        []Finding `json:"findings,omitempty"`
	TopMarker       string    `json:"top_marker,omitempty"`
	Suggestion      string    `json:"suggestion,omitempty"`
	// ExpectedHidden counts performance findings labelled `expected` that
	// the default listing omits (REQ-110).
	ExpectedHidden int `json:"expected_hidden,omitempty"`
	// TriagedHidden counts findings hidden by triage (REQ-402, REQ-405).
	TriagedHidden int `json:"triaged_hidden,omitempty"`
}

// Report is the whole-repo health result.
type Report struct {
	Files          []FileHealth `json:"files"`
	AverageHealth  float64      `json:"average_health"`
	HotspotHealth  float64      `json:"hotspot_health"`
	Worst          *FileHealth  `json:"worst,omitempty"`
	FileCount      int          `json:"file_count"`
	Contradictions []string     `json:"contradictory_decisions,omitempty"` // repo-level governance
	ExpectedHidden int          `json:"expected_hidden,omitempty"`
	TriagedHidden  int          `json:"triaged_hidden,omitempty"`
	// TriageWarning reports an unreadable triage file that was ignored.
	TriageWarning string `json:"triage_warning,omitempty"`
}

// Analyze builds a health report over the code roots. Deterministic and offline.
func Analyze(in Inputs) (Report, error) {
	if in.detectors == nil {
		in.detectors = DefaultDetectors()
	}
	contexts, err := buildContexts(&in)
	if err != nil {
		return Report{}, err
	}
	in.cloneFindings = detectClones(&in, contexts)
	in.perfFindings = detectPerformance(&in, contexts)

	var files []FileHealth
	for _, fc := range contexts {
		var findings []Finding
		for _, d := range in.detectors {
			findings = append(findings, d(fc, &in)...)
		}
		// Triage: false positives and still-resolved findings are not scored.
		var scored, hiddenTriaged []Finding
		for _, f := range findings {
			if in.Triage != nil {
				f.Fingerprint, f.Triage, f.TriageReason = in.Triage(f)
			}
			if f.Triage == TriageFalsePositive || f.Triage == TriageResolved {
				hiddenTriaged = append(hiddenTriaged, f)
				continue
			}
			scored = append(scored, f)
		}
		findings = scored
		scores, impact := ScoreFile(findings)
		for i := range findings {
			findings[i].Impact = impact[i]
		}
		sortFindings(findings)
		// The REQ-902 label (OKF-9YDTJPJ59W6X) ignores performance findings,
		// so it is byte-identical to its pre-performance form (REQ-206).
		top, suggestion := topMarker(nonPerformance(findings))
		fh := FileHealth{
			Path: fc.Path, NLOC: fc.NLOC,
			Defect: scores.Defect, Maintainability: scores.Maintainability, Performance: scores.Performance,
			IsHotspot: fc.IsHotspot, TopMarker: top, Suggestion: suggestion,
		}
		for _, f := range findings {
			if f.Actionability == "expected" && !in.ShowExpected {
				fh.ExpectedHidden++
				continue
			}
			fh.Findings = append(fh.Findings, f)
		}
		if in.IncludeTriaged {
			// Triaged findings are shown, but an `expected` one still
			// needs --all.
			sortFindings(hiddenTriaged)
			for _, f := range hiddenTriaged {
				if f.Actionability == "expected" && !in.ShowExpected {
					fh.ExpectedHidden++
					continue
				}
				fh.Findings = append(fh.Findings, f)
			}
		} else {
			fh.TriagedHidden = len(hiddenTriaged)
		}
		files = append(files, fh)
	}

	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Defect != files[j].Defect {
			return files[i].Defect < files[j].Defect
		}
		return files[i].Path < files[j].Path
	})

	rep := assemble(files)
	rep.Contradictions = detectContradictions(&in)
	for _, f := range rep.Files {
		rep.ExpectedHidden += f.ExpectedHidden
		rep.TriagedHidden += f.TriagedHidden
	}
	return rep, nil
}

// buildContexts enumerates files (via codeintel Map) and gathers each file's
// metrics, git history, hotspot flag, governance, and coverage.
func buildContexts(in *Inputs) ([]*FileContext, error) {
	seen := map[string]bool{}
	var order []string
	topLevel := map[string]int{}
	for _, root := range in.Roots {
		maps, err := in.Ops.Map(root, "", "", false)
		if err != nil {
			continue
		}
		for _, fm := range maps {
			if !seen[fm.File] {
				seen[fm.File] = true
				order = append(order, fm.File)
			}
			for _, e := range fm.Entries {
				if e.Parent == nil {
					topLevel[fm.File]++
				}
			}
		}
	}
	sort.Strings(order)

	hotspots := map[string]bool{}
	governed := governedFiles(in, order)
	if in.History != nil {
		for _, h := range in.History.Hotspots() {
			hotspots[h.Path] = true
		}
	}

	var out []*FileContext
	for _, path := range order {
		fc := &FileContext{Path: path, TopLevel: topLevel[path], IsHotspot: hotspots[path]}
		if fm, err := in.Ops.Metrics(path); err == nil {
			fc.Metrics = fm
		}
		fc.NLOC = fileNLOC(fc.Metrics)
		if in.History != nil {
			fc.Git = in.History.File(path)
		}
		if in.Coverage != nil {
			if cov, ok := in.Coverage[path]; ok {
				c := cov
				fc.Coverage = &c
			}
		}
		fc.Governed = governed[path]
		out = append(out, fc)
	}
	return out, nil
}

// fileNLOC approximates a file's size as the sum of its function NLOCs (min 1),
// used only for KPI weighting.
func fileNLOC(fm codeintel.FileMetrics) int {
	n := 0
	for _, f := range fm.Funcs {
		n += f.NLOC
	}
	if n < 1 {
		n = 1
	}
	return n
}

// assemble computes the KPIs from scored files.
func assemble(files []FileHealth) Report {
	r := Report{Files: files, FileCount: len(files)}
	if len(files) == 0 {
		r.AverageHealth, r.HotspotHealth = 10.0, 10.0
		return r
	}
	r.AverageHealth = nlocWeighted(files, func(f FileHealth) bool { return true })
	r.HotspotHealth = nlocWeighted(files, func(f FileHealth) bool { return f.IsHotspot })
	// Callers pass files already sorted by Defect ascending, so files[0] is the
	// worst performer.
	w := files[0]
	r.Worst = &w
	return r
}

func nlocWeighted(files []FileHealth, include func(FileHealth) bool) float64 {
	var sum, wsum float64
	for _, f := range files {
		if !include(f) {
			continue
		}
		w := float64(f.NLOC)
		if w < 1 {
			w = 1
		}
		sum += f.Defect * w
		wsum += w
	}
	if wsum == 0 {
		return 10.0
	}
	return round2(sum / wsum)
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Impact != fs[j].Impact {
			return fs[i].Impact > fs[j].Impact
		}
		if fs[i].Biomarker != fs[j].Biomarker {
			return fs[i].Biomarker < fs[j].Biomarker
		}
		return fs[i].LineStart < fs[j].LineStart
	})
}
