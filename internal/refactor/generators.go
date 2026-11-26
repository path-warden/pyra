package refactor

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/codeintel"
)

// ---- Extract Class: LCOM4 components of a god_class / low_cohesion class ----

func extractClassPlans(rep codehealth.Report, in Inputs) []Plan {
	if in.Ops == nil {
		return nil
	}
	type key struct{ file, class string }
	seen := map[key]bool{}
	var plans []Plan
	for _, marker := range []string{"god_class", "low_cohesion"} {
		for _, fd := range filesWithMarker(rep, marker) {
			k := key{fd.File, fd.Function}
			if fd.Function == "" || seen[k] {
				continue
			}
			seen[k] = true
			fm, err := in.Ops.Metrics(fd.File)
			if err != nil {
				continue
			}
			var methods []codeintel.FuncMetrics
			for _, f := range fm.Funcs {
				if f.Class == fd.Function {
					methods = append(methods, f)
				}
			}
			comps := components(methods)
			if len(comps) < 2 {
				continue
			}
			p := Plan{Type: TypeExtractClass, File: fd.File}
			p.Benefit, p.Resolves = benefitOf(rep, fd.File, fd.Function, "god_class", "low_cohesion")
			for ci, comp := range comps[1:] {
				step := Step{Action: "move_to_new_class", Target: fmt.Sprintf("%s part %d", fd.Function, ci+2)}
				fields := map[string]bool{}
				for _, m := range comp {
					step.Symbols = append(step.Symbols, fd.Function+"."+m.Name)
					p.EffortLines += m.EndLine - m.StartLine + 1
					for _, f := range m.FieldAccess {
						fields[f] = true
					}
					p.targets = append(p.targets, graphIDs(in.Graph, fd.File, m.Name, m.StartLine, m.EndLine)...)
				}
				step.Fields = sortedKeys(fields)
				p.Steps = append(p.Steps, step)
			}
			p.Summary = fmt.Sprintf("Split class %s: its methods form %d groups that share no fields; move %d group(s) into new classes", fd.Function, len(comps), len(comps)-1)
			plans = append(plans, p)
		}
	}
	return plans
}

// components groups methods that share a field (LCOM4), largest first.
func components(methods []codeintel.FuncMetrics) [][]codeintel.FuncMetrics {
	parent := make([]int, len(methods))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	owner := map[string]int{}
	for i, m := range methods {
		for _, f := range m.FieldAccess {
			if j, ok := owner[f]; ok {
				parent[find(i)] = find(j)
			} else {
				owner[f] = i
			}
		}
	}
	groups := map[int][]codeintel.FuncMetrics{}
	for i, m := range methods {
		groups[find(i)] = append(groups[find(i)], m)
	}
	var out [][]codeintel.FuncMetrics
	for _, g := range groups {
		sort.Slice(g, func(i, j int) bool { return g[i].Name < g[j].Name })
		out = append(out, g)
	}
	nloc := func(g []codeintel.FuncMetrics) int {
		n := 0
		for _, m := range g {
			n += m.NLOC
		}
		return n
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := nloc(out[i]), nloc(out[j]); a != b {
			return a > b
		}
		return out[i][0].Name < out[j][0].Name
	})
	return out
}

// ---- Extract Helper: clone pairs, and identical functions in one file ----

