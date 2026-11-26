package contracts

import (
	"path"
	"regexp"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// Express and NestJS providers, and fetch/axios consumers (REQ-104, REQ-201,
// REQ-203). Derived from each library's documented API.

var (
	jsVerbs      = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true, "all": true}
	nestVerbs    = map[string]string{"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE", "Head": "HEAD", "Options": "OPTIONS", "All": MethodAny}
	routerishRe  = regexp.MustCompile(`(?i)(app|router|route|server|api)`)
	axiosMethods = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true, "request": true}
)

func jsProviders(f *fileCtx) []Contract {
	var out []Contract
	if f.imports("express") {
		for _, m := range f.matches("providers") {
			name, recv, args, call := m.Get("method").Text(), m.Get("recv"), m.Get("args").Children(), m.Get("call")
			if !jsVerbs[name] {
				continue
			}
			var p string
			base := recv
			if recv.Type() == "call_expression" {
				// app.route('/book').get(h).post(h)
				fn := recv.Field("function")
				for fn.Type() == "member_expression" && fn.Field("property").Text() != "route" && fn.Field("object").Type() == "call_expression" {
					fn = fn.Field("object").Field("function")
				}
				if fn.Type() != "member_expression" || fn.Field("property").Text() != "route" {
					continue
				}
				ra := fn.Parent().Field("arguments").Children()
				if len(ra) == 0 {
					continue
				}
				s, ok := f.ev.literalOf(ra[0])
				if !ok {
					continue
				}
				p, base = s, fn.Field("object")
			} else {
				if len(args) < 2 {
					continue // a route needs a path and a handler
				}
				s, ok := f.ev.literalOf(args[0])
				if !ok {
					continue
				}
				p = s
			}
			if !strings.HasPrefix(p, "/") {
				continue
			}
			prefix, unknown, ok := jsPrefix(f, base, 0)
			if !ok {
				continue
			}
			out = append(out, f.provider(call.Line(), "express", name, joinPath(prefix, p), unknown))
		}
	}
	if f.imports("@nestjs/common") {
		out = append(out, nestProviders(f)...)
	}
	return out
}

// jsDeclared returns the initializer of `const name = ...` in the file.
func jsDeclared(f *fileCtx, name string) codeintel.Node {
	var v codeintel.Node
	walk(f.pf.Root(), func(n codeintel.Node) {
		if v.IsZero() && n.Type() == "variable_declarator" && n.Field("name").Text() == name {
			v = n.Field("value")
		}
	})
	return v
}

// jsPrefix resolves an Express app or router's mount prefix. ok=false means
// the receiver is not a router at all.
func jsPrefix(f *fileCtx, recv codeintel.Node, depth int) (prefix string, unknown, ok bool) {
	if depth > 6 || recv.Type() != "identifier" {
		return "", true, recv.Type() == "member_expression" && routerishRe.MatchString(recv.Text())
	}
	name := recv.Text()
	init := jsDeclared(f, name)
	if init.Type() == "call_expression" {
		fn := init.Field("function")
		switch {
		case fn.Text() == "express":
			return "", false, true
		case fn.Text() == "Router" || (fn.Type() == "member_expression" && fn.Field("property").Text() == "Router"):
			if parent, p, found := jsMount(f, name, depth); found {
				return joinPath(parent, p), false, true
			}
			return "", true, true
		}
	}
	return "", true, routerishRe.MatchString(name)
}

// jsMount finds X.use('/p', ..., name) and returns X's prefix and /p.
func jsMount(f *fileCtx, name string, depth int) (parent, p string, found bool) {
	walk(f.pf.Root(), func(n codeintel.Node) {
		if found || n.Type() != "call_expression" {
			return
		}
		fn := n.Field("function")
		if fn.Type() != "member_expression" || fn.Field("property").Text() != "use" {
			return
		}
		args := n.Field("arguments").Children()
		if len(args) < 2 {
			return
		}
		hit := false
		for _, a := range args[1:] {
			if a.Type() == "identifier" && a.Text() == name {
				hit = true
			}
		}
		s, ok := f.ev.literalOf(args[0])
		if !hit || !ok {
			return
		}
		par, unknown, rok := jsPrefix(f, fn.Field("object"), depth+1)
		if !rok || unknown {
			return
		}
		parent, p, found = par, s, true
	})
	return parent, p, found
}

