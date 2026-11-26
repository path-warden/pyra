package perf

import (
	"regexp"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// functionLikeKinds are closures and lambdas that do not run per iteration
// merely by being defined inside a loop; the scan stops at them.
var functionLikeKinds = map[string]bool{
	"arrow_function": true, "function_expression": true, "function": true, "generator_function": true,
	"lambda": true, "lambda_expression": true, "lambda_literal": true, "annotated_lambda": true,
	"closure_expression": true, "func_literal": true, "anonymous_function": true,
}

var bodyKinds = []string{"body", "block", "statement_block", "compound_statement", "control_structure_body"}

// LoopScan finds the loops of a parsed file (OKF-GZQ0FA2VP32F REQ-101):
// the loop statements its language profile declares under `loops`, and calls
// of the profile's `loop_callbacks` (forEach, map, each, …) that pass a
// function literal, whose body runs once per element.
func LoopScan(pf *codeintel.ParsedFile) []Loop {
	prof := pf.Profile()
	loops := toSet(prof.Loops)
	callbacks := toSet(prof.LoopCallbacks)
	funcKinds := toSet(prof.FunctionKinds)
	var out []Loop
	var visit func(n, fn codeintel.Node)
	visit = func(n, fn codeintel.Node) {
		if n.IsZero() {
			return
		}
		kind := n.Type()
		if funcKinds[kind] {
			fn = n
		}
		if loops[kind] {
			body := loopBody(n)
			header := strings.TrimSpace(firstLine(pf, n))
			if !body.Same(n) {
				header = strings.TrimSpace(string(pf.Source()[n.StartByte():body.StartByte()]))
			}
			out = append(out, Loop{Kind: kind, Line: n.Line(), Header: header, Body: body, Func: fn, Stmt: true, Chunked: chunked(header)})
		} else if len(callbacks) > 0 {
			if callee, ok := calleeOf(pf.Lang(), n); ok {
				if name := lastIdent(callee); callbacks[name] {
					if lit := functionArg(n); !lit.IsZero() {
						recv := strings.TrimSuffix(strings.TrimSuffix(callee, name), ".")
						out = append(out, Loop{Kind: "callback:" + name, Line: n.Line(), Header: recv, Body: lit, Func: fn, Chunked: chunked(recv)})
					}
				}
			}
		}
		for _, c := range n.AllChildren() {
			visit(c, fn)
		}
	}
	visit(pf.Root(), codeintel.Node{})
	return out
}

func loopBody(n codeintel.Node) codeintel.Node {
	if b := n.Field("body"); !b.IsZero() {
		return b
	}
	for _, c := range n.Children() {
		for _, k := range bodyKinds {
			if c.Type() == k {
				return c
			}
		}
	}
	return n
}

func firstLine(pf *codeintel.ParsedFile, n codeintel.Node) string {
	text := string(pf.Source()[n.StartByte():n.EndByte()])
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return text[:i]
	}
	return text
}

// functionArg returns the first function-literal argument of a call.
func functionArg(call codeintel.Node) codeintel.Node {
	var found codeintel.Node
	walk(call, func(c codeintel.Node) bool {
		if !found.IsZero() {
			return false
		}
		if !c.Same(call) && functionLikeKinds[c.Type()] {
			found = c
			return false
		}
		return true
	})
	return found
}

// bodyNodes returns the nodes executed per iteration of lp: its body, minus
// nested loops (reported on their own) and nested function literals.
func bodyNodes(pf *codeintel.ParsedFile, lp Loop) []codeintel.Node {
	prof := pf.Profile()
	loops := toSet(prof.Loops)
	funcKinds := toSet(prof.FunctionKinds)
	var out []codeintel.Node
	var visit func(n codeintel.Node)
	visit = func(n codeintel.Node) {
		if n.IsZero() {
			return
		}
		if !n.Same(lp.Body) {
			k := n.Type()
			if loops[k] || funcKinds[k] || functionLikeKinds[k] {
				return
			}
		}
		out = append(out, n)
		for _, c := range n.AllChildren() {
			visit(c)
		}
	}
	if functionLikeKinds[lp.Body.Type()] || funcKinds[lp.Body.Type()] {
		// A callback loop: scan the literal's own body.
		lit := lp.Body
		if lit.Type() == "annotated_lambda" {
			if inner := lit.FirstChild("lambda_literal"); !inner.IsZero() {
				lit = inner
			}
		}
		body := lit.Field("body")
		if body.IsZero() {
			body = lit
		}
		for _, c := range body.AllChildren() {
			visit(c)
		}
		if body.Same(lp.Body) {
			return out
		}
		return append([]codeintel.Node{body}, out...)
	}
	visit(lp.Body)
	return out
}

