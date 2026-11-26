package codeintel

import (
	"fmt"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
)

// Import binding kinds (ImportFact.Kind).
const (
	// ImportNamed binds Name to the export Source of Module.
	ImportNamed = "named"
	// ImportNamespace binds Name to Module itself (a package, module, or
	// namespace object), so `Name.member` reaches Module's definitions.
	ImportNamespace = "namespace"
	// ImportDefault binds Name to Module's default export; it acts as both a
	// namespace and a named binding of Name.
	ImportDefault = "default"
	// ImportWildcard makes every definition of Module visible unqualified
	// (Java/Kotlin `.*`, Python `*`, Go dot imports, Rust `::*`, C includes).
	ImportWildcard = "wildcard"
)

// RefSite is one reference occurrence inside a definition: the input the graph
// resolver classifies (OKF-N3GWW3KZRC56 Requirement 2).
type RefSite struct {
	Name string
	// Kind is the tags capture suffix (call, class, implementation, ...).
	Kind string
	// Field is the grammar field the name node occupies in its parent.
	Field string
	// Receiver is the receiver text of a member reference ("" when bare).
	Receiver string
	Line     int
	Col      int
	// Bound reports that a local binding in an enclosing scope binds Name;
	// BoundLine/BoundCol (1-based) locate that binding.
	Bound     bool
	BoundLine int
	BoundCol  int
	// Offset is the byte offset of the name.
	Offset int
}

// DefFact is one definition with its reference sites.
type DefFact struct {
	ID     string
	Name   string
	Kind   string
	Parent string
	// Owner is the type a method belongs to: the enclosing container, or the
	// declared receiver type (Go methods, C++ out-of-line definitions).
	Owner     string
	Line      int
	Col       int
	StartByte int
	EndByte   int
	// NameOffset is the byte offset of the definition's name.
	NameOffset int
	// Sites are the definition's references, in source order. They are the
	// references Map reports for the definition, before name deduplication.
	Sites []RefSite
}

// ImportFact is one import binding in a file.
type ImportFact struct {
	Name   string // binding name in this file ("" for wildcard)
	Source string // exported name in Module (named imports)
	Module string // module specifier as written (quotes stripped)
	Kind   string // ImportNamed | ImportNamespace | ImportDefault | ImportWildcard
	// System marks an angle-bracket C/C++ include.
	System bool
	Line   int
}

// ReExport is a JavaScript/TypeScript `export { Source as Name } from Module`
// or, with All, `export * from Module`.
type ReExport struct {
	Name   string
	Source string
	Module string
	All    bool
}

// TypeBinding associates a variable with a type within a scope, from
// types.scm (declarations, annotations, constructor expressions, receivers).
type TypeBinding struct {
	Var string
	// Exactly one of Type, Call, and Alias is set: a declared type, the name
	// of the called constructor or function whose result is assigned, or
	// another variable whose type the binding shares.
	Type  string
	Call  string
	Alias string
	// Field marks a member binding (field, property, `self.x = ...`), visible
	// through the implicit receiver anywhere in Container.
	Field     bool
	Container string
	// ScopeStart/ScopeEnd bound where a non-field binding is visible.
	ScopeStart int
	ScopeEnd   int
	// Offset is the byte offset of the binding, where an Alias is resolved.
	Offset int
	// Qualifier is the package or module qualifier of Type or Call
	// (`testing.T`, `store.New()`), "" when unqualified.
	Qualifier string
	// Index is the variable's position in a multi-value assignment
	// (`x, err := f()`), selecting which result of Call it holds.
	Index int
}

// ReturnType records a function's declared result type.
type ReturnType struct {
	Func string
	Type string
	// Index is the result position (Go functions return several values).
	Index int
	// Qualifier is the package qualifier of Type, "" when unqualified.
	Qualifier string
	// Owner is the type owning the function when it is a method.
	Owner      string
	nameOffset int
}

