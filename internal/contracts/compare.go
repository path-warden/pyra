package contracts

import (
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Breaking-change kinds reported by CompareOpenAPI (REQ-601–REQ-604).
const (
	BreakRemovedOperation       = "removed_operation"
	BreakRemovedResponseProp    = "removed_response_property"
	BreakRequestPropNowRequired = "request_property_now_required"
	BreakPropertyTypeChanged    = "property_type_changed"
)

// Comparison statuses.
const (
	ComparisonCompared  = "compared"
	ComparisonUncertain = "uncertain"
)

// Finding is one breaking change between two OpenAPI documents.
type Finding struct {
	Kind      string `json:"kind"`
	Operation string `json:"operation"` // contract ID
	Method    string `json:"method"`
	Path      string `json:"path"`
	Property  string `json:"property,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Line      int    `json:"line,omitempty"` // in the base document
	// Consumers are the links to the affected operation (REQ-605).
	Consumers []Link `json:"consumers,omitempty"`
}

// Comparison is the result of comparing a base and a head document.
type Comparison struct {
	Status   string    `json:"status"` // compared|uncertain
	Reason   string    `json:"reason,omitempty"`
	Findings []Finding `json:"findings"`
}

// schemaProp is one flattened schema property.
type schemaProp struct {
	typ      string
	required bool
}

// CompareOpenAPI compares two OpenAPI 3.x documents. A missing (nil) or
// unparsable side yields status uncertain with no findings (REQ-606).
func CompareOpenAPI(base, head []byte) Comparison {
	if len(base) == 0 || len(head) == 0 {
		return Comparison{Status: ComparisonUncertain, Reason: "a revision has no OpenAPI document", Findings: []Finding{}}
	}
	b, okB := parseOpenAPI(base)
	h, okH := parseOpenAPI(head)
	if !okB || !okH {
		return Comparison{Status: ComparisonUncertain, Reason: "a revision's OpenAPI document does not parse as OpenAPI 3.x", Findings: []Finding{}}
	}
	headOps := map[string]openAPIOp{}
	for _, op := range h.operations() {
		headOps[ID(op.method, op.path)] = op
	}
	out := Comparison{Status: ComparisonCompared, Findings: []Finding{}}
	for _, bop := range b.operations() {
		id := ID(bop.method, bop.path)
		finding := func(kind, prop, detail string) {
			out.Findings = append(out.Findings, Finding{Kind: kind, Operation: id, Method: bop.method, Path: NormalizePath(bop.path), Property: prop, Detail: detail, Line: bop.line})
		}
		hop, ok := headOps[id]
		if !ok {
			finding(BreakRemovedOperation, "", "")
			continue
		}
		bResp, hResp := b.responseProps(bop.node), h.responseProps(hop.node)
		for _, name := range sortedKeys(bResp) {
			hp, ok := hResp[name]
			switch {
			case !ok:
				finding(BreakRemovedResponseProp, name, "")
			case hp.typ != bResp[name].typ:
				finding(BreakPropertyTypeChanged, name, "response: "+bResp[name].typ+" → "+hp.typ)
			}
		}
		bReq, hReq := b.requestProps(bop.node), h.requestProps(hop.node)
		for _, name := range sortedKeys(hReq) {
			hp := hReq[name]
			bp, ok := bReq[name]
			if hp.required && (!ok || !bp.required) {
				finding(BreakRequestPropNowRequired, name, "")
			}
			if ok && hp.typ != bp.typ {
				finding(BreakPropertyTypeChanged, name, "request: "+bp.typ+" → "+hp.typ)
			}
		}
	}
	sort.SliceStable(out.Findings, func(i, j int) bool {
		a, c := out.Findings[i], out.Findings[j]
		if a.Operation != c.Operation {
			return a.Operation < c.Operation
		}
		if a.Kind != c.Kind {
			return a.Kind < c.Kind
		}
		return a.Property < c.Property
	})
	return out
}

// responseProps flattens the properties of the 200, 201, and default
// responses' JSON schemas.
func (d *openAPIDoc) responseProps(op *yaml.Node) map[string]schemaProp {
	out := map[string]schemaProp{}
	resps := d.deref(mapGet(op, "responses"), 0)
	for _, code := range []string{"200", "201", "default"} {
		r := d.deref(mapGet(resps, code), 0)
		d.contentProps(mapGet(r, "content"), out)
	}
	return out
}

// requestProps flattens the request body schema's properties.
func (d *openAPIDoc) requestProps(op *yaml.Node) map[string]schemaProp {
	out := map[string]schemaProp{}
	body := d.deref(mapGet(op, "requestBody"), 0)
	d.contentProps(mapGet(body, "content"), out)
	return out
}

func (d *openAPIDoc) contentProps(content *yaml.Node, out map[string]schemaProp) {
	if content == nil || content.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(content.Content); i += 2 {
		d.flatten(mapGet(content.Content[i+1], "schema"), "", true, out, map[string]bool{}, 0)
	}
}

// flatten records every property path ("a", "a.b", "items[].c") with its
// type and whether it is required, following local $refs.
func (d *openAPIDoc) flatten(s *yaml.Node, prefix string, parentRequired bool, out map[string]schemaProp, seen map[string]bool, depth int) {
	if s == nil || depth > 8 {
		return
	}
	if ref := mapGet(s, "$ref"); ref != nil {
		if seen[ref.Value] {
			return
		}
		seen = copySeen(seen)
		seen[ref.Value] = true
		s = d.deref(s, 0)
	}
	required := map[string]bool{}
	if r := mapGet(s, "required"); r != nil && r.Kind == yaml.SequenceNode {
		for _, n := range r.Content {
			required[n.Value] = true
		}
	}
	for _, key := range []string{"allOf"} {
		if all := mapGet(s, key); all != nil && all.Kind == yaml.SequenceNode {
			for _, sub := range all.Content {
				d.flatten(sub, prefix, parentRequired, out, seen, depth+1)
			}
		}
	}
	if items := mapGet(s, "items"); items != nil {
		d.flatten(items, prefix+"[]", parentRequired, out, seen, depth+1)
	}
	props := mapGet(s, "properties")
	if props == nil || props.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(props.Content); i += 2 {
		name := props.Content[i].Value
		full := name
		if prefix != "" {
			full = prefix + "." + name
		}
		ps := props.Content[i+1]
		out[full] = schemaProp{typ: d.typeOf(ps), required: parentRequired && required[name]}
		d.flatten(ps, full, parentRequired && required[name], out, seen, depth+1)
	}
}

func copySeen(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// typeOf names a schema's type: its $ref target, its type (with format), or
// "array<item>".
func (d *openAPIDoc) typeOf(s *yaml.Node) string {
	if ref := mapGet(s, "$ref"); ref != nil {
		return "ref:" + ref.Value[strings.LastIndexByte(ref.Value, '/')+1:]
	}
	t := ""
	if n := mapGet(s, "type"); n != nil {
		if n.Kind == yaml.SequenceNode {
			var parts []string
			for _, c := range n.Content {
				parts = append(parts, c.Value)
			}
			t = strings.Join(parts, "|")
		} else {
			t = n.Value
		}
	}
	if f := mapGet(s, "format"); f != nil {
		t += "(" + f.Value + ")"
	}
	if items := mapGet(s, "items"); items != nil && strings.HasPrefix(t, "array") {
		t += "<" + d.typeOf(items) + ">"
	}
	if t == "" {
		t = "any"
	}
	return t
}

// deref follows a local "#/..." $ref (up to 8 hops).
func (d *openAPIDoc) deref(n *yaml.Node, depth int) *yaml.Node {
	if n == nil || depth > 8 {
		return n
	}
	ref := mapGet(n, "$ref")
	if ref == nil || !strings.HasPrefix(ref.Value, "#/") {
		return n
	}
	cur := d.root
	for _, part := range strings.Split(strings.TrimPrefix(ref.Value, "#/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		cur = mapGet(cur, part)
		if cur == nil {
			return n
		}
	}
	return d.deref(cur, depth+1)
}
