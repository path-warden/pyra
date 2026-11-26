package contracts

import (
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// This file is the literal evaluator (REQ-202): it folds string literals, `+`
// concatenation, template and f-string literals, and Go fmt.Sprintf into a
// string with holes for everything it cannot read statically. Identifiers are
// read only from bindings to literals in the same file.

// hole marks a statically unknown part of an evaluated string.
const hole = "\x00"

// value is an evaluated expression: literal text with holes.
type value struct {
	text string
	ok   bool // false: not a string-valued expression at all
}

func lit(s string) value { return value{text: s, ok: true} }

var unknown = value{text: hole, ok: true}

// bindings maps identifiers bound to fully literal strings in one file.
type bindings map[string]string

// evaluator folds expressions of one parsed file.
type evaluator struct {
	lang  string
	binds bindings
}

// eval folds an expression node into literal text with holes.
func (ev *evaluator) eval(n codeintel.Node, depth int) value {
	if n.IsZero() || depth > 12 {
		return unknown
	}
	switch n.Type() {
	case "parenthesized_expression":
		if c := n.Children(); len(c) == 1 {
			return ev.eval(c[0], depth+1)
		}
		return unknown
	case "string", "template_string", "string_literal", "interpreted_string_literal", "raw_string_literal", "concatenated_string", "line_string_literal", "multi_line_string_literal":
		return ev.evalString(n, depth)
	case "identifier", "simple_identifier":
		if s, ok := ev.binds[n.Text()]; ok {
			return lit(s)
		}
		return unknown
	case "binary_expression", "binary_operator":
		op := n.Field("operator").Text()
		if op == "" {
			for _, c := range n.AllChildren() {
				if !c.IsNamed() && strings.TrimSpace(c.Text()) == "+" {
					op = "+"
				}
			}
		}
		if op != "+" {
			return unknown
		}
		l, r := ev.eval(n.Field("left"), depth+1), ev.eval(n.Field("right"), depth+1)
		return value{text: l.text + r.text, ok: true}
	case "additive_expression": // Kotlin: a + b (no fields)
		c := n.Children()
		if len(c) != 2 || !strings.Contains(n.Text(), "+") {
			return unknown
		}
		return value{text: ev.eval(c[0], depth+1).text + ev.eval(c[1], depth+1).text, ok: true}
	case "call_expression":
		if ev.lang == "go" {
			if f := n.Field("function"); f.Text() == "fmt.Sprintf" {
				return ev.sprintf(n.Field("arguments").Children(), depth)
			}
		}
		return unknown
	}
	return unknown
}

// evalString folds one string literal node, including interpolations.
func (ev *evaluator) evalString(n codeintel.Node, depth int) value {
	var b strings.Builder
	children := n.Children()
	if len(children) == 0 {
		// An empty literal, or a grammar that keeps the content unnamed.
		return lit(stripQuotes(n.Text()))
	}
	for _, c := range children {
		switch c.Type() {
		case "string_fragment", "string_content", "interpreted_string_literal_content", "raw_string_literal_content", "escape_sequence":
			b.WriteString(unescape(c.Text()))
		case "template_substitution", "interpolation", "interpolated_expression", "interpolated_identifier":
			inner := c.Field("expression")
			if inner.IsZero() {
				if cc := c.Children(); len(cc) > 0 {
					inner = cc[0]
				} else if c.Type() == "interpolated_identifier" {
					inner = c
				}
			}
			if c.Type() == "interpolated_identifier" {
				if s, ok := ev.binds[c.Text()]; ok {
					b.WriteString(s)
					continue
				}
				b.WriteString(hole)
				continue
			}
			b.WriteString(ev.eval(inner, depth+1).text)
		case "string", "string_literal": // concatenated_string parts
			b.WriteString(ev.evalString(c, depth+1).text)
		case "string_start", "string_end":
		default:
			// Unknown content: keep it visible as a hole rather than guess.
			b.WriteString(hole)
		}
	}
	return lit(b.String())
}

// sprintf folds fmt.Sprintf(format, args...): each verb takes the next
// argument's value.
func (ev *evaluator) sprintf(args []codeintel.Node, depth int) value {
	if len(args) == 0 {
		return unknown
	}
	format := ev.eval(args[0], depth+1)
	if strings.Contains(format.text, hole) {
		return unknown
	}
	var b strings.Builder
	next := 1
	f := format.text
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 >= len(f) {
			b.WriteByte(f[i])
			continue
		}
		if f[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		j := i + 1
		for j < len(f) && strings.IndexByte("+-# 0123456789.", f[j]) >= 0 {
			j++
		}
		if j < len(f) {
			if next < len(args) {
				b.WriteString(ev.eval(args[next], depth+1).text)
			} else {
				b.WriteString(hole)
			}
			next++
		}
		i = j
	}
	return lit(b.String())
}

func stripQuotes(s string) string {
	s = strings.TrimSpace(s)
	for _, p := range []string{"r\"", "f\"", "b\"", "r'", "f'", "b'"} {
		if strings.HasPrefix(strings.ToLower(s), p) {
			s = s[1:]
		}
	}
	for _, q := range []string{`"""`, `'''`, `"`, `'`, "`"} {
		if len(s) >= 2*len(q) && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			return s[len(q) : len(s)-len(q)]
		}
	}
	return s
}