// FileFacts is everything the graph resolver needs from one file.
type FileFacts struct {
	File string
	Lang string
	// Entries equal the file's Map entries, and Defs is parallel to Entries.
	Entries   []MapEntry
	Defs      []DefFact
	Imports   []ImportFact
	ReExports []ReExport
	Types     []TypeBinding
	Returns   []ReturnType
	// SelfNames are the language's implicit-receiver keywords.
	SelfNames []string
	// ImplicitThis reports that bare calls may reach the enclosing type's
	// methods.
	ImplicitThis bool
	// Diagnostic is set when the resolution inputs (imports, types, locals)
	// could not be extracted; the file's edges then fall back to name
	// matching (OKF-N3GWW3KZRC56 REQ-209).
	Diagnostic string
}

// Facts walks dir like Map and returns, per parsed file, its Map entries plus
// the resolution inputs. Files are sorted by path. A file whose resolution
// inputs fail to extract is still returned, with Diagnostic set.
func (o *Ops) Facts(dir string) ([]FileFacts, error) {
	var out []FileFacts
	err := o.walk(dir, func(path, rel string) error {
		syms, p, err := o.eng.Extract(path, rel)
		if err != nil {
			return nil
		}
		entries, defs, sites := mapFile(syms)
		ff := FileFacts{File: rel, Lang: p.lang.Name, Entries: entries, SelfNames: p.lang.Profile.SelfNames, ImplicitThis: p.lang.Profile.ImplicitThis}
		ff.Defs = make([]DefFact, len(defs))
		for i, d := range defs {
			df := DefFact{ID: d.ID, Name: d.Name, Kind: d.Kind, Line: d.Line, Col: d.Col, StartByte: d.StartByte, EndByte: d.EndByte, NameOffset: d.nameByte}
			if d.Parent != nil {
				df.Parent = *d.Parent
				df.Owner = *d.Parent
			}
			for _, r := range sites[i] {
				df.Sites = append(df.Sites, RefSite{Name: r.Name, Kind: r.Kind, Field: r.nameField, Receiver: r.recv, Line: r.Line, Col: r.Col, Offset: r.nameByte})
			}
			ff.Defs[i] = df
		}
		if err := extractResolutionInputs(p, &ff); err != nil {
			ff.Imports, ff.ReExports, ff.Types, ff.Returns = nil, nil, nil, nil
			for i := range ff.Defs {
				ff.Defs[i].Owner = ff.Defs[i].Parent
				for j := range ff.Defs[i].Sites {
					ff.Defs[i].Sites[j].Bound = false
				}
			}
			ff.Diagnostic = err.Error()
		}
		// A file with no definitions still matters when it re-exports or
		// imports (barrels, package __init__ modules).
		if len(ff.Entries) == 0 && len(ff.Imports) == 0 && len(ff.ReExports) == 0 {
			return nil
		}
		out = append(out, ff)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

// factsFaultHook, when set by a test, runs before a file's resolution inputs
// are extracted; a panic in it exercises the per-file fallback.
var factsFaultHook func(file string)

// extractResolutionInputs fills imports, re-exports, type bindings, returns,
// owners, and local bindings. A panic is recovered into an error.
func extractResolutionInputs(p *parsed, ff *FileFacts) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("resolution inputs for %s: %v", ff.File, r)
		}
	}()
	if factsFaultHook != nil {
		factsFaultHook(ff.File)
	}
	if p.cq.imports != nil {
		ff.Imports, ff.ReExports = extractImportFacts(p)
	}
	if p.cq.types != nil {
		extractTypes(p, ff)
	}
	if p.cq.locals != nil {
		bindLocals(p, ff)
	}
	return nil
}

