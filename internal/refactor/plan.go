// Package refactor turns code-health signals into ranked, structured
// refactoring plans (OKF-GZQ0FA2VP32F Requirement 2) — Extract Class, Extract
// Helper, Split File, Break Cycle, and Move Method — and produces verified
// patches only for mechanical edits (Requirement 3). Plans are advisory: they
// never edit the working tree, and the REQ-902 label of OKF-9YDTJPJ59W6X is
// unchanged (conflict resolution C1).
package refactor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitint"
)

// Plan types (REQ-201).
const (
	TypeExtractClass  = "Extract Class"
	TypeExtractHelper = "Extract Helper"
	TypeSplitFile     = "Split File"
	TypeBreakCycle    = "Break Cycle"
	TypeMoveMethod    = "Move Method"
)

// Span is a 1-based, inclusive line range.
type Span struct {
	File  string `json:"file"`
	Start int    `json:"start_line"`
	End   int    `json:"end_line"`
}

// Step is one change a plan makes: what it moves or cuts (REQ-202).
type Step struct {
	Action  string      `json:"action"`
	Target  string      `json:"target,omitempty"`
	Symbols []string    `json:"symbols,omitempty"`
	Fields  []string    `json:"fields,omitempty"`
	Spans   []Span      `json:"spans,omitempty"`
	Edges   [][2]string `json:"edges,omitempty"`
}

// Blast is who a plan affects beyond its file (REQ-203).
type Blast struct {
	ExternalCallers []string `json:"external_callers"`
	CoChange        []string `json:"co_change"`
}

// Plan is one ranked refactoring plan.
type Plan struct {
	ID             string  `json:"id"`
	Type           string  `json:"type"`
	File           string  `json:"file"`
	Summary        string  `json:"summary"`
	Steps          []Step  `json:"steps"`
	Blast          Blast   `json:"blast_radius"`
	EffortLines    int     `json:"effort_lines"`
	Benefit        float64 `json:"benefit"`
	Rank           float64 `json:"rank"`
	PatchAvailable bool    `json:"patch_available"`
	PatchReason    string  `json:"patch_reason,omitempty"`
	CutSearch      string  `json:"cut_search,omitempty"`
	// Resolves lists the health markers the plan addresses.
	Resolves []string `json:"resolves,omitempty"`

	// targets are the symbol IDs whose centrality weights the rank.
	targets []string
	// dup records the mechanical Extract Helper edit (duplicate functions).
	dup *duplicate
}

// Inputs are the analysis inputs shared with code health.
type Inputs struct {
	Root    string
	Ops     *codeintel.Ops
	Graph   *codegraph.Graph
	History *gitint.History
}

// Nominal benefit of a plan that resolves no roster marker (Move Method,
// Break Cycle, same-file clones): a low-severity deduction.
const nominalBenefit = 0.25

// maxCycleNodes bounds the Break Cycle cut search (the Risks section).
const maxCycleNodes = 12

// maxExternalCallers bounds the blast-radius caller list.
const maxExternalCallers = 50

// maxCoChange bounds the co-change partner list.
const maxCoChange = 10

// Plans returns the ranked plans for a health report (REQ-201–REQ-204).
// Rank = Benefit × (1 + PageRank of the target) / max(Effort, 1); ties are
// broken by ID. Output is deterministic.
func Plans(rep codehealth.Report, in Inputs) []Plan {
	var plans []Plan
	plans = append(plans, extractClassPlans(rep, in)...)
	plans = append(plans, extractHelperPlans(rep, in)...)
	plans = append(plans, splitFilePlans(rep, in)...)
	plans = append(plans, breakCyclePlans(in)...)
	plans = append(plans, moveMethodPlans(in)...)

	pr := map[string]float64{}
	if in.Graph != nil {
		for _, c := range in.Graph.PageRank() {
			pr[c.ID] = c.Score
		}
	}
	for i := range plans {
		p := &plans[i]
		p.ID = planID(p)
		p.Blast = blastRadius(p, in)
		top := 0.0
		for _, id := range p.targets {
			top = max(top, pr[id])
		}
		p.Rank = round4(p.Benefit * (1 + top) / float64(max(p.EffortLines, 1)))
		p.Benefit = round4(p.Benefit)
		if p.dup != nil {
			p.PatchAvailable, p.PatchReason = p.dup.patchable()
		} else {
			p.PatchReason = "no deterministic mechanical edit for a " + p.Type + " plan"
		}
	}
	sort.SliceStable(plans, func(i, j int) bool {
		if plans[i].Rank != plans[j].Rank {
			return plans[i].Rank > plans[j].Rank
		}
		return plans[i].ID < plans[j].ID
	})
	return plans
}

