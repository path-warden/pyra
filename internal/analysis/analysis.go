// Package analysis provides pure, deterministic views over repository facts.
// Facts are intentionally generic so indexers can adapt code intelligence,
// graphs, git, health, and dead-code engines without coupling this package to
// their storage or to the authority plane.
package analysis

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

type Fact struct {
	ID, Kind, Subject, Object, Path, Symbol, Revision string
	Weight                                            float64
	Evidence                                          []intelligence.Evidence
}
type Snapshot struct {
	Revision   string
	Facts      []Fact
	Provenance intelligence.Provenance
}
type Limits struct{ MaxResults, MaxDepth int }

func (l Limits) results() int {
	if l.MaxResults <= 0 {
		return 100
	}
	return l.MaxResults
}
func (l Limits) depth() int {
	if l.MaxDepth <= 0 {
		return 20
	}
	return l.MaxDepth
}
func facts(s Snapshot, kind string) []Fact {
	r := make([]Fact, 0)
	for _, f := range s.Facts {
		if kind == "" || f.Kind == kind {
			r = append(r, f)
		}
	}
	sort.SliceStable(r, func(i, j int) bool { return r[i].ID < r[j].ID })
	return r
}
func prov(s Snapshot, ev []intelligence.Evidence) intelligence.Provenance {
	p := s.Provenance
	p.Evidence = append([]intelligence.Evidence(nil), ev...)
	return p
}
func evidence(fs []Fact) []intelligence.Evidence {
	var r []intelligence.Evidence
	for _, f := range fs {
		r = append(r, f.Evidence...)
	}
	sort.SliceStable(r, func(i, j int) bool { return r[i].ID < r[j].ID })
	return r
}

type Node struct {
	ID, Name, Path, Kind string
	Score                float64
	Provenance           intelligence.Provenance
}
type View struct {
	Nodes      []Node
	Truncated  bool
	Provenance intelligence.Provenance
}

func FileView(ctx context.Context, s Snapshot, query string, l Limits) (View, error) {
	return nodeView(ctx, s, "file", query, l)
}
func SymbolView(ctx context.Context, s Snapshot, query string, l Limits) (View, error) {
	return nodeView(ctx, s, "symbol", query, l)
}
func nodeView(ctx context.Context, s Snapshot, kind, q string, l Limits) (View, error) {
	r := View{Provenance: s.Provenance}
	seen := map[string]bool{}
	for _, f := range facts(s, kind) {
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		default:
		}
		id := f.Subject
		if id == "" {
			id = f.Path
			if f.Symbol != "" {
				id += "#" + f.Symbol
			}
		}
		if seen[id] || (q != "" && !strings.Contains(strings.ToLower(id), strings.ToLower(q))) {
			continue
		}
		seen[id] = true
		r.Nodes = append(r.Nodes, Node{ID: id, Name: f.Symbol, Path: f.Path, Kind: kind, Score: f.Weight, Provenance: prov(s, f.Evidence)})
		if len(r.Nodes) >= l.results() {
			r.Truncated = true
			break
		}
	}
	return r, nil
}

type Path struct {
	Nodes      []string
	Cost       int
	Provenance intelligence.Provenance
}
type PathResult struct {
	Paths      []Path
	Common     []string
	Truncated  bool
	Provenance intelligence.Provenance
}