// mapFile groups a file's references under their innermost enclosing
// definition exactly as Map does. It returns the Map entries (unfiltered) and,
// parallel to them, the definitions and each definition's reference symbols.
func mapFile(syms []Symbol) ([]MapEntry, []Symbol, [][]Symbol) {
	var defs, refsList []Symbol
	for _, s := range syms {
		if s.IsDefinition {
			defs = append(defs, s)
		} else {
			refsList = append(refsList, s)
		}
	}
	// Definitions sorted by span ascending (innermost first).
	sort.SliceStable(defs, func(i, j int) bool {
		return (defs[i].EndByte - defs[i].StartByte) < (defs[j].EndByte - defs[j].StartByte)
	})
	sites := make([][]Symbol, len(defs))
	refsByDef := map[int]map[string]bool{}
	for _, r := range refsList {
		for di, d := range defs {
			if r.StartByte >= d.StartByte && r.EndByte <= d.EndByte {
				if r.Name == d.Name {
					break // drop self-reference
				}
				if refsByDef[di] == nil {
					refsByDef[di] = map[string]bool{}
				}
				refsByDef[di][r.Name] = true
				sites[di] = append(sites[di], r)
				break // innermost enclosing def wins
			}
		}
	}
	type row struct {
		entry MapEntry
		def   Symbol
		sites []Symbol
	}
	rows := make([]row, 0, len(defs))
	for di, d := range defs {
		var refs []string
		for r := range refsByDef[di] {
			refs = append(refs, r)
		}
		sort.Strings(refs)
		rows = append(rows, row{
			entry: MapEntry{ID: d.ID, Kind: d.Kind, Name: d.Name, Parent: d.Parent, Row: d.Line, Signature: d.Signature, References: refs},
			def:   d, sites: sites[di],
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].entry.Row < rows[j].entry.Row })
	entries := make([]MapEntry, len(rows))
	outDefs := make([]Symbol, len(rows))
	outSites := make([][]Symbol, len(rows))
	for i, r := range rows {
		entries[i], outDefs[i], outSites[i] = r.entry, r.def, r.sites
	}
	return entries, outDefs, outSites
}

// bindLocals marks bare reference sites bound by a local binding in an
// enclosing scope, using the same innermost-scope rule as resolveLocalAt.
func bindLocals(p *parsed, ff *FileFacts) {
	var scopes, defs []*gts.Node
	for _, m := range p.cq.locals.Execute(p.tree) {
		for _, c := range m.Captures {
			switch {
			case strings.HasPrefix(c.Name, "local.scope"):
				scopes = append(scopes, c.Node)
			case strings.HasPrefix(c.Name, "local.definition"):
				defs = append(defs, c.Node)
			}
		}
	}
	if len(scopes) == 0 || len(defs) == 0 {
		return
	}
	defsByName := map[string][]*gts.Node{}
	for _, d := range defs {
		defsByName[d.Text(p.src)] = append(defsByName[d.Text(p.src)], d)
	}
	for i := range ff.Defs {
		for j := range ff.Defs[i].Sites {
			s := &ff.Defs[i].Sites[j]
			if s.Receiver != "" || len(defsByName[s.Name]) == 0 {
				continue
			}
			start, end := uint32(s.Offset), uint32(s.Offset+len(s.Name))
			var best *gts.Node
			for _, sc := range scopes {
				if sc.StartByte() > start || sc.EndByte() < end {
					continue
				}
				if best != nil && sc.EndByte()-sc.StartByte() >= best.EndByte()-best.StartByte() {
					continue
				}
				for _, d := range defsByName[s.Name] {
					if d.StartByte() >= sc.StartByte() && d.EndByte() <= sc.EndByte() {
						best = sc
						pos := d.StartPoint()
						s.Bound, s.BoundLine, s.BoundCol = true, int(pos.Row)+1, int(pos.Column)+1
						break
					}
				}
			}
		}
	}
}

