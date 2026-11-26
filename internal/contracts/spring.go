package contracts

import (
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// Spring providers (Java and Kotlin) and RestTemplate/WebClient consumers
// (Java) (REQ-105, REQ-201). Derived from the Spring Framework documentation.

var springMappings = map[string]string{
	"GetMapping": "GET", "PostMapping": "POST", "PutMapping": "PUT",
	"PatchMapping": "PATCH", "DeleteMapping": "DELETE", "RequestMapping": "",
}

// springAnnotation is one mapping annotation, language-neutral.
type springAnnotation struct {
	name    string
	line    int
	paths   []string // literal paths ("" when none given)
	methods []string // RequestMapping(method=...)
	ok      bool     // false: a path or method is not a literal
}

// javaAnnotations reads the mapping annotations of a Java modifiers node.
func javaAnnotations(f *fileCtx, mods codeintel.Node) []springAnnotation {
	var out []springAnnotation
	for _, a := range mods.Children() {
		if a.Type() != "annotation" && a.Type() != "marker_annotation" {
			continue
		}
		name := a.Field("name").Text()
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		if _, ok := springMappings[name]; !ok {
			continue
		}
		sa := springAnnotation{name: name, line: a.Line(), ok: true}
		for _, arg := range a.Field("arguments").Children() {
			switch arg.Type() {
			case "element_value_pair":
				key, val := arg.Field("key").Text(), arg.Field("value")
				switch key {
				case "value", "path":
					ps, ok := javaStrings(f, val)
					sa.paths, sa.ok = append(sa.paths, ps...), sa.ok && ok
				case "method":
					sa.methods = append(sa.methods, javaMethods(val)...)
				}
			default:
				ps, ok := javaStrings(f, arg)
				sa.paths, sa.ok = append(sa.paths, ps...), sa.ok && ok
			}
		}
		out = append(out, sa)
	}
	return out
}

// javaStrings reads a string literal or an {"a", "b"} array of them.
func javaStrings(f *fileCtx, n codeintel.Node) ([]string, bool) {
	if n.Type() == "element_value_array_initializer" {
		var out []string
		for _, c := range n.Children() {
			s, ok := f.ev.literalOf(c)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	s, ok := f.ev.literalOf(n)
	if !ok {
		return nil, false
	}
	return []string{s}, true
}

// javaMethods reads RequestMethod.GET or {RequestMethod.GET, ...}.
func javaMethods(n codeintel.Node) []string {
	var out []string
	walk(n, func(c codeintel.Node) {
		if c.Type() == "field_access" || c.Type() == "identifier" && c.Parent().Type() != "field_access" {
			t := c.Text()
			if i := strings.LastIndexByte(t, '.'); i >= 0 {
				t = t[i+1:]
			}
			if t != "" && strings.ToUpper(t) == t {
				out = append(out, t)
			}
		}
	})
	return out
}

// springRoutes expands a class prefix and method annotations into providers.
func springRoutes(f *fileCtx, classAnn []springAnnotation, methodAnn []springAnnotation) []Contract {
	prefixes := []string{""}
	for _, a := range classAnn {
		if a.name == "RequestMapping" {
			if !a.ok {
				return nil
			}
			if len(a.paths) > 0 {
				prefixes = a.paths
			}
		}
	}
	var out []Contract
	for _, a := range methodAnn {
		if !a.ok {
			continue
		}
		methods := []string{springMappings[a.name]}
		if a.name == "RequestMapping" {
			methods = a.methods
			if len(methods) == 0 {
				methods = []string{MethodAny}
			}
		}
		paths := a.paths
		if len(paths) == 0 {
			paths = []string{""}
		}
		for _, pre := range prefixes {
			for _, p := range paths {
				for _, m := range methods {
					out = append(out, f.provider(a.line, "spring", m, joinPath(pre, p), false))
				}
			}
		}
	}
	return out
}

func springProviders(f *fileCtx) []Contract {
	if !f.imports("org.springframework") {
		return nil
	}
	var out []Contract
	for _, m := range f.matches("providers") {
		classAnn := javaAnnotations(f, m.Get("class_modifiers"))
		var methodAnn []springAnnotation
		for _, c := range m.Get("body").Children() {
			if c.Type() == "method_declaration" {
				methodAnn = append(methodAnn, javaAnnotations(f, c.FirstChild("modifiers"))...)
			}
		}
		out = append(out, springRoutes(f, classAnn, methodAnn)...)
	}
	return out
}

// kotlinAnnotations reads mapping annotations from a Kotlin modifiers node.
func kotlinAnnotations(f *fileCtx, mods codeintel.Node) []springAnnotation {
	var out []springAnnotation
	for _, a := range mods.Children() {
		if a.Type() != "annotation" {
			continue
		}
		ci := a.FirstChild("constructor_invocation")
		ut := a.FirstChild("user_type")
		if !ci.IsZero() {
			ut = ci.FirstChild("user_type")
		}
		name := ut.Text()
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		if _, ok := springMappings[name]; !ok {
			continue
		}
		sa := springAnnotation{name: name, line: a.Line(), ok: true}
		for _, arg := range ci.FirstChild("value_arguments").Children() {
			key := ""
			var val codeintel.Node
			for _, c := range arg.Children() {
				if c.Type() == "simple_identifier" && val.IsZero() && strings.Contains(arg.Text(), "=") {
					key = c.Text()
					continue
				}
				val = c
			}
			switch {
			case key == "method":
				sa.methods = append(sa.methods, kotlinMethods(val)...)
			case key == "" || key == "value" || key == "path":
				ps, ok := kotlinStrings(f, val)
				sa.paths, sa.ok = append(sa.paths, ps...), sa.ok && ok
			}
		}
		out = append(out, sa)
	}
	return out
}

func kotlinStrings(f *fileCtx, n codeintel.Node) ([]string, bool) {
	if n.Type() == "collection_literal" || n.Type() == "call_expression" && strings.HasPrefix(n.Text(), "arrayOf") {
		var out []string
		walk(n, func(c codeintel.Node) {
			if c.Type() == "string_literal" {
				if s, ok := f.ev.literalOf(c); ok {
					out = append(out, s)
				}
			}
		})
		return out, len(out) > 0
	}
	s, ok := f.ev.literalOf(n)
	if !ok {
		return nil, false
	}
	return []string{s}, true
}

func kotlinMethods(n codeintel.Node) []string {
	var out []string
	walk(n, func(c codeintel.Node) {
		if c.Type() == "simple_identifier" {
			if t := c.Text(); t != "" && strings.ToUpper(t) == t {
				out = append(out, t)
			}
		}
	})
	return out
}

func kotlinSpringProviders(f *fileCtx) []Contract {
	if !f.imports("org.springframework") {
		return nil
	}
	var out []Contract
	for _, m := range f.matches("providers") {
		classAnn := kotlinAnnotations(f, m.Get("class_modifiers"))
		var methodAnn []springAnnotation
		for _, c := range m.Get("body").Children() {
			if c.Type() == "function_declaration" {
				methodAnn = append(methodAnn, kotlinAnnotations(f, c.FirstChild("modifiers"))...)
			}
		}
		out = append(out, springRoutes(f, classAnn, methodAnn)...)
	}
	return out
}

var restTemplateMethods = map[string]string{
	"getForObject": "GET", "getForEntity": "GET", "headForHeaders": "HEAD",
	"postForObject": "POST", "postForEntity": "POST", "postForLocation": "POST",
	"put": "PUT", "patchForObject": "PATCH", "delete": "DELETE", "optionsForAllow": "OPTIONS",
	"exchange": "",
}

var webClientVerbs = map[string]string{"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE", "head": "HEAD", "options": "OPTIONS"}

func springConsumers(f *fileCtx) []Contract {
	restTemplate, webClient := f.imports("RestTemplate"), f.imports("WebClient")
	if !restTemplate && !webClient {
		return nil
	}
	bases := webClientBases(f)
	var out []Contract
	for _, m := range f.matches("consumers") {
		name, args, call := m.Get("method").Text(), m.Get("args").Children(), m.Get("call")
		obj := call.Field("object")
		switch {
		case restTemplate && restTemplateMethods[name] != "" || restTemplate && name == "exchange":
			// put/delete are common names: require a RestTemplate-looking receiver.
			if (name == "put" || name == "delete") && !strings.Contains(strings.ToLower(obj.Text()), "rest") {
				continue
			}
			if len(args) == 0 {
				continue
			}
			method, computed := restTemplateMethods[name], false
			if name == "exchange" {
				if len(args) < 2 {
					continue
				}
				method, computed = httpMethodConst(args[1])
			}
			out = append(out, f.consumer(call.Line(), "resttemplate", method, computed, f.ev.eval(args[0], 0)))
		case webClient && name == "uri" && obj.Type() == "method_invocation":
			verb := obj.Field("name").Text()
			method, computed := webClientVerbs[verb], false
			if verb == "method" {
				if va := obj.Field("arguments").Children(); len(va) > 0 {
					method, computed = httpMethodConst(va[0])
				} else {
					continue
				}
			} else if method == "" {
				continue
			}
			if len(args) == 0 {
				continue
			}
			client := strings.TrimPrefix(obj.Field("object").Text(), "this.")
			base, ok := bases[client]
			u := f.ev.eval(args[0], 0)
			u = withBase(base.base, ok && base.known, u)
			out = append(out, f.consumer(call.Line(), "webclient", method, computed, u))
		}
	}
	return out
}

// httpMethodConst reads HttpMethod.GET.
func httpMethodConst(n codeintel.Node) (string, bool) {
	t := n.Text()
	if strings.HasPrefix(t, "HttpMethod.") {
		return strings.TrimPrefix(t, "HttpMethod."), false
	}
	return "", true
}

// webClientBases finds WebClient.create("...") and
// WebClient.builder().baseUrl("...") initializers bound in the file.
func webClientBases(f *fileCtx) map[string]axiosInstance {
	out := map[string]axiosInstance{}
	walk(f.pf.Root(), func(n codeintel.Node) {
		if n.Type() != "variable_declarator" {
			return
		}
		v := n.Field("value")
		if !strings.Contains(v.Text(), "WebClient") {
			return
		}
		inst := axiosInstance{known: true}
		walk(v, func(c codeintel.Node) {
			if c.Type() != "method_invocation" {
				return
			}
			nm := c.Field("name").Text()
			if (nm == "create" && c.Field("object").Text() == "WebClient") || nm == "baseUrl" {
				if a := c.Field("arguments").Children(); len(a) > 0 {
					inst.base, inst.known = f.ev.literalOf(a[0])
				}
			}
		})
		out[n.Field("name").Text()] = inst
	})
	return out
}
