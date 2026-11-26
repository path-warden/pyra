package contracts

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// FastAPI, Flask, and Django providers, and requests/httpx consumers
// (REQ-103, REQ-201). Derived from each framework's documented routing API.

var pyVerbs = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true, "trace": true}

// pyArg returns the i-th positional argument (skipping keyword arguments).
func pyArg(args codeintel.Node, i int) codeintel.Node {
	n := 0
	for _, c := range args.Children() {
		if c.Type() == "keyword_argument" || c.Type() == "comment" {
			continue
		}
		if n == i {
			return c
		}
		n++
	}
	return codeintel.Node{}
}

// pyKwarg returns the value of keyword argument name.
func pyKwarg(args codeintel.Node, name string) codeintel.Node {
	for _, c := range args.Children() {
		if c.Type() == "keyword_argument" && c.Field("name").Text() == name {
			return c.Field("value")
		}
	}
	return codeintel.Node{}
}

// pyStrings reads a list of string literals, e.g. methods=["GET", "POST"].
func pyStrings(f *fileCtx, n codeintel.Node) ([]string, bool) {
	var out []string
	for _, c := range n.Children() {
		s, ok := f.ev.literalOf(c)
		if !ok {
			return nil, false
		}
		out = append(out, strings.ToUpper(s))
	}
	return out, len(out) > 0
}

func pythonProviders(f *fileCtx) []Contract {
	fastapi, flask := f.imports("fastapi"), f.imports("flask")
	if !fastapi && !flask {
		return nil
	}
	framework := "flask"
	if fastapi {
		framework = "fastapi"
	}
	var out []Contract
	for _, m := range f.matches("providers") {
		name, recv, args, call := m.Get("method").Text(), m.Get("recv"), m.Get("args"), m.Get("call")
		var methods []string
		switch {
		case pyVerbs[name]:
			methods = []string{strings.ToUpper(name)}
		case name == "route" || name == "api_route":
			methods = []string{"GET"}
			if v := pyKwarg(args, "methods"); !v.IsZero() {
				ms, ok := pyStrings(f, v)
				if !ok {
					continue
				}
				methods = ms
			}
		default:
			continue
		}
		pn := pyArg(args, 0)
		if pn.IsZero() {
			pn = pyKwarg(args, "path")
		}
		if pn.IsZero() {
			pn = pyKwarg(args, "rule")
		}
		p, ok := f.ev.literalOf(pn)
		if !ok || !strings.HasPrefix(p, "/") && p != "" {
			continue
		}
		prefix, unknown := pyPrefix(f, recv.Text(), 0)
		for _, meth := range methods {
			out = append(out, f.provider(call.Line(), framework, meth, joinPath(prefix, p), unknown))
		}
	}
	return out
}

// pyAssignedCall returns the call assigned to name anywhere in the file.
func pyAssignedCall(f *fileCtx, name string) codeintel.Node {
	var call codeintel.Node
	walk(f.pf.Root(), func(n codeintel.Node) {
		if !call.IsZero() || n.Type() != "assignment" {
			return
		}
		if n.Field("left").Type() == "identifier" && n.Field("left").Text() == name && n.Field("right").Type() == "call" {
			call = n.Field("right")
		}
	})
	return call
}

// pyCallee returns the last name of a call's function ("APIRouter" for
// fastapi.APIRouter(...)).
func pyCallee(call codeintel.Node) string {
	fn := call.Field("function")
	if fn.Type() == "attribute" {
		return fn.Field("attribute").Text()
	}
	return fn.Text()
}

// pyPrefix resolves the prefix of an app, APIRouter, or Blueprint from
// literals in the same file (REQ-107).
func pyPrefix(f *fileCtx, name string, depth int) (string, bool) {
	if depth > 6 {
		return "", true
	}
	call := pyAssignedCall(f, name)
	if call.IsZero() {
		return "", true
	}
	args := call.Field("arguments")
	switch pyCallee(call) {
	case "FastAPI", "Flask":
		return "", false
	case "APIRouter":
		own, _ := f.ev.literalOf(pyKwarg(args, "prefix"))
		parent, incl, ok := pyMount(f, name, "include_router", "prefix", depth)
		if !ok {
			return own, true
		}
		return joinPath(parent, incl, own), false
	case "Blueprint":
		own, _ := f.ev.literalOf(pyKwarg(args, "url_prefix"))
		parent, reg, ok := pyMount(f, name, "register_blueprint", "url_prefix", depth)
		if !ok {
			return own, true
		}
		if reg != "" {
			own = reg // register_blueprint(url_prefix=) overrides the blueprint's
		}
		return joinPath(parent, own), false
	}
	return "", true
}