var (
	argsRe     = regexp.MustCompile(`\([^()]*\)`)
	genericsRe = regexp.MustCompile(`<[^<>()]*>`)
	spaceRe    = regexp.MustCompile(`\s+`)
)

// normalizeCallee removes whitespace, collapses argument lists to "()", and
// drops generic arguments, so `File(x).readText` becomes `File().readText`.
func normalizeCallee(s string) string {
	prefix := ""
	if strings.HasPrefix(s, "new ") {
		prefix, s = "new ", s[4:]
	}
	s = spaceRe.ReplaceAllString(s, "")
	for {
		n := argsRe.ReplaceAllString(s, "\x00")
		if n == s {
			break
		}
		s = n
	}
	s = strings.ReplaceAll(s, "\x00", "()")
	for {
		n := genericsRe.ReplaceAllString(s, "")
		if n == s {
			break
		}
		s = n
	}
	return prefix + s
}

// calleeOf returns the normalized callee of a call or construction node.
func calleeOf(lang string, n codeintel.Node) (string, bool) {
	var raw string
	switch n.Type() {
	case "call_expression":
		if lang == "kotlin" {
			for _, c := range n.Children() {
				if c.Type() != "call_suffix" {
					raw = c.Text()
					break
				}
			}
		} else if f := n.Field("function"); !f.IsZero() {
			raw = f.Text()
		}
	case "call":
		if f := n.Field("function"); !f.IsZero() {
			raw = f.Text()
		}
	case "method_invocation":
		name := n.Field("name")
		if name.IsZero() {
			return "", false
		}
		raw = name.Text()
		if obj := n.Field("object"); !obj.IsZero() {
			raw = obj.Text() + "." + raw
		}
	case "object_creation_expression":
		if t := n.Field("type"); !t.IsZero() {
			raw = "new " + t.Text()
		}
	case "new_expression":
		if c := n.Field("constructor"); !c.IsZero() {
			raw = "new " + c.Text()
		}
	case "macro_invocation":
		if m := n.Field("macro"); !m.IsZero() {
			raw = m.Text() + "!"
		}
	case "declaration":
		if lang != "cpp" {
			return "", false
		}
		t := n.Field("type")
		if t.IsZero() {
			return "", false
		}
		for _, c := range n.Children() {
			if c.Type() == "init_declarator" {
				if v := c.Field("value"); !v.IsZero() && (v.Type() == "argument_list" || v.Type() == "initializer_list") {
					raw = "new " + t.Text()
				}
			}
		}
	}
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	return normalizeCallee(raw), true
}

var assignKinds = map[string]bool{
	"assignment_statement": true, "assignment_expression": true, "assignment": true,
	"augmented_assignment": true, "augmented_assignment_expression": true,
}

// isStringAccumulation reports a `+=` whose target is string-typed: the
// right side is a string literal, or the target is declared or initialized as
// a string in the enclosing function (REQ-104).
// cache holds the declared string names per enclosing scope (keyed by the
// scope's start byte, -1 for file scope), so the declaration regexes run
// once per function rather than once per `+=`.
func isStringAccumulation(pf *codeintel.ParsedFile, lp Loop, n codeintel.Node, cache map[int]map[string]bool) bool {
	if !assignKinds[n.Type()] {
		return false
	}
	kids := n.Children()
	if len(kids) < 2 {
		return false
	}
	left, right := n.Field("left"), n.Field("right")
	if left.IsZero() {
		left = kids[0]
	}
	if right.IsZero() {
		right = kids[len(kids)-1]
	}
	if left.EndByte() > right.StartByte() {
		return false
	}
	src := pf.Source()
	if strings.TrimSpace(string(src[left.EndByte():right.StartByte()])) != "+=" {
		return false
	}
	if strings.Contains(right.Type(), "string") || strings.HasPrefix(strings.TrimSpace(right.Text()), `"`) {
		return true
	}
	name := strings.TrimSpace(left.Text())
	if !identRe.MatchString(name) || identRe.FindString(name) != name {
		return false
	}
	key := -1
	if !lp.Func.IsZero() {
		key = lp.Func.StartByte()
	}
	names, ok := cache[key]
	if !ok {
		scope := string(src)
		if !lp.Func.IsZero() {
			scope = lp.Func.Text()
		}
		names = map[string]bool{}
		for _, re := range stringDeclRes {
			for _, m := range re.FindAllStringSubmatch(scope, -1) {
				names[m[1]] = true
			}
		}
		cache[key] = names
	}
	return names[name]
}