func extractHelperPlans(rep codehealth.Report, in Inputs) []Plan {
	if in.Ops == nil || in.Root == "" {
		return nil
	}
	var files []string
	for _, f := range rep.Files {
		files = append(files, f.Path)
	}
	sort.Strings(files)
	var plans []Plan
	var covered []Span
	for _, d := range duplicateFunctions(in, files) {
		p := Plan{Type: TypeExtractHelper, File: d.file, dup: d}
		step := Step{Action: "delegate_to_helper", Target: d.first.name, Spans: []Span{d.first.span}}
		for _, x := range d.dups {
			step.Symbols = append(step.Symbols, x.name)
			step.Spans = append(step.Spans, x.span)
			p.EffortLines += x.span.End - x.span.Start + 1
			p.targets = append(p.targets, graphIDs(in.Graph, d.file, x.name, x.span.Start, x.span.End)...)
		}
		p.Steps = []Step{step}
		p.Benefit, p.Resolves = benefitOf(rep, d.file, "", "dry_violation")
		if p.Benefit == 0 {
			p.Benefit = nominalBenefit
		}
		p.Summary = fmt.Sprintf("%s duplicate%s the body of %s; make %s delegate to it", strings.Join(step.Symbols, ", "), plural(len(step.Symbols), "s", ""), d.first.name, pronoun(len(step.Symbols)))
		covered = append(covered, step.Spans...)
		plans = append(plans, p)
	}
	type filePair struct{ a, b string }
	grouped := map[filePair][]codehealth.ClonePair{}
	var order []filePair
	for _, pair := range codehealth.CloneOccurrences(in.Root, files) {
		a := Span{File: pair.A.File, Start: pair.A.Start, End: pair.A.End}
		b := Span{File: pair.B.File, Start: pair.B.Start, End: pair.B.End}
		if a.End-a.Start+1 < minCloneLines || b.End-b.Start+1 < minCloneLines || pair.Tokens < minCloneTokens {
			continue // a short token match is not worth a helper
		}
		if within(a, covered) && within(b, covered) {
			continue
		}
		k := filePair{a.File, b.File}
		if _, ok := grouped[k]; !ok {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], pair)
	}
	for _, k := range order {
		pairs := grouped[k]
		p := Plan{Type: TypeExtractHelper, File: k.a}
		tokens := 0
		for _, pair := range pairs {
			a := Span{File: pair.A.File, Start: pair.A.Start, End: pair.A.End}
			b := Span{File: pair.B.File, Start: pair.B.Start, End: pair.B.End}
			p.Steps = append(p.Steps, Step{Action: "extract_helper", Spans: []Span{a, b}})
			p.EffortLines += b.End - b.Start + 1
			tokens += pair.Tokens
			for _, s := range []Span{a, b} {
				p.targets = append(p.targets, graphIDs(in.Graph, s.File, "", s.Start, s.End)...)
			}
		}
		ba, ra := benefitOf(rep, k.a, "", "dry_violation", "duplicated_assertion_block")
		p.Benefit, p.Resolves = ba, ra
		if k.b != k.a {
			bb, rb := benefitOf(rep, k.b, "", "dry_violation", "duplicated_assertion_block")
			p.Benefit += bb
			p.Resolves = dedupe(append(p.Resolves, rb...))
		}
		if p.Benefit == 0 {
			p.Benefit = nominalBenefit
		}
		first := p.Steps[0].Spans
		if len(pairs) == 1 {
			p.Summary = fmt.Sprintf("Lines %s:%d-%d and %s:%d-%d are duplicates (%d tokens); extract one shared helper", first[0].File, first[0].Start, first[0].End, first[1].File, first[1].Start, first[1].End, tokens)
		} else {
			p.Summary = fmt.Sprintf("%d duplicated blocks between %s and %s (%d tokens); extract shared helpers", len(pairs), k.a, k.b, tokens)
		}
		plans = append(plans, p)
	}
	return plans
}

// minCloneLines and minCloneTokens are the smallest duplicated span that
// earns a plan: shorter structural matches (every identifier is folded) are
// mostly boilerplate.
const (
	minCloneLines  = 5
	minCloneTokens = 60
)

func within(s Span, spans []Span) bool {
	for _, c := range spans {
		if c.File == s.File && s.Start >= c.Start && s.End <= c.End {
			return true
		}
	}
	return false
}