// pyMount finds X.<method>(name, <kw>="...") and returns X's prefix and the
// keyword's literal.
func pyMount(f *fileCtx, name, method, kw string, depth int) (parent, prefix string, ok bool) {
	walk(f.pf.Root(), func(n codeintel.Node) {
		if ok || n.Type() != "call" {
			return
		}
		fn := n.Field("function")
		if fn.Type() != "attribute" || fn.Field("attribute").Text() != method {
			return
		}
		args := n.Field("arguments")
		if a := pyArg(args, 0); a.Text() != name {
			return
		}
		p := ""
		if v := pyKwarg(args, kw); !v.IsZero() {
			s, lok := f.ev.literalOf(v)
			if !lok {
				return
			}
			p = s
		}
		par, unknown := pyPrefix(f, fn.Field("object").Text(), depth+1)
		if unknown {
			return
		}
		parent, prefix, ok = par, p, true
	})
	return parent, prefix, ok
}

func pythonConsumers(f *fileCtx) []Contract {
	if !f.imports("requests", "httpx") {
		return nil
	}
	clients := pyClients(f)
	var out []Contract
	for _, m := range f.matches("consumers") {
		recv, name, args, call := m.Get("recv").Text(), m.Get("method").Text(), m.Get("args"), m.Get("call")
		base, isClient := clients[recv]
		if recv != "requests" && recv != "httpx" && !isClient {
			continue
		}
		framework := recv
		if isClient {
			framework = base.framework
		}
		var method string
		var urlNode codeintel.Node
		computed := false
		switch {
		case pyVerbs[name]:
			method, urlNode = strings.ToUpper(name), pyArg(args, 0)
		case name == "request":
			mn := pyArg(args, 0)
			if mn.IsZero() {
				mn = pyKwarg(args, "method")
			}
			s, ok := f.ev.literalOf(mn)
			method, computed = s, !ok
			urlNode = pyArg(args, 1)
		default:
			continue
		}
		if urlNode.IsZero() {
			urlNode = pyKwarg(args, "url")
		}
		u := f.ev.eval(urlNode, 0)
		if isClient {
			u = withBase(base.base, base.known, u)
		}
		out = append(out, f.consumer(call.Line(), framework, method, computed, u))
	}
	return out
}

type pyClient struct {
	framework string
	base      string
	known     bool
}

// pyClients finds requests.Session() and httpx.Client/AsyncClient(base_url=)
// instances bound in the file, by assignment or `with ... as name`.
func pyClients(f *fileCtx) map[string]pyClient {
	out := map[string]pyClient{}
	consider := func(name string, call codeintel.Node) {
		fn := call.Field("function")
		if fn.Type() != "attribute" {
			return
		}
		mod, cls := fn.Field("object").Text(), fn.Field("attribute").Text()
		switch {
		case mod == "requests" && cls == "Session":
			out[name] = pyClient{framework: "requests", known: true}
		case mod == "httpx" && (cls == "Client" || cls == "AsyncClient"):
			c := pyClient{framework: "httpx", known: true}
			if v := pyKwarg(call.Field("arguments"), "base_url"); !v.IsZero() {
				c.base, c.known = f.ev.literalOf(v)
			}
			out[name] = c
		}
	}
	walk(f.pf.Root(), func(n codeintel.Node) {
		switch n.Type() {
		case "assignment":
			if l, r := n.Field("left"), n.Field("right"); l.Type() == "identifier" && r.Type() == "call" {
				consider(l.Text(), r)
			}
		case "as_pattern":
			c := n.Children()
			if len(c) == 2 && c[0].Type() == "call" {
				consider(strings.TrimSpace(c[1].Text()), c[0])
			}
		}
	})
	return out
}

// withBase prefixes a relative URL with a client's base; an unknown base
// makes a relative URL unknown_base.
func withBase(base string, known bool, u value) value {
	lower := strings.ToLower(u.text)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(u.text, hole) {
		return u
	}
	if !known {
		return value{text: hole + u.text, ok: u.ok}
	}
	if base == "" {
		return u
	}
	return value{text: strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(u.text, "/"), ok: u.ok}
}