func unescape(s string) string {
	r := strings.NewReplacer(`\/`, "/", `\"`, `"`, `\'`, "'", `\\`, `\`)
	return r.Replace(s)
}

// literalOf evaluates n and returns its text when it has no holes.
func (ev *evaluator) literalOf(n codeintel.Node) (string, bool) {
	v := ev.eval(n, 0)
	if !v.ok || strings.Contains(v.text, hole) {
		return "", false
	}
	return v.text, true
}

// urlPath reduces an evaluated URL to a normalized-ready path, or returns an
// unmatched reason: a hole before the path (a scheme, host, or base variable)
// is unknown_base, and a hole inside a path segment is dynamic_url. A hole
// that fills a whole segment is a path parameter.
func urlPath(text string) (path, reason string) {
	s := text
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if strings.HasPrefix(s, hole) {
		return "", UnmatchedUnknownBase
	}
	lower := strings.ToLower(s)
	for _, scheme := range []string{"http://", "https://", "//"} {
		if strings.HasPrefix(lower, scheme) {
			rest := s[len(scheme):]
			slash := strings.IndexByte(rest, '/')
			host := rest
			if slash >= 0 {
				host, rest = rest[:slash], rest[slash:]
			} else {
				rest = "/"
			}
			if strings.Contains(host, hole) {
				return "", UnmatchedUnknownBase
			}
			s = rest
			break
		}
	}
	var segs []string
	for _, seg := range strings.Split(s, "/") {
		switch {
		case seg == "":
		case seg == hole:
			segs = append(segs, "{}")
		case strings.Contains(seg, hole):
			return "", UnmatchedDynamicURL
		default:
			segs = append(segs, seg)
		}
	}
	return "/" + strings.Join(segs, "/"), ""
}

// collectBindings reads identifiers bound once to literal strings in a file:
// JavaScript/TypeScript declarators, Python assignments, Go const/var/short
// declarations, Java variable declarators, and Kotlin properties. A name bound
// twice to different values is dropped.
func collectBindings(root codeintel.Node, lang string) bindings {
	b := bindings{}
	conflict := map[string]bool{}
	ev := &evaluator{lang: lang, binds: b}
	type pair struct{ name, val codeintel.Node }
	var pairs []pair
	walk(root, func(n codeintel.Node) {
		switch n.Type() {
		case "variable_declarator": // JS/TS, Java
			if name := n.Field("name"); name.Type() == "identifier" {
				pairs = append(pairs, pair{name, n.Field("value")})
			}
		case "assignment": // Python
			if l := n.Field("left"); l.Type() == "identifier" {
				pairs = append(pairs, pair{l, n.Field("right")})
			}
		case "const_spec", "var_spec": // Go
			names := n.Field("name")
			vals := n.Field("value")
			if names.Type() == "identifier" && !vals.IsZero() {
				if c := vals.Children(); len(c) > 0 {
					pairs = append(pairs, pair{names, c[0]})
				}
			}
		case "short_var_declaration":
			l, r := n.Field("left").Children(), n.Field("right").Children()
			if len(l) == 1 && len(r) == 1 && l[0].Type() == "identifier" {
				pairs = append(pairs, pair{l[0], r[0]})
			}
		case "property_declaration": // Kotlin
			vd := n.FirstChild("variable_declaration")
			name := vd.FirstChild("simple_identifier")
			var val codeintel.Node
			for _, c := range n.Children() {
				if c.Type() != "variable_declaration" && c.Type() != "binding_pattern_kind" && c.Type() != "modifiers" {
					val = c
				}
			}
			if !name.IsZero() && !val.IsZero() {
				pairs = append(pairs, pair{name, val})
			}
		}
	})
	// Two passes let a binding refer to an earlier binding.
	for pass := 0; pass < 2; pass++ {
		for _, p := range pairs {
			if p.val.IsZero() || conflict[p.name.Text()] {
				continue
			}
			s, ok := ev.literalOf(p.val)
			if !ok {
				continue
			}
			if prev, seen := b[p.name.Text()]; seen && prev != s {
				delete(b, p.name.Text())
				conflict[p.name.Text()] = true
				continue
			}
			b[p.name.Text()] = s
		}
	}
	return b
}

// walk visits n and its named descendants in source order.
func walk(n codeintel.Node, fn func(codeintel.Node)) {
	if n.IsZero() {
		return
	}
	fn(n)
	for _, c := range n.Children() {
		walk(c, fn)
	}
}
