package codeintel

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"
)

// metricsProfile names the per-language AST node kinds the metrics walker counts.
// control kinds are both a cyclomatic branch and a nesting level; caseKind kinds
// are branches only. The func hooks handle language-specific boolean operators,
// field access (for LCOM), and error-handling patterns.
type metricsProfile struct {
	control      map[string]bool // a cyclomatic branch AND a nesting level
	nestOnly     map[string]bool // a nesting level but not a branch (switch/try/with)
	caseKind     map[string]bool // a branch only (case/except clauses)
	countBoolOp  func(n *gts.Node, p *parsed) bool
	paramsField  string
	paramKind    map[string]bool
	primitives   map[string]bool
	detectFields func(n *gts.Node, p *parsed, out map[string]bool)
	detectErrors func(n *gts.Node, p *parsed, out map[string]bool)
	// funcName and paramsOf override the "name" and paramsField lookups for
	// grammars whose function name or parameters are nested (C declarators)
	// or unfielded (Kotlin).
	funcName func(n *gts.Node, p *parsed) string
	paramsOf func(n *gts.Node, p *parsed) *gts.Node
}

// binaryBoolOp reports a C-style && / || binary expression (Go, JS, TS).
func binaryBoolOp(kind string) func(*gts.Node, *parsed) bool {
	return func(n *gts.Node, p *parsed) bool {
		if n.Type(p.lang.Grammar) != kind {
			return false
		}
		if op := n.ChildByFieldName("operator", p.lang.Grammar); op != nil {
			s := op.Text(p.src)
			return s == "&&" || s == "||"
		}
		return false
	}
}

// selfFieldAccess collects `<self>.<field>` member accesses whose receiver is one
// of the given identifiers (self / this), for LCOM cohesion.
func selfFieldAccess(memberKind, propField string, selves map[string]bool) func(*gts.Node, *parsed, map[string]bool) {
	return func(n *gts.Node, p *parsed, out map[string]bool) {
		if n.Type(p.lang.Grammar) != memberKind {
			return
		}
		obj := n.ChildByFieldName("object", p.lang.Grammar)
		prop := n.ChildByFieldName(propField, p.lang.Grammar)
		if obj != nil && prop != nil && selves[obj.Text(p.src)] {
			out[prop.Text(p.src)] = true
		}
	}
}