// djangoExtractor reads Django URL configurations: path()/re_path()/url() in
// urls.py files, with include() prefixes propagated from the including file
// (REQ-103).
type djangoExtractor struct{}

func (djangoExtractor) Name() string { return "django" }

type djangoFile struct {
	rel      string
	routes   []djangoRoute
	includes []djangoRoute // route = prefix, target = module
}

type djangoRoute struct {
	route  string
	target string
	line   int
}

var (
	reNamedGroup = regexp.MustCompile(`\(\?P<[^>]+>[^)]*\)`)
	reGroup      = regexp.MustCompile(`\([^)]*\)`)
)

// djangoPath converts a path() route or re_path() regex to a URL path.
func djangoPath(route string, regex bool) string {
	if !regex {
		return route
	}
	r := strings.TrimSuffix(strings.TrimPrefix(route, "^"), "$")
	r = reNamedGroup.ReplaceAllString(r, "{}")
	r = reGroup.ReplaceAllString(r, "{}")
	return r
}

func (djangoExtractor) Extract(repo string, ops *codeintel.Ops, files []string) ([]Contract, error) {
	byRel := map[string]*djangoFile{}
	var order []string
	for _, rel := range files {
		if path.Base(rel) != "urls.py" {
			continue
		}
		pf, err := ops.Parse(rel)
		if err != nil {
			continue
		}
		f := &fileCtx{repo: repo, pf: pf, src: string(pf.Source()), ops: ops}
		f.ev = &evaluator{lang: "python", binds: collectBindings(pf.Root(), "python")}
		df := &djangoFile{rel: rel}
		walk(pf.Root(), func(n codeintel.Node) {
			if n.Type() != "call" {
				return
			}
			fn := n.Field("function").Text()
			if fn != "path" && fn != "re_path" && fn != "url" {
				return
			}
			args := n.Field("arguments")
			route, ok := f.ev.literalOf(pyArg(args, 0))
			if !ok {
				return
			}
			route = djangoPath(route, fn != "path")
			target := pyArg(args, 1)
			if target.Type() == "call" && target.Field("function").Text() == "include" {
				if mod, ok := f.ev.literalOf(pyArg(target.Field("arguments"), 0)); ok {
					df.includes = append(df.includes, djangoRoute{route: route, target: mod, line: n.Line()})
				}
				return
			}
			df.routes = append(df.routes, djangoRoute{route: route, line: n.Line()})
		})
		if len(df.routes) > 0 || len(df.includes) > 0 {
			byRel[rel] = df
			order = append(order, rel)
		}
	}
	// Resolve include("app.urls") to the urls.py file ending in app/urls.py.
	resolve := func(module string) string {
		want := strings.ReplaceAll(module, ".", "/") + ".py"
		best := ""
		for _, rel := range order {
			if rel == want || strings.HasSuffix(rel, "/"+want) {
				if best == "" || len(rel) < len(best) {
					best = rel
				}
			}
		}
		return best
	}
	prefixes := map[string][]string{}
	included := map[string]bool{}
	for _, rel := range order {
		for _, inc := range byRel[rel].includes {
			if t := resolve(inc.target); t != "" {
				included[t] = true
			}
		}
	}
	// Root URL configurations (included by no other) mount at "/".
	queue := []string{}
	for _, rel := range order {
		if !included[rel] {
			prefixes[rel] = []string{""}
			queue = append(queue, rel)
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		rel := queue[0]
		queue = queue[1:]
		for _, inc := range byRel[rel].includes {
			t := resolve(inc.target)
			if t == "" {
				continue
			}
			for _, p := range prefixes[rel] {
				np := joinPath(p, inc.route)
				key := t + "\x00" + np
				if seen[key] {
					continue
				}
				seen[key] = true
				prefixes[t] = append(prefixes[t], np)
			}
			queue = append(queue, t)
			if len(queue) > 4*len(order)+16 {
				queue = nil // include cycle: stop propagating
				break
			}
		}
	}
	var out []Contract
	for _, rel := range order {
		ps := prefixes[rel]
		unknown := len(ps) == 0
		if unknown {
			ps = []string{""}
		}
		sort.Strings(ps)
		for _, p := range ps {
			for _, r := range byRel[rel].routes {
				c := newContract(RoleProvider, repo, rel, r.line, "django", MethodAny, joinPath(p, r.route))
				c.PrefixUnknown = unknown
				out = append(out, c)
			}
		}
	}
	return out, nil
}