// jsDecoratorCall returns a decorator's call name and arguments.
func jsDecoratorCall(d codeintel.Node) (string, []codeintel.Node) {
	c := d.FirstChild("call_expression")
	if c.IsZero() {
		return d.FirstChild("").Text(), nil
	}
	return c.Field("function").Text(), c.Field("arguments").Children()
}

// nestPath reads a decorator's path argument: a string or {path: '...'}.
func nestPath(f *fileCtx, args []codeintel.Node) (string, bool) {
	if len(args) == 0 {
		return "", true
	}
	if args[0].Type() == "object" {
		if v := objectValue(args[0], "path"); !v.IsZero() {
			return f.ev.literalOf(v)
		}
		return "", true
	}
	return f.ev.literalOf(args[0])
}

func nestProviders(f *fileCtx) []Contract {
	var out []Contract
	walk(f.pf.Root(), func(n codeintel.Node) {
		if n.Type() != "class_declaration" {
			return
		}
		decorators := []codeintel.Node{}
		for _, c := range n.Children() {
			if c.Type() == "decorator" {
				decorators = append(decorators, c)
			}
		}
		if p := n.Parent(); p.Type() == "export_statement" {
			for _, c := range p.Children() {
				if c.Type() == "decorator" {
					decorators = append(decorators, c)
				}
			}
		}
		prefix, isController := "", false
		for _, d := range decorators {
			if name, args := jsDecoratorCall(d); name == "Controller" {
				s, ok := nestPath(f, args)
				if !ok {
					return
				}
				prefix, isController = s, true
			}
		}
		if !isController {
			return
		}
		var pending []codeintel.Node
		for _, c := range n.Field("body").Children() {
			switch c.Type() {
			case "decorator":
				pending = append(pending, c)
			case "method_definition":
				for _, d := range pending {
					name, args := jsDecoratorCall(d)
					meth, ok := nestVerbs[name]
					if !ok {
						continue
					}
					if p, ok := nestPath(f, args); ok {
						out = append(out, f.provider(d.Line(), "nestjs", meth, joinPath(prefix, p), false))
					}
				}
				pending = nil
			default:
				pending = nil
			}
		}
	})
	return out
}

// objectValue returns the value of key in an object literal.
func objectValue(obj codeintel.Node, key string) codeintel.Node {
	for _, p := range obj.Children() {
		if p.Type() != "pair" {
			continue
		}
		k := strings.Trim(p.Field("key").Text(), `"'`)
		if k == key {
			return p.Field("value")
		}
	}
	return codeintel.Node{}
}

type axiosInstance struct {
	base  string
	known bool
}