var metricsProfiles = map[string]metricsProfile{
	"go": {
		control:     toSet([]string{"if_statement", "for_statement"}),
		nestOnly:    toSet([]string{"expression_switch_statement", "type_switch_statement", "select_statement"}),
		caseKind:    toSet([]string{"expression_case", "type_case", "communication_case"}),
		countBoolOp: binaryBoolOp("binary_expression"),
		paramsField: "parameters",
		paramKind:   toSet([]string{"parameter_declaration"}),
		primitives:  toSet([]string{"int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "byte", "rune", "float32", "float64", "string", "bool", "error"}),
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			// `_ = f()` / `_, _ = f()` discards a (possibly error) return.
			if n.Type(p.lang.Grammar) == "assignment_statement" {
				if left := n.ChildByFieldName("left", p.lang.Grammar); left != nil && strings.Contains(left.Text(p.src), "_") {
					out["ignored_error"] = true
				}
			}
		},
	},
	"python": {
		control:  toSet([]string{"if_statement", "for_statement", "while_statement", "elif_clause"}),
		nestOnly: toSet([]string{"with_statement", "try_statement"}),
		caseKind: toSet([]string{"except_clause", "case_clause", "conditional_expression"}),
		countBoolOp: func(n *gts.Node, p *parsed) bool {
			return n.Type(p.lang.Grammar) == "boolean_operator"
		},
		paramsField:  "parameters",
		paramKind:    toSet([]string{"identifier", "typed_parameter", "default_parameter", "typed_default_parameter"}),
		primitives:   toSet([]string{"int", "float", "str", "bool", "bytes"}),
		detectFields: selfFieldAccess("attribute", "attribute", map[string]bool{"self": true}),
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			// A bare `except:` with no exception type.
			if n.Type(p.lang.Grammar) == "except_clause" && n.NamedChildCount() > 0 {
				if first := n.NamedChild(0); first != nil && first.Type(p.lang.Grammar) == "block" {
					out["bare_except"] = true
				}
			}
		},
	},
	"javascript": jsMetricsProfile(),
	"typescript": jsMetricsProfile(),
	"tsx":        jsMetricsProfile(),
	"java": {
		control:      toSet([]string{"if_statement", "for_statement", "enhanced_for_statement", "while_statement", "do_statement", "catch_clause"}),
		nestOnly:     toSet([]string{"switch_expression", "try_statement", "try_with_resources_statement"}),
		caseKind:     toSet([]string{"switch_label", "ternary_expression"}),
		countBoolOp:  binaryBoolOp("binary_expression"),
		paramsField:  "parameters",
		paramKind:    toSet([]string{"formal_parameter", "spread_parameter"}),
		primitives:   toSet([]string{"int", "long", "short", "byte", "float", "double", "boolean", "char", "String"}),
		detectFields: memberAccess("field_access", "object", "field", map[string]bool{"this": true}),
		detectErrors: emptyBlock("catch_clause", "body", "empty_catch"),
	},
	"kotlin": {
		control:  toSet([]string{"if_expression", "for_statement", "while_statement", "do_while_statement", "catch_block"}),
		nestOnly: toSet([]string{"when_expression", "try_expression"}),
		caseKind: toSet([]string{"when_entry", "elvis_expression"}),
		countBoolOp: func(n *gts.Node, p *parsed) bool {
			t := n.Type(p.lang.Grammar)
			return t == "conjunction_expression" || t == "disjunction_expression"
		},
		paramKind:  toSet([]string{"parameter"}),
		primitives: toSet([]string{"Int", "Long", "Short", "Byte", "Float", "Double", "Boolean", "Char", "String"}),
		funcName: func(n *gts.Node, p *parsed) string {
			if c := childByField(n, "@simple_identifier", p.lang); c != nil {
				return c.Text(p.src)
			}
			return ""
		},
		paramsOf: func(n *gts.Node, p *parsed) *gts.Node {
			return childByField(n, "@function_value_parameters", p.lang)
		},
		detectFields: func(n *gts.Node, p *parsed, out map[string]bool) {
			// this.field
			if n.Type(p.lang.Grammar) != "navigation_expression" || n.NamedChildCount() != 2 {
				return
			}
			recv, suffix := n.NamedChild(0), n.NamedChild(1)
			if recv.Type(p.lang.Grammar) == "this_expression" {
				if id := childByField(suffix, "@simple_identifier", p.lang); id != nil {
					out[id.Text(p.src)] = true
				}
			}
		},
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			if n.Type(p.lang.Grammar) == "catch_block" && childByField(n, "@statements", p.lang) == nil {
				out["empty_catch"] = true
			}
		},
	},
	"rust": {
		control:      toSet([]string{"if_expression", "for_expression", "while_expression", "loop_expression"}),
		nestOnly:     toSet([]string{"match_expression"}),
		caseKind:     toSet([]string{"match_arm"}),
		countBoolOp:  binaryBoolOp("binary_expression"),
		paramsField:  "parameters",
		paramKind:    toSet([]string{"parameter"}),
		primitives:   toSet([]string{"i8", "i16", "i32", "i64", "i128", "isize", "u8", "u16", "u32", "u64", "u128", "usize", "f32", "f64", "bool", "char", "&str", "String"}),
		detectFields: memberAccess("field_expression", "value", "field", map[string]bool{"self": true}),
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			// .unwrap() / .expect() panic on the error path.
			if n.Type(p.lang.Grammar) == "field_expression" {
				if f := n.ChildByFieldName("field", p.lang.Grammar); f != nil {
					if name := f.Text(p.src); name == "unwrap" || name == "expect" {
						out["unwrap"] = true
					}
				}
			}
		},
	},
	"c":    cMetricsProfile(false),
	"cpp":  cMetricsProfile(true),
	"bash": bashMetricsProfile(),
}

// bashMetricsProfile counts Bash branches: if, elif, and loops nest; a case
// statement nests and each of its items is a branch; && and || in a command
// list or a [[ ]] test are boolean operators. Bash functions declare no
// parameters.
func bashMetricsProfile() metricsProfile {
	return metricsProfile{
		control:  toSet([]string{"if_statement", "elif_clause", "for_statement", "c_style_for_statement", "while_statement"}),
		nestOnly: toSet([]string{"case_statement"}),
		caseKind: toSet([]string{"case_item"}),
		countBoolOp: func(n *gts.Node, p *parsed) bool {
			if t := n.Type(p.lang.Grammar); t != "list" && t != "binary_expression" {
				return false
			}
			for i := 0; i < int(n.ChildCount()); i++ {
				if op := n.Child(i).Type(p.lang.Grammar); op == "&&" || op == "||" {
					return true
				}
			}
			return false
		},
	}
}