func plural(n int, many, one string) string {
	if n == 1 {
		return one
	}
	return many
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// ---- Split File: label-propagation communities of a god_file ----

func splitFilePlans(rep codehealth.Report, in Inputs) []Plan {
	if in.Graph == nil {
		return nil
	}
	var plans []Plan
	for _, fd := range filesWithMarker(rep, "god_file") {
		var syms []*codegraph.SymbolNode
		for _, n := range fileSymbols(in.Graph, fd.File) {
			if n.Parent == "" {
				syms = append(syms, n)
			}
		}
		groups := fileCommunities(in.Graph, syms)
		var real [][]*codegraph.SymbolNode
		for _, g := range groups {
			if len(g) >= 2 {
				real = append(real, g)
			}
		}
		if len(real) < 2 {
			continue
		}
		p := Plan{Type: TypeSplitFile, File: fd.File}
		p.Benefit, p.Resolves = benefitOf(rep, fd.File, "", "god_file")
		dir, base := filepath.Split(fd.File)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for _, g := range real[1:] {
			step := Step{Action: "move_to_new_file", Target: dir + stem + "_" + strings.ToLower(g[0].Name) + ext}
			for _, n := range g {
				step.Symbols = append(step.Symbols, n.Name)
				p.targets = append(p.targets, n.ID)
				_, _, line, _ := codeintel.ParseID(n.ID)
				p.EffortLines += symbolLines(in, fd.File, n.Name, line)
			}
			p.Steps = append(p.Steps, step)
		}
		p.Summary = fmt.Sprintf("%s holds %d independent groups of definitions; move %d group(s) into their own files", fd.File, len(real), len(real)-1)
		plans = append(plans, p)
	}
	return plans
}

// fileCommunities runs deterministic label propagation over the file's
// symbols, using the graph's edges between them (undirected), largest first.
func fileCommunities(g *codegraph.Graph, syms []*codegraph.SymbolNode) [][]*codegraph.SymbolNode {
	idx := map[string]int{}
	for i, n := range syms {
		idx[n.ID] = i
	}
	adj := make([][]int, len(syms))
	for i, n := range syms {
		for _, to := range n.Out {
			if j, ok := idx[to]; ok && j != i {
				adj[i] = append(adj[i], j)
				adj[j] = append(adj[j], i)
			}
		}
	}
	label := make([]int, len(syms))
	for i := range label {
		label[i] = i
	}
	for iter := 0; iter < 20; iter++ {
		changed := false
		for i := range syms {
			if len(adj[i]) == 0 {
				continue
			}
			count := map[int]int{}
			for _, j := range adj[i] {
				count[label[j]]++
			}
			best, bestN := label[i], 0
			for l, c := range count {
				if c > bestN || (c == bestN && l < best) {
					best, bestN = l, c
				}
			}
			if best != label[i] {
				label[i], changed = best, true
			}
		}
		if !changed {
			break
		}
	}
	groups := map[int][]*codegraph.SymbolNode{}
	for i, n := range syms {
		groups[label[i]] = append(groups[label[i]], n)
	}
	var out [][]*codegraph.SymbolNode
	for _, grp := range groups {
		sort.Slice(grp, func(i, j int) bool { return grp[i].ID < grp[j].ID })
		out = append(out, grp)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i][0].ID < out[j][0].ID
	})
	return out
}

// ---- Break Cycle: minimum-confidence cut of a cross-file SCC ----

func breakCyclePlans(in Inputs) []Plan {
	if in.Graph == nil {
		return nil
	}
	g := in.Graph
	var plans []Plan
	// Cycles are found over calls/references at or above the confidence
	// floor, like the perf chains and Move Method, so a coincidental name
	// match (name_ambiguous) cannot produce a Break Cycle plan.
	for _, scc := range confidentSCCs(g, codegraph.DefaultMinConfidence) {
		files := map[string]bool{}
		for _, id := range scc {
			if n := g.Symbols[id]; n != nil {
				files[n.File] = true
			}
		}
		if len(scc) < 2 || len(files) < 2 {
			continue // same-file recursion is not a dependency cycle between files
		}
		first := g.Symbols[scc[0]]
		p := Plan{Type: TypeBreakCycle, File: first.File, Benefit: nominalBenefit * 2, targets: append([]string(nil), scc...)}
		if len(scc) > maxCycleNodes {
			p.CutSearch = "skipped"
			p.Steps = []Step{{Action: "cut_edges", Symbols: append([]string(nil), scc...)}}
			p.EffortLines = len(scc) // unknown cut: at least one reference per symbol to inspect
			p.Summary = fmt.Sprintf("A dependency cycle of %d symbols across %d files; it exceeds the %d-symbol cut search, so no cut is proposed", len(scc), len(files), maxCycleNodes)
			plans = append(plans, p)
			continue
		}
		cut, cost := minCut(g, scc)
		p.CutSearch = "exact"
		p.Steps = []Step{{Action: "cut_edges", Edges: cut}}
		p.EffortLines = len(cut)
		p.Summary = fmt.Sprintf("Break a dependency cycle of %d symbols across %d files by removing %d reference(s) (total confidence %.2f)", len(scc), len(files), len(cut), cost)
		plans = append(plans, p)
	}
	return plans
}