// stringDeclRes find identifiers declared or initialized as strings; group 1
// is the name.
var stringDeclRes = []*regexp.Regexp{
	regexp.MustCompile(`\b(\w+)\s*(?::=|=)\s*(?:f|r|b)?["'` + "`" + `]`),
	regexp.MustCompile(`\bvar\s+(\w+)\s+string\b`),
	regexp.MustCompile(`\bString\s+(\w+)\b`),
	regexp.MustCompile(`\b(\w+)\s*:\s*(?:String|string|str)\b`),
}

var (
	// chunkRe matches chunk/batch/page as a whole identifier segment
	// (chunks, batch_ids, pageRows), not inside words such as homepage.
	chunkRe      = regexp.MustCompile(`(?:(?:^|[^A-Za-z])(?i:chunks?|batch(?:es)?|pages?)|[a-z](?:Chunks?|Batch(?:es)?|Pages?))(?:[^a-z]|$)`)
	stepRangeRe  = regexp.MustCompile(`range\([^()]*,[^()]*,\s*\d+\s*\)`)
	stepUpdateRe = regexp.MustCompile(`\+=\s*\d{2,}\s*\)?\s*$|\+=\s*\d{2,}\s*\)`)
	stepByRe     = regexp.MustCompile(`\.step_by\(\s*\d+\s*\)|\bstep\s+\d+`)
	sliceStepRe  = regexp.MustCompile(`\[\s*\w+\s*:\s*\w+\s*\+\s*\w+\s*\]`)

	literalBoundRe = regexp.MustCompile(`^(for\s*)?\(?\s*(\w+\s+)?\w+\s*:?=\s*\d+\s*;\s*\w+\s*<=?\s*\d+\s*;`)
	literalRangeRe = regexp.MustCompile(`range\(\s*\d+\s*(,\s*\d+\s*)?\)|\b\d+\s*\.\.=?\s*\d+\b|\brange\s+\d+\s*$|\b\d+\s+until\s+\d+\b`)
	literalCollRe  = regexp.MustCompile(`(\bin|:|\bof)\s*(\[|\{|\(|listOf\(|arrayOf\(|setOf\(|List\.of\(|Arrays\.asList\()|\brange\s+\[\]\w+\{`)
	fieldRe        = regexp.MustCompile(`\b(self|this)\.\w+`)
	receiverRe     = regexp.MustCompile(`\b(\w+)\.\w+`)
	resultRe       = regexp.MustCompile(`\.(Next|fetchall|fetchmany|iterator|all|find|findAll|query|execute)\(`)
)

func chunked(header string) bool {
	return chunkRe.MatchString(header) || stepRangeRe.MatchString(header) || stepUpdateRe.MatchString(header) ||
		stepByRe.MatchString(header) || sliceStepRe.MatchString(header)
}

// classify labels a finding's actionability and magnitude (REQ-107–REQ-109).
func classify(lp Loop, s Sink, params map[string]bool) (actionability, magnitude string) {
	switch {
	case lp.Chunked:
		actionability = Expected
	case s.Kind == KindFS || s.Kind == KindSubprocess:
		actionability = Expected
	case s.Batchable:
		actionability = Actionable
	default:
		actionability = Investigate
	}
	return actionability, magnitudeOf(lp, params)
}

func magnitudeOf(lp Loop, params map[string]bool) string {
	h := lp.Header
	if literalBoundRe.MatchString(h) || literalRangeRe.MatchString(h) || literalCollRe.MatchString(h) {
		return Bounded
	}
	if fieldRe.MatchString(h) || resultRe.MatchString(h) {
		return GrowsWithData
	}
	for _, id := range identRe.FindAllString(h, -1) {
		if params[id] {
			return GrowsWithData
		}
	}
	// A receiver field such as `s.items` in Go.
	if m := receiverRe.FindAllStringSubmatch(h, -1); len(m) > 0 {
		for _, g := range m {
			if params[g[1]] {
				return GrowsWithData
			}
		}
	}
	return Unknown
}

// remediation returns the advisory remediation for a marker (REQ-111).
func remediation(marker, kind string) string {
	switch marker {
	case MarkerQuery:
		return "advisory: fetch the rows in one query outside the loop (for example WHERE id IN (...), a join, or a bulk API)"
	case MarkerRegexCompile:
		return "advisory: compile the pattern once, outside the loop"
	case MarkerStringConcat:
		return "advisory: accumulate into a builder or list and join once (strings.Builder, StringBuilder, ''.join, Array.join)"
	case MarkerSequentialAwt:
		return "advisory: start independent calls together and await them once (Promise.all, asyncio.gather, join_all)"
	}
	switch kind {
	case KindNetwork:
		return "advisory: issue the requests concurrently or through a batch endpoint"
	case KindSubprocess:
		return "advisory: repeated process launches are often inherent; start the process once and stream items to it where it supports that"
	}
	return "advisory: repeated file-system calls are often inherent; read or write in bulk where the API allows"
}