// memberAccess collects `<self>.<field>` accesses for LCOM cohesion, for
// grammars whose member node names its receiver and member fields.
func memberAccess(memberKind, objField, propField string, selves map[string]bool) func(*gts.Node, *parsed, map[string]bool) {
	return func(n *gts.Node, p *parsed, out map[string]bool) {
		if n.Type(p.lang.Grammar) != memberKind {
			return
		}
		obj := n.ChildByFieldName(objField, p.lang.Grammar)
		prop := n.ChildByFieldName(propField, p.lang.Grammar)
		if obj != nil && prop != nil && selves[obj.Text(p.src)] {
			out[prop.Text(p.src)] = true
		}
	}
}

// emptyBlock reports kind nodes whose field block has no named children.
func emptyBlock(kind, field, pattern string) func(*gts.Node, *parsed, map[string]bool) {
	return func(n *gts.Node, p *parsed, out map[string]bool) {
		if n.Type(p.lang.Grammar) == kind {
			if body := n.ChildByFieldName(field, p.lang.Grammar); body != nil && body.NamedChildCount() == 0 {
				out[pattern] = true
			}
		}
	}
}

// cDeclarator descends a C/C++ function definition's declarator chain to its
// function_declarator.
func cDeclarator(fn *gts.Node, p *parsed) *gts.Node {
	d := fn.ChildByFieldName("declarator", p.lang.Grammar)
	for d != nil && d.Type(p.lang.Grammar) != "function_declarator" {
		next := d.ChildByFieldName("declarator", p.lang.Grammar)
		if next == nil && d.NamedChildCount() > 0 {
			next = d.NamedChild(0) // reference_declarator has no field
		}
		d = next
	}
	return d
}

func cMetricsProfile(cpp bool) metricsProfile {
	control := []string{"if_statement", "for_statement", "while_statement", "do_statement"}
	nest := []string{"switch_statement"}
	if cpp {
		control = append(control, "for_range_loop", "catch_clause")
		nest = append(nest, "try_statement")
	}
	prof := metricsProfile{
		control:     toSet(control),
		nestOnly:    toSet(nest),
		caseKind:    toSet([]string{"case_statement", "conditional_expression"}),
		countBoolOp: binaryBoolOp("binary_expression"),
		paramKind:   toSet([]string{"parameter_declaration", "optional_parameter_declaration"}),
		primitives:  toSet([]string{"int", "long", "short", "char", "float", "double", "bool", "unsigned", "size_t"}),
		funcName: func(n *gts.Node, p *parsed) string {
			d := cDeclarator(n, p)
			if d == nil {
				return ""
			}
			name := d.ChildByFieldName("declarator", p.lang.Grammar)
			if name != nil && name.Type(p.lang.Grammar) == "qualified_identifier" {
				name = name.ChildByFieldName("name", p.lang.Grammar)
			}
			if name == nil {
				return ""
			}
			return name.Text(p.src)
		},
		paramsOf: func(n *gts.Node, p *parsed) *gts.Node {
			if d := cDeclarator(n, p); d != nil {
				return d.ChildByFieldName("parameters", p.lang.Grammar)
			}
			return nil
		},
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			// A called function's result discarded with a (void) cast.
			if n.Type(p.lang.Grammar) == "cast_expression" {
				if t := n.ChildByFieldName("type", p.lang.Grammar); t != nil && strings.TrimSpace(t.Text(p.src)) == "void" {
					out["ignored_error"] = true
				}
			}
		},
	}
	if cpp {
		prof.detectFields = memberAccess("field_expression", "argument", "field", map[string]bool{"this": true})
	}
	return prof
}

func jsMetricsProfile() metricsProfile {
	return metricsProfile{
		control:      toSet([]string{"if_statement", "for_statement", "for_in_statement", "while_statement", "do_statement", "catch_clause"}),
		nestOnly:     toSet([]string{"switch_statement", "try_statement"}),
		caseKind:     toSet([]string{"switch_case", "ternary_expression"}),
		countBoolOp:  binaryBoolOp("binary_expression"),
		paramsField:  "parameters",
		paramKind:    toSet([]string{"required_parameter", "optional_parameter", "identifier"}),
		primitives:   toSet([]string{"number", "string", "boolean", "bigint", "symbol"}),
		detectFields: selfFieldAccess("member_expression", "property", map[string]bool{"this": true}),
		detectErrors: func(n *gts.Node, p *parsed, out map[string]bool) {
			// An empty catch block: `catch (e) {}`.
			if n.Type(p.lang.Grammar) == "catch_clause" {
				if body := n.ChildByFieldName("body", p.lang.Grammar); body != nil && body.NamedChildCount() == 0 {
					out["empty_catch"] = true
				}
			}
		},
	}
}