// planID is sha256(type|file|sorted moved ids)[:12].
func planID(p *Plan) string {
	var moved []string
	for _, s := range p.Steps {
		moved = append(moved, s.Symbols...)
		moved = append(moved, s.Fields...)
		for _, sp := range s.Spans {
			moved = append(moved, fmt.Sprintf("%s:%d-%d", sp.File, sp.Start, sp.End))
		}
		for _, e := range s.Edges {
			moved = append(moved, e[0]+">"+e[1])
		}
	}
	sort.Strings(moved)
	sum := sha256.Sum256([]byte(p.Type + "|" + p.File + "|" + strings.Join(moved, ",")))
	return hex.EncodeToString(sum[:])[:12]
}

// blastRadius lists callers of the moved symbols outside the plan's file and
// the file's co-change partners (REQ-203).
func blastRadius(p *Plan, in Inputs) Blast {
	b := Blast{ExternalCallers: []string{}, CoChange: []string{}}
	if in.Graph != nil {
		seen := map[string]bool{}
		for _, id := range p.targets {
			for _, caller := range in.Graph.In[id] {
				n := in.Graph.Symbols[caller]
				if n == nil || n.File == p.File || seen[caller] {
					continue
				}
				seen[caller] = true
				b.ExternalCallers = append(b.ExternalCallers, caller)
			}
		}
		sort.Strings(b.ExternalCallers)
		if len(b.ExternalCallers) > maxExternalCallers {
			b.ExternalCallers = b.ExternalCallers[:maxExternalCallers]
		}
	}
	if in.History != nil {
		for _, partner := range in.History.CoChangePartners(p.File) {
			if len(b.CoChange) == maxCoChange {
				break
			}
			b.CoChange = append(b.CoChange, partner.Path)
		}
	}
	return b
}

// benefitOf sums the deductions of the file's findings with these markers
// (restricted to function when non-empty).
func benefitOf(rep codehealth.Report, file, function string, markers ...string) (float64, []string) {
	want := map[string]bool{}
	for _, m := range markers {
		want[m] = true
	}
	total := 0.0
	var hit []string
	for _, f := range rep.Files {
		if f.Path != file {
			continue
		}
		for _, fd := range f.Findings {
			if !want[fd.Biomarker] || (function != "" && fd.Function != function) {
				continue
			}
			total += codehealth.SeverityDeduction(fd.Severity)
			hit = append(hit, fd.Biomarker)
		}
	}
	sort.Strings(hit)
	return total, dedupe(hit)
}

func dedupe(xs []string) []string {
	var out []string
	for i, x := range xs {
		if i == 0 || x != xs[i-1] {
			out = append(out, x)
		}
	}
	return out
}

func round4(f float64) float64 { return float64(int64(f*10000+0.5)) / 10000 }

// fileSymbols returns the graph symbols of a file.
func fileSymbols(g *codegraph.Graph, file string) []*codegraph.SymbolNode {
	if g == nil {
		return nil
	}
	var out []*codegraph.SymbolNode
	for _, id := range g.Files[file] {
		if n := g.Symbols[id]; n != nil {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func filesWithMarker(rep codehealth.Report, marker string) []codehealth.Finding {
	var out []codehealth.Finding
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Biomarker == marker {
				out = append(out, fd)
			}
		}
	}
	return out
}
