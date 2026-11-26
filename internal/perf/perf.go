// Package perf detects loop-scoped performance hazards for code health
// (OKF-GZQ0FA2VP32F Requirement 1): I/O, database queries, and regular
// expression compilation repeated per iteration, quadratic string
// accumulation, and sequential awaits. A loop that calls a repository
// function reaching a sink within three code-graph hops is reported with the
// call chain. Detection is deterministic, offline, and advisory; it depends
// only on codeintel and codegraph, and code health adapts its findings.
package perf

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
)

// Markers (biomarker names) emitted by the detectors.
const (
	MarkerIO            = "io_in_loop"
	MarkerQuery         = "query_in_loop"
	MarkerRegexCompile  = "regex_compile_in_loop"
	MarkerStringConcat  = "string_concat_in_loop"
	MarkerSequentialAwt = "sequential_await_in_loop"
)

// Markers lists every performance marker in stable order.
var Markers = []string{MarkerIO, MarkerQuery, MarkerRegexCompile, MarkerStringConcat, MarkerSequentialAwt}

// Actionability and magnitude labels (REQ-107, REQ-108).
const (
	Actionable  = "actionable"
	Expected    = "expected"
	Investigate = "investigate"

	GrowsWithData = "grows_with_data"
	Bounded       = "bounded"
	Unknown       = "unknown"
)

// MaxHops bounds call-chain following (REQ-106).
const MaxHops = 3

// Finding is one performance hazard.
type Finding struct {
	Marker   string
	File     string
	Function string
	Line     int // the call (or await, or +=) inside the loop
	LoopLine int
	Callee   string
	// Chain lists the repository symbols from the loop's call to the symbol
	// that contains the sink; empty for a direct finding.
	Chain         []string
	SinkCallee    string
	Actionability string
	Magnitude     string
	Remediation   string // always starts with "advisory:" (REQ-111)
}

// Loop is one loop found in a file.
type Loop struct {
	Kind    string // node kind, or "callback:<method>"
	Line    int
	Header  string // text that selects the iterated items
	Body    codeintel.Node
	Func    codeintel.Node // enclosing function (zero at top level)
	Stmt    bool           // a statement loop (awaits in it are sequential)
	Chunked bool
}

// symSink is the first sink directly inside a repository function.
type symSink struct {
	sink   Sink
	callee string
}

// Analyzer runs the detectors over files of one repository.
type Analyzer struct {
	ops     *codeintel.Ops
	g       *codegraph.Graph
	minConf float64
	sinks   map[string]symSink // symbol ID → first direct sink
	// byLine indexes each file's graph symbols by name line (built lazily).
	byLine map[string][]lineSym
}

type lineSym struct {
	line     int
	id, name string
}

// New returns an analyzer. g may be nil, which disables call chains.
func New(ops *codeintel.Ops, g *codegraph.Graph) *Analyzer {
	return &Analyzer{ops: ops, g: g, minConf: codegraph.DefaultMinConfidence, sinks: map[string]symSink{}}
}

// Prepare precomputes, once per analysis, the repository functions that
// directly contain a chain-able sink (I/O, query, regex compilation).
func (a *Analyzer) Prepare(files []string) {
	if a.g == nil {
		return
	}
	for _, rel := range files {
		pf, err := a.ops.Parse(rel)
		if err != nil {
			continue
		}
		prof := pf.Profile()
		funcKinds := toSet(prof.FunctionKinds)
		walk(pf.Root(), func(n codeintel.Node) bool {
			if !funcKinds[n.Type()] {
				return true
			}
			id := a.symbolFor(pf, n)
			if id == "" {
				return true
			}
			body := n.Field("body")
			if body.IsZero() {
				body = n
			}
			var found *symSink
			walk(body, func(c codeintel.Node) bool {
				if found != nil {
					return false
				}
				if !c.Same(body) && funcKinds[c.Type()] {
					return false
				}
				if callee, ok := calleeOf(pf.Lang(), c); ok {
					if s, ok := matchSink(pf.Lang(), callee); ok {
						found = &symSink{sink: s, callee: callee}
						return false
					}
				}
				return true
			})
			if found != nil {
				if _, dup := a.sinks[id]; !dup {
					a.sinks[id] = *found
				}
			}
			return true
		})
	}
}