// extractImportFacts runs the imports query. Capture names:
//
//	import.name + import.module [+ import.source]  named binding
//	import.namespace + import.module               namespace binding
//	import.default + import.module                 default binding
//	import.wildcard (the module)                   wildcard import
//	import.qualified (a dotted/`::` path) [+ import.name alias]
//	                                               named binding of its last segment
//	import.module alone                            per-language (Go: namespace
//	                                               named for the path; C: include)
//	import.system                                  angle-bracket include
//	reexport.name/source/module, reexport.all      JS/TS re-exports
//
// Matches on a line that also carries a wildcard or aliased binding of the
// same path drop their plain qualified form.
func extractImportFacts(p *parsed) ([]ImportFact, []ReExport) {
	var imports []ImportFact
	var reexports []ReExport
	type key struct {
		line   int
		module string
	}
	special := map[key]bool{}
	for _, m := range p.cq.imports.Execute(p.tree) {
		var name, source, module, namespace, def, wildcard, qualified, system string
		var reName, reSource, reModule string
		reAll := false
		line := 0
		for _, c := range m.Captures {
			txt := c.Node.Text(p.src)
			if line == 0 {
				line = int(c.Node.StartPoint().Row) + 1
			}
			switch c.Name {
			case "import.name":
				name = txt
			case "import.source":
				source = txt
			case "import.module":
				module = txt
			case "import.namespace":
				namespace = txt
			case "import.default":
				def = txt
			case "import.wildcard":
				wildcard = txt
			case "import.qualified":
				qualified = txt
			case "import.mod":
				namespace, module = txt, "mod:"+txt
			case "import.system":
				system = txt
			case "reexport.name":
				reName = txt
			case "reexport.source":
				reSource = txt
			case "reexport.module":
				reModule = txt
			case "reexport.all":
				reAll = true
			}
		}
		switch {
		case reModule != "":
			if reAll {
				reexports = append(reexports, ReExport{Module: trimModule(reModule), All: true})
			} else if reName != "" {
				if reSource == "" {
					reSource = reName
				}
				reexports = append(reexports, ReExport{Name: reName, Source: reSource, Module: trimModule(reModule)})
			}
		case system != "":
			imports = append(imports, ImportFact{Kind: ImportWildcard, Module: strings.Trim(system, "<>"), System: true, Line: line})
		case wildcard != "":
			w := strings.TrimSuffix(strings.TrimSuffix(compactPath(wildcard), ".*"), "::*")
			special[key{line, w}] = true
			imports = append(imports, ImportFact{Kind: ImportWildcard, Module: trimModule(w), Line: line})
		case qualified != "":
			q := compactPath(qualified)
			mod, last := splitQualified(q)
			if name != "" {
				special[key{line, q}] = true
				imports = append(imports, ImportFact{Kind: ImportNamed, Name: name, Source: last, Module: mod, Line: line})
			} else {
				imports = append(imports, ImportFact{Kind: ImportNamed, Name: last, Source: last, Module: mod, Line: line})
			}
		case namespace != "" && module != "":
			imports = append(imports, ImportFact{Kind: ImportNamespace, Name: namespace, Module: trimModule(module), Line: line})
		case def != "" && module != "":
			imports = append(imports, ImportFact{Kind: ImportDefault, Name: def, Module: trimModule(module), Line: line})
		case name != "" && module != "":
			if source == "" {
				source = name
			}
			imports = append(imports, ImportFact{Kind: ImportNamed, Name: name, Source: source, Module: trimModule(module), Line: line})
		case module != "":
			mod := trimModule(module)
			switch p.lang.Name {
			case "go":
				imports = append(imports, ImportFact{Kind: ImportNamespace, Name: goPackageName(mod), Module: mod, Line: line})
			case "python":
				imports = append(imports, ImportFact{Kind: ImportNamespace, Name: mod, Module: mod, Line: line})
			default:
				imports = append(imports, ImportFact{Kind: ImportWildcard, Module: mod, Line: line})
			}
		}
	}
	// Drop plain qualified imports shadowed by a wildcard/alias on the line.
	kept := imports[:0]
	for _, im := range imports {
		if im.Kind == ImportNamed && im.Name == im.Source {
			q := im.Module
			if q != "" {
				sep := "."
				if strings.Contains(q, "::") {
					sep = "::"
				}
				q += sep + im.Source
			} else {
				q = im.Source
			}
			if special[key{im.Line, q}] {
				continue
			}
		}
		kept = append(kept, im)
	}
	return kept, reexports
}