// minCut returns the minimum-total-confidence set of edges whose removal
// makes the component acyclic: the back edges of the vertex order that
// minimizes them, found by dynamic programming over subsets (n ≤ 12).
func minCut(g *codegraph.Graph, nodes []string) ([][2]string, float64) {
	n := len(nodes)
	idx := map[string]int{}
	for i, id := range nodes {
		idx[id] = i
	}
	w := make([][]float64, n)
	for i := range w {
		w[i] = make([]float64, n)
	}
	for i, id := range nodes {
		sn := g.Symbols[id]
		if sn == nil {
			continue
		}
		for _, e := range g.OutEdges(id) {
			if j, ok := idx[e.To]; ok && j != i && e.Confidence >= codegraph.DefaultMinConfidence && e.Confidence > w[i][j] {
				w[i][j] = e.Confidence
			}
		}
	}
	full := 1<<n - 1
	const inf = 1e18
	dp := make([]float64, full+1)
	last := make([]int, full+1)
	for m := 1; m <= full; m++ {
		dp[m] = inf
	}
	for m := 0; m < full; m++ {
		if dp[m] >= inf {
			continue
		}
		for v := 0; v < n; v++ {
			if m&(1<<v) != 0 {
				continue
			}
			c := dp[m]
			for u := 0; u < n; u++ {
				if m&(1<<u) != 0 {
					c += w[v][u]
				}
			}
			nm := m | 1<<v
			if c < dp[nm]-1e-12 {
				dp[nm], last[nm] = c, v
			}
		}
	}
	pos := make([]int, n)
	for m, k := full, n-1; m != 0; k-- {
		v := last[m]
		pos[v] = k
		m &^= 1 << v
	}
	var cut [][2]string
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if w[i][j] > 0 && pos[i] > pos[j] {
				cut = append(cut, [2]string{nodes[i], nodes[j]})
			}
		}
	}
	sort.Slice(cut, func(a, b int) bool { return cut[a][0]+cut[a][1] < cut[b][0]+cut[b][1] })
	return cut, round4(dp[full])
}