// File returns the findings for one repository-relative file, sorted by line.
func (a *Analyzer) File(rel string) []Finding {
	pf, err := a.ops.Parse(rel)
	if err != nil {
		return nil
	}
	lang := pf.Lang()
	declCache := map[int]map[string]bool{}
	loops := LoopScan(pf)
	var out []Finding
	seen := map[string]bool{}
	add := func(f Finding) {
		key := fmt.Sprintf("%s|%d|%s", f.Marker, f.Line, f.Callee)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, f)
	}
	for _, lp := range loops {
		fn := funcName(pf, lp.Func)
		params := paramNames(lp.Func)
		fnID := ""
		if a.g != nil && !lp.Func.IsZero() {
			fnID = a.symbolFor(pf, lp.Func)
		}
		for _, c := range bodyNodes(pf, lp) {
			base := Finding{File: rel, Function: fn, Line: c.Line(), LoopLine: lp.Line}
			if (c.Type() == "await_expression" || c.Type() == "await") && awaitLangs[lang] && lp.Stmt {
				f := base
				f.Marker, f.Callee = MarkerSequentialAwt, "await"
				f.Actionability, f.Magnitude = classify(lp, Sink{Batchable: true}, params)
				f.Remediation = remediation(f.Marker, "")
				add(f)
				continue
			}
			if stringConcatLangs[lang] && isStringAccumulation(pf, lp, c, declCache) {
				f := base
				f.Marker, f.Callee = MarkerStringConcat, "+="
				f.Actionability, f.Magnitude = classify(lp, Sink{Batchable: true}, params)
				f.Remediation = remediation(f.Marker, "")
				add(f)
				continue
			}
			callee, ok := calleeOf(lang, c)
			if !ok {
				continue
			}
			if s, ok := matchSink(lang, callee); ok {
				f := base
				f.Marker, f.Callee, f.SinkCallee = markerFor(s), callee, callee
				f.Actionability, f.Magnitude = classify(lp, s, params)
				f.Remediation = remediation(f.Marker, s.Kind)
				add(f)
				continue
			}
			if fnID == "" {
				continue
			}
			if chain, ss := a.chainFor(fnID, lastIdent(callee)); chain != nil {
				f := base
				f.Marker, f.Callee, f.Chain, f.SinkCallee = markerFor(ss.sink), callee, chain, ss.callee
				f.Actionability, f.Magnitude = classify(lp, ss.sink, params)
				f.Remediation = remediation(f.Marker, ss.sink.Kind)
				add(f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		if out[i].Marker != out[j].Marker {
			return out[i].Marker < out[j].Marker
		}
		return out[i].Callee < out[j].Callee
	})
	return out
}

// chainFor finds the shortest call chain from fnID's calls named name to a
// sink-containing symbol, over calls edges at or above the confidence floor.
func (a *Analyzer) chainFor(fnID, name string) ([]string, symSink) {
	var best []string
	var bestSink symSink
	for _, e := range a.g.OutEdges(fnID) {
		if e.Kind != codegraph.KindCalls || e.Confidence < a.minConf || a.g.IsExternal(e.To) {
			continue
		}
		n := a.g.Symbols[e.To]
		if n == nil || n.Name != name {
			continue
		}
		chain := Chain(a.g, e.To, MaxHops, a.minConf, func(id string) bool { _, ok := a.sinks[id]; return ok })
		if chain != nil && (best == nil || len(chain) < len(best) || (len(chain) == len(best) && strings.Join(chain, ",") < strings.Join(best, ","))) {
			best, bestSink = chain, a.sinks[chain[len(chain)-1]]
		}
	}
	return best, bestSink
}

// Chain returns the shortest path of at most maxHops symbols, starting at
// from, whose last symbol satisfies isSink, following calls edges whose
// confidence is at least minConf; nil when none exists. Ties go to the
// lexically smallest path.
func Chain(g *codegraph.Graph, from string, maxHops int, minConf float64, isSink func(string) bool) []string {
	if g == nil || maxHops <= 0 {
		return nil
	}
	// Breadth-first by layer. Each node keeps its element-wise smallest
	// path within the layer, and nodes are marked visited only after the
	// layer, so the result is the lexically smallest shortest chain (equal
	// lengths compare element by element, which has optimal substructure).
	frontier := map[string][]string{from: {from}}
	visited := map[string]bool{from: true}
	for depth := 1; depth <= maxHops && len(frontier) > 0; depth++ {
		var best []string
		for id, path := range frontier {
			if isSink(id) && (best == nil || lessPath(path, best)) {
				best = path
			}
		}
		if best != nil {
			return best
		}
		if depth == maxHops {
			break
		}
		next := map[string][]string{}
		for id, path := range frontier {
			for _, e := range g.OutEdges(id) {
				if e.Kind != codegraph.KindCalls || e.Confidence < minConf || g.IsExternal(e.To) || visited[e.To] {
					continue
				}
				cand := append(append([]string(nil), path...), e.To)
				if cur, ok := next[e.To]; !ok || lessPath(cand, cur) {
					next[e.To] = cand
				}
			}
		}
		for id := range next {
			visited[id] = true
		}
		frontier = next
	}
	return nil
}

// lessPath compares equal-length paths element by element.
func lessPath(a, b []string) bool {
	for i := range a {
		if i >= len(b) {
			return false
		}
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// symbolFor maps a function node to its code-graph symbol ID: the file's
// symbol whose name line falls in the function header and whose name the
// header contains.
func (a *Analyzer) symbolFor(pf *codeintel.ParsedFile, fn codeintel.Node) string {
	if a.g == nil || fn.IsZero() {
		return ""
	}
	header := headerText(pf, fn)
	start := fn.Line()
	end := start + strings.Count(header, "\n")
	syms := a.fileSymbols(pf.Path())
	i := sort.Search(len(syms), func(i int) bool { return syms[i].line >= start })
	best, bestLine := "", -1
	for ; i < len(syms) && syms[i].line <= end; i++ {
		s := syms[i]
		if !containsIdent(header, s.name) {
			continue
		}
		if s.line > bestLine || (s.line == bestLine && s.id < best) {
			best, bestLine = s.id, s.line
		}
	}
	return best
}

// fileSymbols returns a file's graph symbols sorted by name line, indexed
// once per file (symbolFor runs once per loop and per function).
func (a *Analyzer) fileSymbols(file string) []lineSym {
	if a.byLine == nil {
		a.byLine = map[string][]lineSym{}
	}
	if s, ok := a.byLine[file]; ok {
		return s
	}
	var out []lineSym
	for _, id := range a.g.Files[file] {
		if _, name, line, ok := codeintel.ParseID(id); ok {
			out = append(out, lineSym{line: line, id: id, name: name})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].id < out[j].id
	})
	a.byLine[file] = out
	return out
}

// headerText is the function's text before its body.
func headerText(pf *codeintel.ParsedFile, fn codeintel.Node) string {
	src := pf.Source()
	end := fn.EndByte()
	if body := fn.Field("body"); !body.IsZero() {
		end = body.StartByte()
	} else if i := strings.IndexByte(string(src[fn.StartByte():fn.EndByte()]), '\n'); i >= 0 {
		end = fn.StartByte() + i
	}
	return string(src[fn.StartByte():end])
}

func funcName(pf *codeintel.ParsedFile, fn codeintel.Node) string {
	if fn.IsZero() {
		return ""
	}
	if n := fn.Field("name"); !n.IsZero() {
		return n.Text()
	}
	m := identRe.FindAllString(headerText(pf, fn), -1)
	skip := map[string]bool{"fun": true, "func": true, "def": true, "fn": true, "function": true, "async": true, "pub": true, "static": true, "void": true, "int": true, "public": true, "private": true, "protected": true, "suspend": true}
	for _, s := range m {
		if !skip[s] {
			return s
		}
	}
	return ""
}

var identRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func containsIdent(text, name string) bool {
	for _, s := range identRe.FindAllString(text, -1) {
		if s == name {
			return true
		}
	}
	return false
}

// paramNames returns the identifiers declared in the function's parameters.
func paramNames(fn codeintel.Node) map[string]bool {
	out := map[string]bool{}
	if fn.IsZero() {
		return out
	}
	p := fn.Field("parameters")
	if p.IsZero() {
		body := fn.Field("body")
		walk(fn, func(c codeintel.Node) bool {
			if !p.IsZero() || (!body.IsZero() && c.Same(body)) {
				return false
			}
			switch c.Type() {
			case "parameter_list", "parameters", "formal_parameters", "function_value_parameters", "value_parameters", "lambda_parameters":
				p = c
				return false
			}
			return true
		})
	}
	if p.IsZero() {
		return out
	}
	for _, s := range identRe.FindAllString(p.Text(), -1) {
		out[s] = true
	}
	return out
}

func lastIdent(callee string) string {
	m := identRe.FindAllString(strings.TrimPrefix(callee, "new "), -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1]
}

func markerFor(s Sink) string {
	switch s.Class {
	case ClassQuery:
		return MarkerQuery
	case ClassRegexCompile:
		return MarkerRegexCompile
	}
	return MarkerIO
}

func toSet(xs []string) map[string]bool {
	out := make(map[string]bool, len(xs))
	for _, x := range xs {
		out[x] = true
	}
	return out
}

// walk visits n and its descendants in source order; visit returns false to
// skip a node's children.
func walk(n codeintel.Node, visit func(codeintel.Node) bool) {
	if n.IsZero() || !visit(n) {
		return
	}
	for _, c := range n.AllChildren() {
		walk(c, visit)
	}
}