func trimModule(m string) string { return strings.Trim(strings.TrimSpace(m), "\"'`") }

// compactPath removes whitespace from a qualified path.
func compactPath(s string) string { return strings.Join(strings.Fields(s), "") }

// splitQualified splits "a.b.C" or "a::b::C" into ("a.b", "C").
func splitQualified(q string) (module, last string) {
	if i := strings.LastIndex(q, "::"); i >= 0 {
		return q[:i], q[i+2:]
	}
	if i := strings.LastIndex(q, "."); i >= 0 {
		return q[:i], q[i+1:]
	}
	return "", q
}

// goPackageName derives the package name a Go import path binds: its last
// element, skipping a major-version suffix ("/v2") and a "go-" prefix or
// ".go"/"-go" suffix.
func goPackageName(path string) string {
	parts := strings.Split(path, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = parts[len(parts)-2]
	}
	last = strings.TrimPrefix(last, "go-")
	last = strings.TrimSuffix(strings.TrimSuffix(last, ".go"), "-go")
	if i := strings.IndexByte(last, '.'); i >= 0 {
		last = last[:i]
	}
	return last
}

// normalizeTypeName reduces a written type to the bare type name methods are
// owned by: pointers, references, nullability, qualifiers, and generic
// arguments are removed. It returns "" for inferred-type keywords.
func normalizeTypeName(t string) string {
	t = compactPath(t)
	t = strings.TrimLeft(t, "*&")
	t = strings.TrimPrefix(t, "const")
	t = strings.TrimPrefix(t, "mut")
	if i := strings.IndexAny(t, "<[("); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimRight(t, "*&?!")
	if _, last := splitQualified(t); last != "" {
		t = last
	}
	switch t {
	case "var", "auto", "let", "val", "dyn", "impl", "Self", "":
		return ""
	}
	return t
}

// extractTypes runs types.scm. Capture names:
//
//	type.var | type.field  the bound variable (field: a member binding)
//	type.name              its declared or constructed type
//	type.call              the function or constructor whose result it holds
//	type.alias             another variable whose type it shares
//	returns.name + returns.type   a function's declared result type
//	owner.name + owner.type       a method's declared receiver type
func extractTypes(p *parsed, ff *FileFacts) {
	defByNameByte := map[int]int{}
	for i, d := range ff.Defs {
		defByNameByte[d.NameOffset] = i
	}
	for _, m := range p.cq.types.Execute(p.tree) {
		var varNode *gts.Node
		var field bool
		var typ, call, alias, retName, retType, ownerType, qualifier, retQualifier string
		var ownerNode, retNode, retNameNode *gts.Node
		for _, c := range m.Captures {
			switch c.Name {
			case "type.var":
				varNode = c.Node
			case "type.field":
				varNode, field = c.Node, true
			case "type.name":
				typ = c.Node.Text(p.src)
			case "type.call":
				call = c.Node.Text(p.src)
			case "type.alias":
				alias = c.Node.Text(p.src)
			case "returns.name":
				retName, retNameNode = c.Node.Text(p.src), c.Node
			case "returns.type":
				retType, retNode = c.Node.Text(p.src), c.Node
			case "returns.qualifier":
				retQualifier = c.Node.Text(p.src)
			case "type.qualifier":
				qualifier = c.Node.Text(p.src)
			case "owner.name":
				ownerNode = c.Node
			case "owner.type":
				ownerType = c.Node.Text(p.src)
			}
		}
		if retName != "" && retType != "" {
			if t := normalizeTypeName(retType); t != "" {
				ff.Returns = append(ff.Returns, ReturnType{Func: retName, Type: t, Index: listIndex(p, retNode, "parameter_declaration"), Qualifier: retQualifier, nameOffset: int(retNameNode.StartByte())})
			}
		}
		if ownerNode != nil && ownerType != "" {
			if i, ok := defByNameByte[int(ownerNode.StartByte())]; ok {
				if t := normalizeTypeName(ownerType); t != "" {
					ff.Defs[i].Owner = t
				}
			}
		}
		if varNode == nil {
			continue
		}
		b := TypeBinding{Var: compactPath(varNode.Text(p.src)), Field: field, Qualifier: qualifier, Index: listIndex(p, varNode, "")}
		switch {
		case typ != "":
			b.Type = normalizeTypeName(typ)
			if b.Type == "" {
				continue
			}
		case call != "":
			_, b.Call = splitQualified(compactPath(call))
		case alias != "":
			b.Alias = compactPath(alias)
		default:
			continue
		}
		b.Var = stripSelf(b.Var, ff.SelfNames)
		off := int(varNode.StartByte())
		b.Offset = off
		if field {
			b.Container = enclosingTypeDef(ff.Defs, off)
			if b.Container == "" {
				continue
			}
		} else {
			b.ScopeStart, b.ScopeEnd = enclosingScope(ff.Defs, off, len(p.src))
		}
		ff.Types = append(ff.Types, b)
	}
	for i := range ff.Returns {
		if d, ok := defByNameByte[ff.Returns[i].nameOffset]; ok {
			ff.Returns[i].Owner = ff.Defs[d].Owner
		}
	}
}