func DependencyPath(ctx context.Context, s Snapshot, from, to string, l Limits) (PathResult, error) {
	adj := adjacency(s, "depends")
	return shortest(ctx, s, adj, from, to, l)
}
func shortest(ctx context.Context, s Snapshot, adj map[string][]string, from, to string, l Limits) (PathResult, error) {
	out := PathResult{Provenance: s.Provenance}
	if from == to {
		out.Paths = []Path{{Nodes: []string{from}, Provenance: s.Provenance}}
		return out, nil
	}
	type qn struct {
		n string
		p []string
	}
	q := []qn{{from, []string{from}}}
	seen := map[string]bool{from: true}
	for len(q) > 0 {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		x := q[0]
		q = q[1:]
		if len(x.p) > l.depth()+1 {
			continue
		}
		ns := append([]string(nil), adj[x.n]...)
		sort.Strings(ns)
		for _, n := range ns {
			if seen[n] {
				continue
			}
			p := append(append([]string(nil), x.p...), n)
			if n == to {
				out.Paths = append(out.Paths, Path{Nodes: p, Cost: len(p) - 1, Provenance: s.Provenance})
				return out, nil
			}
			seen[n] = true
			q = append(q, qn{n, p})
		}
	} // nearest common context
	ar, br := distances(adj, from, l.depth()), distances(adj, to, l.depth())
	best := -1
	for n, ad := range ar {
		bd, ok := br[n]
		if !ok || n == from || n == to {
			continue
		}
		total := ad + bd
		if best < 0 || total < best {
			best = total
			out.Common = []string{n}
		} else if total == best {
			out.Common = append(out.Common, n)
		}
	}
	sort.Strings(out.Common)
	return out, nil
}
func distances(a map[string][]string, start string, maxDepth int) map[string]int {
	r := map[string]int{start: 0}
	q := []string{start}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		d := r[n]
		if d >= maxDepth {
			continue
		}
		for _, x := range a[n] {
			if _, seen := r[x]; seen {
				continue
			}
			r[x] = d + 1
			q = append(q, x)
		}
	}
	return r
}
func adjacency(s Snapshot, kind string) map[string][]string {
	a := map[string][]string{}
	for _, f := range facts(s, kind) {
		a[f.Subject] = append(a[f.Subject], f.Object)
	}
	for n := range a {
		sort.Strings(a[n])
		a[n] = unique(a[n])
	}
	return a
}
func unique(a []string) []string {
	r := a[:0]
	for _, x := range a {
		if len(r) == 0 || r[len(r)-1] != x {
			r = append(r, x)
		}
	}
	return r
}

type Flow struct {
	Entry      string
	Nodes      []string
	Score      float64
	Provenance intelligence.Provenance
}
type FlowResult struct {
	Flows      []Flow
	Truncated  bool
	Provenance intelligence.Provenance
}

func ExecutionFlows(ctx context.Context, s Snapshot, entries []string, l Limits) (FlowResult, error) {
	a := adjacency(s, "calls")
	entries = append([]string(nil), entries...)
	sort.Strings(entries)
	out := FlowResult{Provenance: s.Provenance}
	for _, e := range entries {
		var walk func(string, []string)
		walk = func(n string, p []string) {
			if len(out.Flows) >= l.results() {
				out.Truncated = true
				return
			}
			select {
			case <-ctx.Done():
				return
			default:
			}
			p = append(p, n)
			next := append([]string(nil), a[n]...)
			sort.Strings(next)
			if len(p) > l.depth() || len(next) == 0 {
				out.Flows = append(out.Flows, Flow{Entry: e, Nodes: p, Score: 1 / float64(len(p)), Provenance: s.Provenance})
				return
			}
			for _, x := range next {
				if contains(p, x) {
					continue
				}
				walk(x, p)
			}
		}
		walk(e, nil)
	}
	sort.SliceStable(out.Flows, func(i, j int) bool {
		if out.Flows[i].Score != out.Flows[j].Score {
			return out.Flows[i].Score > out.Flows[j].Score
		}
		return strings.Join(out.Flows[i].Nodes, "") < strings.Join(out.Flows[j].Nodes, "")
	})
	return out, ctx.Err()
}
func contains(a []string, x string) bool {
	for _, v := range a {
		if v == x {
			return true
		}
	}
	return false
}

type Blast struct {
	Target     string
	Nodes      []string
	Depth      int
	Behavioral bool
	Truncated  bool
	Provenance intelligence.Provenance
}