func jsConsumers(f *fileCtx) []Contract {
	hasAxios := f.imports("axios")
	instances := map[string]axiosInstance{}
	if hasAxios {
		walk(f.pf.Root(), func(n codeintel.Node) {
			if n.Type() != "variable_declarator" {
				return
			}
			v := n.Field("value")
			if v.Type() != "call_expression" || v.Field("function").Text() != "axios.create" {
				return
			}
			inst := axiosInstance{known: true}
			if a := v.Field("arguments").Children(); len(a) > 0 && a[0].Type() == "object" {
				if b := objectValue(a[0], "baseURL"); !b.IsZero() {
					inst.base, inst.known = f.ev.literalOf(b)
				}
			}
			instances[n.Field("name").Text()] = inst
		})
	}
	imported := jsImportedAxiosInstances(f)
	var out []Contract
	for _, m := range f.matches("consumers") {
		fn, args, call := m.Get("function"), m.Get("args").Children(), m.Get("call")
		switch {
		case fn.Text() == "fetch" || fn.Text() == "window.fetch" || fn.Text() == "globalThis.fetch":
			if len(args) == 0 {
				continue
			}
			method, computed := "GET", false
			if len(args) > 1 && args[1].Type() == "object" {
				if v := objectValue(args[1], "method"); !v.IsZero() {
					s, ok := f.ev.literalOf(v)
					method, computed = s, !ok
				}
			}
			out = append(out, f.consumer(call.Line(), "fetch", method, computed, f.ev.eval(args[0], 0)))
		case hasAxios && fn.Text() == "axios":
			if c, ok := axiosConfigCall(f, call, args, axiosInstance{known: true}); ok {
				out = append(out, c)
			}
		case fn.Type() == "member_expression":
			obj, prop := fn.Field("object").Text(), fn.Field("property").Text()
			if !axiosMethods[prop] {
				continue
			}
			var inst axiosInstance
			switch {
			case hasAxios && obj == "axios":
				inst = axiosInstance{known: true}
			case isInstance(instances, obj):
				inst = instances[obj]
			case imported[obj]:
				inst = axiosInstance{known: false} // created in another file: base unknown
			default:
				continue
			}
			if prop == "request" {
				if c, ok := axiosConfigCall(f, call, args, inst); ok {
					out = append(out, c)
				}
				continue
			}
			if len(args) == 0 {
				continue
			}
			u := withBase(inst.base, inst.known, f.ev.eval(args[0], 0))
			out = append(out, f.consumer(call.Line(), "axios", prop, false, u))
		}
	}
	return out
}

func isInstance(m map[string]axiosInstance, name string) bool {
	_, ok := m[name]
	return ok
}

// axiosConfigCall handles axios(config), axios(url, config), and
// instance.request(config).
func axiosConfigCall(f *fileCtx, call codeintel.Node, args []codeintel.Node, inst axiosInstance) (Contract, bool) {
	if len(args) == 0 {
		return Contract{}, false
	}
	var urlNode, cfg codeintel.Node
	if args[0].Type() == "object" {
		cfg, urlNode = args[0], objectValue(args[0], "url")
	} else {
		urlNode = args[0]
		if len(args) > 1 && args[1].Type() == "object" {
			cfg = args[1]
		}
	}
	method, computed := "GET", false
	if !cfg.IsZero() {
		if v := objectValue(cfg, "method"); !v.IsZero() {
			s, ok := f.ev.literalOf(v)
			method, computed = s, !ok
		}
		if b := objectValue(cfg, "baseURL"); !b.IsZero() {
			inst.base, inst.known = f.ev.literalOf(b)
		}
	}
	u := unknown
	if !urlNode.IsZero() {
		u = f.ev.eval(urlNode, 0)
	}
	return f.consumer(call.Line(), "axios", method, computed, withBase(inst.base, inst.known, u)), true
}

// jsImportedAxiosInstances returns identifiers imported from a relative module
// of the member that calls axios.create.
func jsImportedAxiosInstances(f *fileCtx) map[string]bool {
	out := map[string]bool{}
	dir := path.Dir(f.pf.Path())
	walk(f.pf.Root(), func(n codeintel.Node) {
		if n.Type() != "import_statement" {
			return
		}
		mod, ok := f.ev.literalOf(n.Field("source"))
		if !ok || !strings.HasPrefix(mod, ".") {
			return
		}
		if !jsModuleCreatesAxios(f, path.Join(dir, mod)) {
			return
		}
		walk(n, func(c codeintel.Node) {
			switch c.Type() {
			case "import_clause":
				for _, id := range c.Children() {
					if id.Type() == "identifier" {
						out[id.Text()] = true
					}
				}
			case "import_specifier":
				name := c.Field("alias")
				if name.IsZero() {
					name = c.Field("name")
				}
				out[name.Text()] = true
			}
		})
	})
	return out
}

func jsModuleCreatesAxios(f *fileCtx, mod string) bool {
	for _, ext := range []string{"", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", "/index.ts", "/index.js"} {
		if b, err := readMemberFile(f.ops, mod+ext); err == nil {
			return strings.Contains(string(b), "axios.create")
		}
	}
	return false
}