// stripSelf removes a leading implicit-receiver keyword ("self.", "this.",
// "this->") from a variable or receiver path.
func stripSelf(v string, selves []string) string {
	for _, s := range selves {
		for _, sep := range []string{".", "->", "::"} {
			if strings.HasPrefix(v, s+sep) {
				return v[len(s)+len(sep):]
			}
		}
	}
	return v
}

// isFunctionKind reports definition kinds that open a local scope.
func isFunctionKind(kind string) bool {
	return kind == "function" || kind == "method" || kind == "constructor"
}

// enclosingScope returns the smallest function-like definition containing off,
// or the whole file.
func enclosingScope(defs []DefFact, off, size int) (int, int) {
	start, end := 0, size
	found := false
	for _, d := range defs {
		if !isFunctionKind(d.Kind) || off < d.StartByte || off >= d.EndByte {
			continue
		}
		if !found || d.EndByte-d.StartByte < end-start {
			start, end, found = d.StartByte, d.EndByte, true
		}
	}
	return start, end
}

// enclosingTypeDef returns the name of the smallest non-function definition
// containing off (the class, struct, interface, or object a member belongs to).
func enclosingTypeDef(defs []DefFact, off int) string {
	name, span := "", -1
	for _, d := range defs {
		if isFunctionKind(d.Kind) || d.Kind == "constant" || d.Kind == "macro" || off < d.StartByte || off >= d.EndByte {
			continue
		}
		if span < 0 || d.EndByte-d.StartByte < span {
			name, span = d.Name, d.EndByte-d.StartByte
		}
	}
	return name
}

// listIndex returns the position of n (or of its nearest ancestor of kind
// wrap, when wrap is set) among the named children of an enclosing list
// (expression_list, parameter_list), or 0 when it is not in one.
func listIndex(p *parsed, n *gts.Node, wrap string) int {
	if n == nil {
		return 0
	}
	item := n
	if wrap != "" {
		for item != nil && item.Type(p.lang.Grammar) != wrap {
			item = item.Parent()
		}
		if item == nil {
			return 0
		}
	}
	list := item.Parent()
	if list == nil {
		return 0
	}
	switch list.Type(p.lang.Grammar) {
	case "expression_list", "parameter_list":
	default:
		return 0
	}
	for i := 0; i < list.NamedChildCount(); i++ {
		if c := list.NamedChild(i); c.StartByte() == item.StartByte() && c.EndByte() == item.EndByte() {
			return i
		}
	}
	return 0
}