// confidentSCCs returns the strongly connected components (more than one
// symbol) of the graph restricted to edges at or above floor, members and
// components sorted, via iterative Tarjan.
func confidentSCCs(g *codegraph.Graph, floor float64) [][]string {
	adj := map[string][]string{}
	ids := make([]string, 0, len(g.Symbols))
	for id := range g.Symbols {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		seen := map[string]bool{}
		for _, e := range g.OutEdges(id) {
			if e.Confidence < floor || g.IsExternal(e.To) || g.Symbols[e.To] == nil || e.To == id || seen[e.To] {
				continue
			}
			seen[e.To] = true
			adj[id] = append(adj[id], e.To)
		}
		sort.Strings(adj[id])
	}
	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var out [][]string
	next := 0
	type frame struct {
		id string
		i  int
	}
	for _, root := range ids {
		if _, ok := index[root]; ok {
			continue
		}
		call := []frame{{id: root}}
		index[root], low[root] = next, next
		next++
		stack = append(stack, root)
		onStack[root] = true
		for len(call) > 0 {
			f := &call[len(call)-1]
			if f.i < len(adj[f.id]) {
				w := adj[f.id][f.i]
				f.i++
				if _, ok := index[w]; !ok {
					index[w], low[w] = next, next
					next++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{id: w})
				} else if onStack[w] && index[w] < low[f.id] {
					low[f.id] = index[w]
				}
				continue
			}
			v := f.id
			call = call[:len(call)-1]
			if len(call) > 0 {
				if p := call[len(call)-1].id; low[v] < low[p] {
					low[p] = low[v]
				}
			}
			if low[v] == index[v] {
				var comp []string
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					comp = append(comp, w)
					if w == v {
						break
					}
				}
				if len(comp) > 1 {
					sort.Strings(comp)
					out = append(out, comp)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// ---- Move Method: a method that uses another type more than its own ----

func moveMethodPlans(in Inputs) []Plan {
	if in.Graph == nil {
		return nil
	}
	g := in.Graph
	var plans []Plan
	for _, id := range g.Order {
		m := g.Symbols[id]
		if m == nil || m.Parent == "" || !(strings.Contains(m.Kind, "method") || strings.Contains(m.Kind, "function")) {
			continue
		}
		counts := map[string]int{}
		for _, e := range g.OutEdges(id) {
			if e.Confidence < codegraph.DefaultMinConfidence || g.IsExternal(e.To) {
				continue
			}
			t := g.Symbols[e.To]
			if t == nil || t.Parent == "" || t.Lang != m.Lang || e.To == id {
				continue
			}
			counts[t.Parent]++
		}
		own := counts[m.Parent]
		best, bestN := "", 0
		for q, c := range counts {
			if q == m.Parent {
				continue
			}
			if c > bestN || (c == bestN && q < best) {
				best, bestN = q, c
			}
		}
		if bestN < 2 || bestN <= own {
			continue
		}
		_, _, line, _ := codeintel.ParseID(id)
		p := Plan{Type: TypeMoveMethod, File: m.File, targets: []string{id},
			Steps:       []Step{{Action: "move_method", Symbols: []string{id}, Target: best}},
			EffortLines: symbolLines(in, m.File, m.Name, line),
			Benefit:     min(1.0, nominalBenefit*float64(bestN-own)),
		}
		p.Summary = fmt.Sprintf("%s.%s references %s %d time(s) but its own type %d time(s); move it to %s", m.Parent, m.Name, best, bestN, own, best)
		plans = append(plans, p)
	}
	return plans
}

// ---- shared helpers ----

// graphIDs returns the graph symbols of file whose name line lies in
// [start, end], optionally restricted to a name.
func graphIDs(g *codegraph.Graph, file, name string, start, end int) []string {
	var out []string
	for _, n := range fileSymbols(g, file) {
		_, nm, line, ok := codeintel.ParseID(n.ID)
		if ok && line >= start && line <= end && (name == "" || nm == name) {
			out = append(out, n.ID)
		}
	}
	return out
}

// symbolLines is the line count of the definition named name at line.
func symbolLines(in Inputs, file, name string, line int) int {
	if in.Ops == nil {
		return 1
	}
	pf, err := in.Ops.Parse(file)
	if err != nil {
		return 1
	}
	n := 1
	walkNodes(pf.Root(), func(c codeintel.Node) bool {
		if nm := c.Field("name"); !nm.IsZero() && nm.Text() == name && nm.Line() == line && !c.Same(nm) {
			n = endLine(pf, c) - c.Line() + 1
			return false
		}
		return true
	})
	return max(n, 1)
}

func endLine(pf *codeintel.ParsedFile, n codeintel.Node) int {
	end := n.EndByte()
	src := pf.Source()
	if end > 0 && end <= len(src) && src[end-1] == '\n' {
		end--
	}
	return strings.Count(string(src[:end]), "\n") + 1
}

func walkNodes(n codeintel.Node, visit func(codeintel.Node) bool) {
	if n.IsZero() || !visit(n) {
		return
	}
	for _, c := range n.AllChildren() {
		walkNodes(c, visit)
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