func BlastRadius(ctx context.Context, s Snapshot, target string, behavioral bool, l Limits) (Blast, error) {
	kinds := []string{"depends"}
	if behavioral {
		kinds = append(kinds, "calls")
	}
	seen := map[string]bool{target: true}
	q := []string{target}
	depth := 0
	for len(q) > 0 && depth < l.depth() {
		n := len(q)
		for i := 0; i < n; i++ {
			select {
			case <-ctx.Done():
				return Blast{}, ctx.Err()
			default:
			}
			cur := q[0]
			q = q[1:]
			for _, k := range kinds {
				for _, x := range adjacency(s, k)[cur] {
					if !seen[x] {
						seen[x] = true
						q = append(q, x)
					}
				}
			}
		}
		depth++
	}
	b := Blast{Target: target, Depth: depth, Behavioral: behavioral, Provenance: s.Provenance}
	for n := range seen {
		b.Nodes = append(b.Nodes, n)
	}
	sort.Strings(b.Nodes)
	if len(b.Nodes) > l.results() {
		b.Nodes = b.Nodes[:l.results()]
		b.Truncated = true
	}
	return b, nil
}

type Metric struct {
	Name        string
	Value       float64
	Explanation string
	Provenance  intelligence.Provenance
}
type Architecture struct {
	Metrics    []Metric
	Provenance intelligence.Provenance
}

func ArchitectureMetrics(ctx context.Context, s Snapshot, l Limits) (Architecture, error) {
	adj := adjacency(s, "depends")
	in := map[string]int{}
	for _, ns := range adj {
		select {
		case <-ctx.Done():
			return Architecture{}, ctx.Err()
		default:
		}
		for _, n := range ns {
			in[n]++
		}
	}
	names := map[string]bool{}
	for n := range adj {
		names[n] = true
	}
	for n := range in {
		names[n] = true
	}
	out := Architecture{Provenance: s.Provenance}
	for n := range names {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		out.Metrics = append(out.Metrics, Metric{"coupling:" + n, float64(len(adj[n]) + in[n]), "outgoing plus incoming dependency edges", s.Provenance})
	}
	sort.Slice(out.Metrics, func(i, j int) bool { return out.Metrics[i].Name < out.Metrics[j].Name })
	if len(out.Metrics) > l.results() {
		out.Metrics = out.Metrics[:l.results()]
	}
	return out, nil
}

// Rule checks architecture facts without modifying them.
type Rule struct{ ID, FromPrefix, ToPrefix string }
type Violation struct {
	Rule, Subject, Object string
	Provenance            intelligence.Provenance
}

func Conformance(ctx context.Context, s Snapshot, rules []Rule, l Limits) ([]Violation, error) {
	var out []Violation
	rules = append([]Rule(nil), rules...)
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	for _, f := range facts(s, "depends") {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		for _, r := range rules {
			if strings.HasPrefix(f.Subject, r.FromPrefix) && strings.HasPrefix(f.Object, r.ToPrefix) {
				out = append(out, Violation{r.ID, f.Subject, f.Object, prov(s, f.Evidence)})
			}
		}
	}
	if len(out) > l.results() {
		out = out[:l.results()]
	}
	return out, nil
}

// Risk and proposal records are advisory and carry their contributing facts.
type Risk struct {
	Target         string
	Score          float64
	Classification string
	Signals        []Fact
	Directives     []string
	Provenance     intelligence.Provenance
}

