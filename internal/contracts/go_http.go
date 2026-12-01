package contracts

import (
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// Go net/http, chi, gin, and echo providers, and net/http client consumers
// (REQ-102, REQ-201). Derived from each framework's documented routing API.

var (
	chiMethods  = map[string]string{"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE", "Head": "HEAD", "Options": "OPTIONS", "Connect": "CONNECT", "Trace": "TRACE", "Handle": MethodAny, "HandleFunc": MethodAny}
	ginMethods  = map[string]string{"GET": "GET", "POST": "POST", "PUT": "PUT", "PATCH": "PATCH", "DELETE": "DELETE", "HEAD": "HEAD", "OPTIONS": "OPTIONS", "CONNECT": "CONNECT", "TRACE": "TRACE", "Any": MethodAny}
	goCtorNames = map[string]bool{"NewRouter": true, "NewMux": true, "NewServeMux": true, "New": true, "Default": true}
)

func goFramework(f *fileCtx) string {
	switch {
	case f.imports("github.com/go-chi/chi"):
		return "chi"
	case f.imports("github.com/gin-gonic/gin"):
		return "gin"
	case f.imports("github.com/labstack/echo"):
		return "echo"
	case f.imports(`"net/http"`):
		return "net/http"
	}
	return ""
}

func goProviders(f *fileCtx) []Contract {
	fw := goFramework(f)
	if fw == "" {
		return nil
	}
	var out []Contract
	for _, m := range f.matches("providers") {
		name, recv, args, call := m.Get("method").Text(), m.Get("recv"), m.Get("args").Children(), m.Get("call")
		framework, method := fw, ""
		var pathArg int // every case below sets it or skips the match
		switch {
		case recv.Text() == "http" && name != "HandleFunc" && name != "Handle":
			continue // http.Get and friends are client calls
		case recv.Text() == "http" && (name == "HandleFunc" || name == "Handle"):
			framework, method, pathArg = "net/http", MethodAny, 0
		case fw == "net/http" && (name == "HandleFunc" || name == "Handle"):
			method, pathArg = MethodAny, 0
		case fw == "chi" && chiMethods[name] != "":
			method, pathArg = chiMethods[name], 0
		case fw == "chi" && (name == "Method" || name == "MethodFunc"):
			pathArg = 1
		case (fw == "gin" || fw == "echo") && ginMethods[name] != "":
			method, pathArg = ginMethods[name], 0
		case (fw == "gin" && name == "Handle") || (fw == "echo" && name == "Add"):
			pathArg = 1
		default:
			continue
		}
		if pathArg >= len(args) {
			continue
		}
		if method == "" {
			m, ok := goMethodValue(f, args[0])
			if !ok {
				continue
			}
			method = m
		}
		p, ok := f.ev.literalOf(args[pathArg])
		if !ok {
			continue
		}
		if framework == "net/http" {
			// Go 1.22 patterns: "[METHOD ][HOST]/path".
			if sp := strings.IndexByte(p, ' '); sp > 0 {
				method, p = strings.TrimSpace(p[:sp]), strings.TrimSpace(p[sp+1:])
			}
			if i := strings.IndexByte(p, '/'); i > 0 {
				p = p[i:]
			}
		}
		if !strings.HasPrefix(p, "/") {
			continue
		}
		prefix, unknown := goPrefix(f, recv, call, 0)
		out = append(out, f.provider(call.Line(), framework, method, joinPath(prefix, p), unknown))
	}
	return out
}

// goMethodValue reads a method from a literal or an http.MethodX constant.
func goMethodValue(f *fileCtx, n codeintel.Node) (string, bool) {
	if s, ok := f.ev.literalOf(n); ok {
		return s, true
	}
	t := n.Text()
	if strings.HasPrefix(t, "http.Method") {
		return strings.ToUpper(strings.TrimPrefix(t, "http.Method")), true
	}
	return "", false
}

// goPrefix resolves the mount prefix of a router receiver from literals in the
// same file. unknown is true when the router comes from outside the file (a
// parameter, field, or returned router mounted elsewhere) (REQ-107).
func goPrefix(f *fileCtx, recv, at codeintel.Node, depth int) (string, bool) {
	if depth > 8 {
		return "", true
	}
	if recv.Type() != "identifier" {
		return "", true // s.router, getRouter(): defined elsewhere
	}
	name := recv.Text()
	if name == "http" {
		return "", false
	}
	for fn := enclosingGoFunc(at); !fn.IsZero(); fn = enclosingGoFunc(fn) {
		if goHasParam(fn, name) {
			// A closure parameter of r.Route("/p", func(r chi.Router)) or
			// r.Group(func(r chi.Router)) inherits the parent's prefix.
			if fn.Type() == "func_literal" {
				if call := fn.Parent().Parent(); call.Type() == "call_expression" {
					sel := call.Field("function")
					if sel.Type() == "selector_expression" {
						parent, unknown := goPrefix(f, sel.Field("operand"), call, depth+1)
						switch sel.Field("field").Text() {
						case "Route":
							if a := call.Field("arguments").Children(); len(a) > 0 {
								if p, ok := f.ev.literalOf(a[0]); ok {
									return joinPath(parent, p), unknown
								}
							}
							return "", true
						case "Group":
							return parent, unknown
						}
					}
				}
			}
			return "", true
		}
		if rhs := goAssignment(fn.Field("body"), name); !rhs.IsZero() {
			return goRouterPrefix(f, rhs, name, fn, depth)
		}
	}
	// Package-level var.
	root := at
	for !root.Parent().IsZero() {
		root = root.Parent()
	}
	for _, c := range root.Children() {
		if c.Type() == "var_declaration" {
			if rhs := goAssignment(c, name); !rhs.IsZero() {
				return goRouterPrefix(f, rhs, name, codeintel.Node{}, depth)
			}
		}
	}
	return "", true
}

// goRouterPrefix resolves the prefix of a router assigned from rhs.
func goRouterPrefix(f *fileCtx, rhs codeintel.Node, name string, fn codeintel.Node, depth int) (string, bool) {
	if rhs.Type() != "call_expression" {
		return "", true
	}
	sel := rhs.Field("function")
	if sel.Type() != "selector_expression" {
		return "", true
	}
	field := sel.Field("field").Text()
	switch {
	case goCtorNames[field] && sel.Field("operand").Type() == "identifier":
		// A router constructed here: its prefix is where it is mounted.
		if p, ok := goMountPrefix(f, name, fn, depth); ok {
			return p, false
		}
		if !fn.IsZero() && goReturns(fn, name) {
			return "", true // returned to a caller that mounts it
		}
		return "", false
	case field == "Group" || field == "Route":
		parent, unknown := goPrefix(f, sel.Field("operand"), rhs, depth+1)
		if a := rhs.Field("arguments").Children(); len(a) > 0 {
			if p, ok := f.ev.literalOf(a[0]); ok {
				return joinPath(parent, p), unknown
			}
			if field == "Group" && a[0].Type() == "func_literal" {
				return parent, unknown
			}
		}
		return "", true
	case field == "With" || field == "Use":
		return goPrefix(f, sel.Field("operand"), rhs, depth+1)
	}
	return "", true
}

// goMountPrefix finds X.Mount("/p", name) or X.Mount("/p", fnName()) in the
// file and returns X's prefix joined with /p.
func goMountPrefix(f *fileCtx, name string, fn codeintel.Node, depth int) (string, bool) {
	fnName := ""
	if !fn.IsZero() && fn.Type() == "function_declaration" {
		fnName = fn.Field("name").Text()
	}
	var found string
	ok := false
	walk(f.pf.Root(), func(n codeintel.Node) {
		if ok || n.Type() != "call_expression" {
			return
		}
		sel := n.Field("function")
		if sel.Type() != "selector_expression" || sel.Field("field").Text() != "Mount" {
			return
		}
		a := n.Field("arguments").Children()
		if len(a) < 2 {
			return
		}
		target := a[1]
		hit := target.Type() == "identifier" && target.Text() == name && (fn.IsZero() || within(n, fn))
		if !hit && fnName != "" && target.Type() == "call_expression" && target.Field("function").Text() == fnName {
			hit = true
		}
		if !hit {
			return
		}
		p, lok := f.ev.literalOf(a[0])
		if !lok {
			return
		}
		parent, unknown := goPrefix(f, sel.Field("operand"), n, depth+1)
		if unknown {
			return
		}
		found, ok = joinPath(parent, p), true
	})
	return found, ok
}

func within(n, outer codeintel.Node) bool {
	return n.StartByte() >= outer.StartByte() && n.EndByte() <= outer.EndByte()
}

func enclosingGoFunc(n codeintel.Node) codeintel.Node {
	for a := n.Parent(); !a.IsZero(); a = a.Parent() {
		switch a.Type() {
		case "function_declaration", "method_declaration", "func_literal":
			return a
		}
	}
	return codeintel.Node{}
}

func goHasParam(fn codeintel.Node, name string) bool {
	params := fn.Field("parameters")
	for _, p := range params.Children() {
		for _, c := range p.Children() {
			if c.Type() == "identifier" && c.Text() == name {
				return true
			}
		}
	}
	if recv := fn.Field("receiver"); !recv.IsZero() {
		for _, p := range recv.Children() {
			if n := p.Field("name"); n.Text() == name {
				return true
			}
		}
	}
	return false
}

// goAssignment returns the right-hand side of the first assignment to name in
// scope (not descending into nested functions).
func goAssignment(scope codeintel.Node, name string) codeintel.Node {
	var rhs codeintel.Node
	var visit func(n codeintel.Node)
	visit = func(n codeintel.Node) {
		if !rhs.IsZero() || n.IsZero() {
			return
		}
		switch n.Type() {
		case "func_literal":
			return
		case "short_var_declaration", "assignment_statement":
			l, r := n.Field("left").Children(), n.Field("right").Children()
			for i, id := range l {
				if id.Type() == "identifier" && id.Text() == name && i < len(r) {
					rhs = r[i]
					return
				}
			}
		case "var_spec":
			if n.Field("name").Text() == name {
				if v := n.Field("value").Children(); len(v) > 0 {
					rhs = v[0]
					return
				}
			}
		}
		for _, c := range n.Children() {
			visit(c)
		}
	}
	visit(scope)
	return rhs
}

// goReturns reports whether fn returns the identifier name.
func goReturns(fn codeintel.Node, name string) bool {
	found := false
	walk(fn.Field("body"), func(n codeintel.Node) {
		if n.Type() == "return_statement" {
			for _, c := range n.Children() {
				for _, e := range c.Children() {
					if e.Type() == "identifier" && e.Text() == name {
						found = true
					}
				}
				if c.Type() == "identifier" && c.Text() == name {
					found = true
				}
			}
		}
	})
	return found
}

func goConsumers(f *fileCtx) []Contract {
	if !f.imports(`"net/http"`) {
		return nil
	}
	var out []Contract
	for _, m := range f.matches("consumers") {
		if m.Get("recv").Text() != "http" {
			continue
		}
		args, call := m.Get("args").Children(), m.Get("call")
		var method string
		var urlArg int // every case below sets it or skips the match
		methodArg := -1
		switch name := m.Get("method").Text(); name {
		case "Get", "Head", "Post":
			method, urlArg = strings.ToUpper(name), 0
		case "PostForm":
			method, urlArg = "POST", 0
		case "NewRequest":
			methodArg, urlArg = 0, 1
		case "NewRequestWithContext":
			methodArg, urlArg = 1, 2
		default:
			continue
		}
		if urlArg >= len(args) {
			continue
		}
		computed := false
		if methodArg >= 0 {
			mm, ok := goMethodValue(f, args[methodArg])
			method, computed = mm, !ok
		}
		out = append(out, f.consumer(call.Line(), "net/http", method, computed, f.ev.eval(args[urlArg], 0)))
	}
	return out
}