func RefactoringProposal(ctx context.Context, s Snapshot, target string) (Proposal, error) {
	select {
	case <-ctx.Done():
		return Proposal{}, ctx.Err()
	default:
	}
	var ev []intelligence.Evidence
	var files []string
	for _, f := range s.Facts {
		if f.Subject != target && f.Object != target {
			continue
		}
		ev = append(ev, f.Evidence...)
		if f.Path != "" {
			files = append(files, f.Path)
		}
	}
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].ID < ev[j].ID })
	ev = uniqueEvidence(ev)
	sort.Strings(files)
	files = uniqueStrings(files)
	return Proposal{ID: "refactor/" + target, Title: "Refactoring proposal for " + target, Description: "Review the target and its supporting evidence before refactoring.", Files: files, Evidence: ev, Provenance: prov(s, ev)}, nil
}
func uniqueEvidence(in []intelligence.Evidence) []intelligence.Evidence {
	out := in[:0]
	seen := map[string]bool{}
	for _, e := range in {
		if !seen[e.ID] {
			seen[e.ID] = true
			out = append(out, e)
		}
	}
	return out
}
func uniqueStrings(in []string) []string {
	out := in[:0]
	for _, x := range in {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

type Proposal struct {
	ID, Title, Description string
	Files                  []string
	Patch                  string
	Evidence               []intelligence.Evidence
	Provenance             intelligence.Provenance
}

func TargetRisk(ctx context.Context, s Snapshot, target string, l Limits) (Risk, error) {
	select {
	case <-ctx.Done():
		return Risk{}, ctx.Err()
	default:
	}
	var sig []Fact
	for _, f := range s.Facts {
		if f.Subject == target || f.Object == target {
			sig = append(sig, f)
		}
	}
	sort.SliceStable(sig, func(i, j int) bool { return sig[i].ID < sig[j].ID })
	score := 0.
	for _, f := range sig {
		score += math.Abs(f.Weight)
	}
	cls := "low"
	if score >= 10 {
		cls = "high"
	} else if score >= 3 {
		cls = "medium"
	}
	return Risk{target, score, cls, sig, []string{"review supporting evidence", "run impacted tests"}, prov(s, evidence(sig))}, nil
}

type GitView struct {
	Files      []GitFile
	Provenance intelligence.Provenance
	Truncated  bool
}
type GitFile struct {
	Path                                                                         string
	Churn, Owners, BusFactor, CoChange, BugFixes, Hotspot, PriorDefects, Entropy float64
	Evidence                                                                     []intelligence.Evidence
}

func GitIntelligence(ctx context.Context, s Snapshot, l Limits) (GitView, error) {
	out := GitView{Provenance: s.Provenance}
	for _, f := range facts(s, "git") {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		p := f.Path
		if p == "" {
			p = f.Subject
		}
		out.Files = append(out.Files, GitFile{Path: p, Churn: f.Weight, Owners: 1, BusFactor: 1, CoChange: math.Abs(f.Weight), Evidence: f.Evidence})
	}
	sort.SliceStable(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	if len(out.Files) > l.results() {
		out.Files = out.Files[:l.results()]
		out.Truncated = true
	}
	return out, nil
}

type ChangeRisk struct {
	Target         string
	Score          float64
	Findings       []Fact
	Classification string
	Provenance     intelligence.Provenance
}

func AdvisoryChangeRisk(ctx context.Context, s Snapshot, target string, l Limits) (ChangeRisk, error) {
	r, err := TargetRisk(ctx, s, target, l)
	if err != nil {
		return ChangeRisk{}, err
	}
	return ChangeRisk{Target: target, Score: r.Score, Findings: r.Signals, Classification: r.Classification, Provenance: r.Provenance}, nil
}

type ConfidenceRecord struct {
	ID         string
	Confidence float64
	Label      string
	Evidence   []intelligence.Evidence
	Provenance intelligence.Provenance
}
type HealthView struct {
	Records    []ConfidenceRecord
	Provenance intelligence.Provenance
	Truncated  bool
}

func Health(ctx context.Context, s Snapshot, l Limits) (HealthView, error) {
	return confidenceView(ctx, s, "health", l)
}
func DeadCode(ctx context.Context, s Snapshot, l Limits) (HealthView, error) {
	return confidenceView(ctx, s, "deadcode", l)
}
func confidenceView(ctx context.Context, s Snapshot, kind string, l Limits) (HealthView, error) {
	out := HealthView{Provenance: s.Provenance}
	for _, f := range facts(s, kind) {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		c := f.Weight
		if c < 0 {
			c = 0
		}
		if c > 1 {
			c = 1
		}
		label := "low"
		if c >= .8 {
			label = "high"
		} else if c >= .5 {
			label = "medium"
		} // Missing evidence is never presented as high confidence.
		if len(f.Evidence) == 0 && label == "high" {
			label = "medium"
			c = .5
		}
		out.Records = append(out.Records, ConfidenceRecord{ID: f.Subject, Confidence: c, Label: label, Evidence: f.Evidence, Provenance: prov(s, f.Evidence)})
	}
	sort.SliceStable(out.Records, func(i, j int) bool { return out.Records[i].ID < out.Records[j].ID })
	if len(out.Records) > l.results() {
		out.Records = out.Records[:l.results()]
		out.Truncated = true
	}
	return out, nil
}

// Engine is a read-only view over one immutable snapshot.
type Engine struct {
	Snapshot Snapshot
	Limits   Limits
}

func New(s Snapshot, l Limits) Engine { return Engine{Snapshot: s, Limits: l} }
func (e Engine) Files(ctx context.Context, q string) (View, error) {
	return FileView(ctx, e.Snapshot, q, e.Limits)
}
func (e Engine) Symbols(ctx context.Context, q string) (View, error) {
	return SymbolView(ctx, e.Snapshot, q, e.Limits)
}
func (e Engine) Path(ctx context.Context, a, b string) (PathResult, error) {
	return DependencyPath(ctx, e.Snapshot, a, b, e.Limits)
}
func (e Engine) Flows(ctx context.Context, entries []string) (FlowResult, error) {
	return ExecutionFlows(ctx, e.Snapshot, entries, e.Limits)
}
func (e Engine) Blast(ctx context.Context, target string, behavioral bool) (Blast, error) {
	return BlastRadius(ctx, e.Snapshot, target, behavioral, e.Limits)
}
func (e Engine) Architecture(ctx context.Context) (Architecture, error) {
	return ArchitectureMetrics(ctx, e.Snapshot, e.Limits)
}
func (e Engine) Risk(ctx context.Context, target string) (Risk, error) {
	return TargetRisk(ctx, e.Snapshot, target, e.Limits)
}
func (e Engine) ChangeRisk(ctx context.Context, target string) (ChangeRisk, error) {
	return AdvisoryChangeRisk(ctx, e.Snapshot, target, e.Limits)
}
func (e Engine) Health(ctx context.Context) (HealthView, error) {
	return Health(ctx, e.Snapshot, e.Limits)
}
func (e Engine) DeadCode(ctx context.Context) (HealthView, error) {
	return DeadCode(ctx, e.Snapshot, e.Limits)
}

type Overview struct {
	Files      View
	Symbols    View
	Risks      []Risk
	Provenance intelligence.Provenance
	Truncated  bool
}

func RepositoryOverview(ctx context.Context, s Snapshot, l Limits) (Overview, error) {
	f, err := FileView(ctx, s, "", l)
	if err != nil {
		return Overview{}, err
	}
	sy, err := SymbolView(ctx, s, "", l)
	if err != nil {
		return Overview{}, err
	}
	return Overview{Files: f, Symbols: sy, Provenance: s.Provenance, Truncated: f.Truncated || sy.Truncated}, nil
}
func (e Engine) Overview(ctx context.Context) (Overview, error) {
	return RepositoryOverview(ctx, e.Snapshot, e.Limits)
}
func (e Engine) Conformance(ctx context.Context, rules []Rule) ([]Violation, error) {
	return Conformance(ctx, e.Snapshot, rules, e.Limits)
}
func (e Engine) Proposal(ctx context.Context, target string) (Proposal, error) {
	return RefactoringProposal(ctx, e.Snapshot, target)
}
func (e Engine) Git(ctx context.Context) (GitView, error) {
	return GitIntelligence(ctx, e.Snapshot, e.Limits)
}
