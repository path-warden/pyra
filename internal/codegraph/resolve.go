package codegraph

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// This file is build pass 3: it labels every Out target with an edge kind,
// resolution origin, and confidence, and adds external package nodes
// (OKF-N3GWW3KZRC56 Requirements 1–2). It never adds or removes an Out target:
// a reference that matches several definitions keeps an edge to each, and the
// resolver only decides which of them a stronger origin selects (REQ-203,
// REQ-204; conflict resolution C2 on OKF-SGZ2E6T4HZZM REQ-103).
//
// Strategies run in origin order for each reference site; the first that
// selects a candidate wins:
//
//  1. local_scope      the name is bound in an enclosing local scope
//  2. import_resolved  the name, or its receiver, is bound by an import
//  3. receiver_typed   the receiver's type owns the method
//  4. same_file        exactly one candidate in the referencing file
//  5. same_package     exactly one candidate in the referencing directory
//  6. name_unique      exactly one candidate in the repository
//
// Unselected candidates are stamped name_ambiguous. When one target is
// reached through several sites, the strongest origin wins.

// resolveFaultHook, when set by a test, runs before a file is resolved; a
// panic in it exercises the per-file fallback (REQ-209).
var resolveFaultHook func(file string)

type binding struct {
	im     codeintel.ImportFact
	target codeintel.ImportTarget
}

type fileScope struct {
	byName    map[string][]binding
	wildcards []binding
}

type resolver struct {
	g         *Graph
	imports   *codeintel.ImportResolver
	facts     map[string]*codeintel.FileFacts
	nameIndex map[string][]string
	owner     map[string]string     // symbol id → owning type
	typeNames map[string]bool       // names of type-like definitions
	returns   map[string][]retEntry // function name → declared results
	scopes    map[string]*fileScope
	pos       map[string][2]int         // symbol id → 1-based line and column of its name
	fields    map[string][]fieldBinding // container + "\x00" + field → bindings
	ambiguity map[string]string         // from + "\x00" + to → reason of a name_ambiguous stamp
}

type retEntry struct {
	ff *codeintel.FileFacts
	rt codeintel.ReturnType
}

// externalType marks a receiver whose type comes from outside the repository
// (a dependency or standard-library type). No definition is owned by it.
const externalType = "\x00external"

type fieldBinding struct {
	ff *codeintel.FileFacts
	b  *codeintel.TypeBinding
}

// selection is one site's outcome.
type selection struct {
	origin    string          // origin of the selected candidates ("" = none)
	selected  map[string]bool // candidates the origin selects
	decided   bool            // a binding explains the name: no weaker strategy applies
	externals []string        // external nodes the site reaches
	reason    string          // why a decided site selects nothing (see ambiguity reasons)
}

// Reasons a site's candidates are all stamped name_ambiguous. They are kept
// for the resolution-share benchmark, which separates edges the resolver
// proved coincidental from edges it could not decide.
const (
	reasonShadowed     = "shadowed_by_local"
	reasonExternalName = "bound_to_external_import"
	reasonExternalType = "receiver_of_external_type"
	reasonMethodOnly   = "bare_call_matches_only_methods"
	reasonForeignLang  = "matches_only_other_languages"
	reasonOutranked    = "outranked_by_selected_candidate"
	reasonUndecided    = "undecided"
)

func resolveEdges(g *Graph, root string, facts []codeintel.FileFacts, nameIndex map[string][]string) {
	r := &resolver{
		g: g, imports: codeintel.NewImportResolver(root, facts),
		facts: map[string]*codeintel.FileFacts{}, nameIndex: nameIndex,
		owner: map[string]string{}, typeNames: map[string]bool{}, returns: map[string][]retEntry{},
		scopes: map[string]*fileScope{}, pos: map[string][2]int{}, fields: map[string][]fieldBinding{}, ambiguity: map[string]string{},
	}
	for i := range facts {
		ff := &facts[i]
		r.facts[ff.File] = ff
		for _, d := range ff.Defs {
			r.pos[d.ID] = [2]int{d.Line, d.Col}
			if d.Owner != "" {
				r.owner[d.ID] = d.Owner
			}
			if isTypeKind(d.Kind) {
				r.typeNames[d.Name] = true
			}
		}
		for j := range ff.Types {
			if b := &ff.Types[j]; b.Field {
				k := b.Container + "\x00" + b.Var
				r.fields[k] = append(r.fields[k], fieldBinding{ff: ff, b: b})
			}
		}
		for _, rt := range ff.Returns {
			r.returns[rt.Func] = append(r.returns[rt.Func], retEntry{ff: ff, rt: rt})
		}
	}

	var diags []string
	for i := range facts {
		ff := &facts[i]
		if ff.Diagnostic != "" {
			diags = append(diags, "name-match fallback: "+ff.Diagnostic)
			r.stampFile(ff, true)
			continue
		}
		if err := r.resolveFile(ff); err != nil {
			diags = append(diags, "name-match fallback: "+err.Error())
			r.stampFile(ff, true)
		}
	}
	for _, d := range r.imports.Diagnostics() {
		diags = append(diags, "manifest: "+d)
	}
	sort.Strings(diags)
	g.Diagnostics = diags
	g.finalizeEdges()
	// Keep, per final name_ambiguous edge, the reason of its last stamp.
	g.ambiguity = map[string]string{}
	for _, id := range g.Order {
		for _, e := range g.Symbols[id].Edges {
			if e.Origin == OriginNameAmbiguous {
				g.ambiguity[id+"\x00"+e.To] = r.ambiguity[id+"\x00"+e.To]
			}
		}
	}
	r.addInclusionEdges(facts)
}

// addInclusionEdges adds a file edge from each Bash file to each repository
// file it sources with a literal path, `source FILE` or `. FILE`
// (OKF-GRGF6NN9NVWE REQ-1201, design 3.11). File edges otherwise come from
// symbol references alone, and a script's calls outside a function are not
// references, so the inclusion is the only link many scripts have. Other
// languages' file edges are unchanged.
func (r *resolver) addInclusionEdges(facts []codeintel.FileFacts) {
	for i := range facts {
		ff := &facts[i]
		if ff.Lang != "bash" {
			continue
		}
		set := map[string]bool{}
		for _, f := range r.g.FileEdges[ff.File] {
			set[f] = true
		}
		n := len(set)
		for _, b := range r.scope(ff).wildcards {
			for _, f := range b.target.Files {
				if f != ff.File {
					set[f] = true
				}
			}
		}
		if len(set) > n {
			r.g.FileEdges[ff.File] = sortedSet(set)
		}
	}
}

// resolveFile resolves one file, recovering any panic into an error.
func (r *resolver) resolveFile(ff *codeintel.FileFacts) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("resolving %s: %v", ff.File, p)
		}
	}()
	if resolveFaultHook != nil {
		resolveFaultHook(ff.File)
	}
	r.recordFileImports(ff)
	r.stampFile(ff, false)
	return nil
}

// recordFileImports adds an external node for every import of ff that names
// no repository file (REQ-210, REQ-408).
func (r *resolver) recordFileImports(ff *codeintel.FileFacts) {
	sc := r.scope(ff)
	set := map[string]bool{}
	add := func(b binding) {
		if b.target.External != nil {
			set[r.external(*b.target.External)] = true
		}
	}
	for _, bs := range sc.byName {
		for _, b := range bs {
			add(b)
		}
	}
	for _, b := range sc.wildcards {
		add(b)
	}
	if len(set) > 0 {
		if r.g.FileImports == nil {
			r.g.FileImports = map[string][]string{}
		}
		r.g.FileImports[ff.File] = sortedSet(set)
	}
}

func (r *resolver) external(ref codeintel.ExternalRef) string {
	id := ref.ID()
	if r.g.External == nil {
		r.g.External = map[string]*ExternalNode{}
	}
	if r.g.External[id] == nil {
		r.g.External[id] = &ExternalNode{ID: id, Package: ref.Package, Ecosystem: ref.Ecosystem}
	}
	return id
}

// scope returns ff's resolved import bindings, computed once.
func (r *resolver) scope(ff *codeintel.FileFacts) *fileScope {
	if sc := r.scopes[ff.File]; sc != nil {
		return sc
	}
	sc := &fileScope{byName: map[string][]binding{}}
	for _, im := range ff.Imports {
		b := binding{im: im, target: r.imports.Resolve(ff, im)}
		if im.Kind == codeintel.ImportWildcard {
			sc.wildcards = append(sc.wildcards, b)
		} else if im.Name != "" {
			sc.byName[im.Name] = append(sc.byName[im.Name], b)
		}
	}
	r.scopes[ff.File] = sc
	return sc
}

// stampFile writes the labelled edges of every definition in ff. With
// nameOnly, origins come from candidate counts alone (the REQ-209 fallback).
func (r *resolver) stampFile(ff *codeintel.FileFacts, nameOnly bool) {
	for _, df := range ff.Defs {
		src := r.g.Symbols[df.ID]
		if src == nil {
			continue
		}
		best := map[string]Edge{}
		externals := map[string]bool{}
		for _, site := range df.Sites {
			cands := r.candidates(df.ID, site.Name)
			var sel selection
			if !nameOnly {
				sel = r.resolveSite(ff, df, site, cands)
			}
			if nameOnly && len(cands) == 1 {
				sel = selection{origin: OriginNameUnique, selected: map[string]bool{cands[0]: true}}
			}
			kind := edgeKind(site.Kind, site.Field)
			reason := sel.reason
			switch {
			case nameOnly:
				reason = reasonUndecided
			case sel.origin != "":
				reason = reasonOutranked
			case reason == "":
				reason = reasonUndecided
			}
			for _, c := range cands {
				origin := OriginNameAmbiguous
				if sel.selected[c] {
					origin = sel.origin
				} else {
					r.ambiguity[df.ID+"\x00"+c] = reason
				}
				e := Edge{To: c, Kind: kind, Origin: origin, Confidence: Confidence(origin)}
				if prev, ok := best[c]; !ok || stronger(e, prev) {
					best[c] = e
				}
			}
			for _, x := range sel.externals {
				externals[x] = true
			}
		}
		edges := make([]Edge, 0, len(src.Out)+len(externals))
		for _, to := range src.Out {
			e, ok := best[to]
			if !ok { // defensive: every Out target has a site
				e = Edge{To: to, Kind: KindReferences, Origin: OriginNameAmbiguous, Confidence: ConfidenceNameAmbiguous}
			}
			edges = append(edges, e)
		}
		for _, x := range sortedSet(externals) {
			edges = append(edges, Edge{To: x, Kind: KindImports, Origin: OriginImportResolved, Confidence: ConfidenceImportResolved})
		}
		if len(edges) > 0 {
			src.Edges = edges
		} else {
			src.Edges = nil
		}
	}
}

// stronger orders edges for one target: higher confidence, then kind rank.
func stronger(a, b Edge) bool {
	if a.Confidence != b.Confidence {
		return a.Confidence > b.Confidence
	}
	return kindRank[a.Kind] < kindRank[b.Kind]
}

// candidates are the Out targets a site's name matches: every definition of
// the name, excluding the source itself and nodes pruned by the cap.
func (r *resolver) candidates(self, name string) []string {
	var out []string
	for _, id := range r.nameIndex[name] {
		if id == self {
			continue
		}
		if _, ok := r.g.Symbols[id]; ok {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func (r *resolver) pick(cands []string, keep func(*SymbolNode) bool) map[string]bool {
	out := map[string]bool{}
	for _, c := range cands {
		if keep(r.g.Symbols[c]) {
			out[c] = true
		}
	}
	return out
}

func (r *resolver) resolveSite(ff *codeintel.FileFacts, df codeintel.DefFact, s codeintel.RefSite, cands []string) selection {
	// 1. Local scope (REQ-201). A bare name bound locally either is one of
	// the candidates (a nested definition) or shadows them all.
	if s.Receiver == "" && s.Bound {
		sel := r.pick(cands, func(n *SymbolNode) bool {
			return n.File == ff.File && r.defLineCol(n) == [2]int{s.BoundLine, s.BoundCol}
		})
		if len(sel) > 0 {
			return selection{origin: OriginLocalScope, selected: sel}
		}
		return selection{decided: true, reason: reasonShadowed}
	}

	// 2. Import binding (REQ-202, REQ-210).
	if sel, ok := r.byImport(ff, df, s, cands); ok {
		return sel
	}

	// A definition matches a reference only within the reference's language
	// family: a Go call never reaches a Python function of the same name.
	fam := family(ff.Lang)
	pool := r.filter(cands, func(n *SymbolNode) bool { return family(n.Lang) == fam })

	// 3. Receiver typing (REQ-205): an explicit receiver whose type is
	// known, or the implicit receiver of a bare call in Java, Kotlin, or C++.
	if s.Receiver != "" {
		if t := r.receiverType(ff, df, s, pool); t != "" {
			if sel := r.pick(pool, func(n *SymbolNode) bool { return r.owner[n.ID] == t }); len(sel) > 0 {
				return selection{origin: OriginReceiverTyped, selected: sel}
			}
			if !r.typeNames[t] {
				// The receiver is of a type no repository file defines (a
				// standard-library or dependency type): no candidate is it.
				return selection{decided: true, reason: reasonExternalType}
			}
		}
	} else if ff.ImplicitThis && df.Owner != "" {
		if sel := r.pick(pool, func(n *SymbolNode) bool { return r.owner[n.ID] == df.Owner }); len(sel) > 0 {
			return selection{origin: OriginReceiverTyped, selected: sel}
		}
	}
	if len(pool) == 0 {
		return selection{reason: reasonForeignLang}
	}
	if s.Receiver == "" && !ff.ImplicitThis {
		// Without an implicit receiver, a bare call cannot reach a method.
		pool = r.filter(pool, func(n *SymbolNode) bool { return r.owner[n.ID] == "" })
		if len(pool) == 0 {
			return selection{reason: reasonMethodOnly}
		}
	}

	// 4. Same file (REQ-206).
	if sel := r.pick(pool, func(n *SymbolNode) bool { return n.File == ff.File }); len(sel) == 1 {
		return selection{origin: OriginSameFile, selected: sel}
	}
	// 5. Same package or directory (REQ-207).
	dir := path.Dir(ff.File)
	if sel := r.pick(pool, func(n *SymbolNode) bool { return path.Dir(n.File) == dir }); len(sel) == 1 {
		return selection{origin: OriginSamePackage, selected: sel}
	}
	// 6. Unique name (REQ-208).
	if len(pool) == 1 {
		return selection{origin: OriginNameUnique, selected: map[string]bool{pool[0]: true}}
	}
	return selection{reason: reasonUndecided}
}

func (r *resolver) filter(cands []string, keep func(*SymbolNode) bool) []string {
	var out []string
	for _, c := range cands {
		if keep(r.g.Symbols[c]) {
			out = append(out, c)
		}
	}
	return out
}

// family groups languages that call one another by name.
func family(lang string) string {
	switch lang {
	case "javascript", "typescript", "tsx":
		return "js"
	case "c", "cpp":
		return "c"
	case "java", "kotlin":
		return "jvm"
	}
	return lang
}

func (r *resolver) defLineCol(n *SymbolNode) [2]int { return r.pos[n.ID] }

func inFiles(files []string) func(*SymbolNode) bool {
	set := make(map[string]bool, len(files))
	for _, f := range files {
		set[f] = true
	}
	return func(n *SymbolNode) bool { return set[n.File] }
}

// byImport applies import bindings: a bare name bound by a named, default, or
// wildcard import, or a receiver bound by a namespace, default, or class
// import. ok=false means no binding applies.
func (r *resolver) byImport(ff *codeintel.FileFacts, df codeintel.DefFact, s codeintel.RefSite, cands []string) (selection, bool) {
	sc := r.scope(ff)
	if s.Receiver == "" {
		for _, b := range sc.byName[s.Name] {
			if b.target.External != nil {
				return selection{decided: true, reason: reasonExternalName, externals: []string{r.external(*b.target.External)}}, true
			}
			if b.im.Kind == codeintel.ImportNamespace || b.target.Namespace {
				continue
			}
			src := b.im.Source
			if b.im.Kind == codeintel.ImportDefault || src == "" {
				src = s.Name
			}
			in := inFiles(b.target.Files)
			if sel := r.pick(cands, func(n *SymbolNode) bool { return in(n) && n.Name == src }); len(sel) > 0 {
				return selection{origin: OriginImportResolved, selected: sel}, true
			}
		}
		for _, b := range sc.wildcards {
			in := inFiles(b.target.Files)
			if sel := r.pick(cands, in); len(sel) > 0 {
				return selection{origin: OriginImportResolved, selected: sel}, true
			}
		}
		return selection{}, false
	}
	recv := s.Receiver
	for _, self := range ff.SelfNames {
		if recv == self {
			return selection{}, false
		}
	}
	for _, b := range sc.byName[recv] {
		if b.target.External != nil {
			return selection{decided: true, reason: reasonExternalName, externals: []string{r.external(*b.target.External)}}, true
		}
		in := inFiles(b.target.Files)
		var sel map[string]bool
		switch {
		case b.im.Kind == codeintel.ImportNamespace || b.im.Kind == codeintel.ImportDefault || b.target.Namespace:
			sel = r.pick(cands, in)
		default: // a class imported by name: Class.member
			sel = r.pick(cands, func(n *SymbolNode) bool { return in(n) && r.owner[n.ID] == b.im.Source })
		}
		if len(sel) > 0 {
			return selection{origin: OriginImportResolved, selected: sel}, true
		}
	}
	return selection{}, false
}

// receiverType determines the type a member reference's receiver holds. The
// receiver is a chain "head.f1.f2": the head is self/this (the enclosing
// type), a typed binding visible at the site (declaration, annotation,
// constructor, Go receiver), a field of the enclosing type, or a type name (a
// static call); each further segment is a field of the type so far.
func (r *resolver) receiverType(ff *codeintel.FileFacts, df codeintel.DefFact, s codeintel.RefSite, cands []string) string {
	parts := splitReceiver(s.Receiver)
	if len(parts) == 0 {
		return ""
	}
	head := parts[0]
	t := ""
	for _, self := range ff.SelfNames {
		if head == self {
			t = df.Owner
		}
	}
	if t == "" && !isSelf(head, ff.SelfNames) {
		t = r.bindingType(ff, head, s.Offset, 3)
		if t == "" && df.Owner != "" && (ff.ImplicitThis || len(parts) > 1) {
			t = r.fieldType(ff, df.Owner, head, 3)
		}
		if t == "" && len(parts) == 1 {
			for _, c := range cands {
				if r.owner[c] == head {
					return head
				}
			}
		}
	}
	for _, field := range parts[1:] {
		if t == "" {
			return ""
		}
		t = r.fieldType(ff, t, field, 3)
	}
	return t
}

func isSelf(v string, selves []string) bool {
	for _, s := range selves {
		if v == s {
			return true
		}
	}
	return false
}

// splitReceiver splits a receiver chain on ".", "->", "?.", and "!!.". A
// receiver containing a call, index, or other expression yields nil.
func splitReceiver(recv string) []string {
	for _, bad := range []string{"(", "[", " ", "\"", "'"} {
		if strings.Contains(recv, bad) {
			return nil
		}
	}
	recv = strings.NewReplacer("?.", ".", "!!.", ".", "->", ".").Replace(recv)
	parts := strings.Split(recv, ".")
	for _, p := range parts {
		if p == "" {
			return nil
		}
	}
	return parts
}

// bindingType resolves the type of the innermost local binding of v whose
// scope contains offset in ff.
func (r *resolver) bindingType(ff *codeintel.FileFacts, v string, offset int, depth int) string {
	if depth == 0 {
		return ""
	}
	var best *codeintel.TypeBinding
	for i := range ff.Types {
		b := &ff.Types[i]
		if b.Field || b.Var != v || offset < b.ScopeStart || offset >= b.ScopeEnd {
			continue
		}
		if best == nil || b.ScopeEnd-b.ScopeStart < best.ScopeEnd-best.ScopeStart {
			best = b
		}
	}
	if best == nil {
		return ""
	}
	return r.bindingResult(ff, best, depth)
}

// fieldType resolves the declared type of field on container: the binding in
// ff first, then one in container's directory, then a unique one elsewhere.
func (r *resolver) fieldType(ff *codeintel.FileFacts, container, field string, depth int) string {
	if depth == 0 {
		return ""
	}
	fbs := r.fields[container+"\x00"+field]
	if len(fbs) == 0 {
		return ""
	}
	pickFB := func(keep func(fieldBinding) bool) *fieldBinding {
		var found *fieldBinding
		for i := range fbs {
			if keep(fbs[i]) {
				if found != nil {
					return nil
				}
				found = &fbs[i]
			}
		}
		return found
	}
	fb := pickFB(func(b fieldBinding) bool { return b.ff.File == ff.File })
	if fb == nil {
		dir := path.Dir(ff.File)
		fb = pickFB(func(b fieldBinding) bool { return path.Dir(b.ff.File) == dir })
	}
	if fb == nil && len(fbs) == 1 {
		fb = &fbs[0]
	}
	if fb == nil {
		return ""
	}
	return r.bindingResult(fb.ff, fb.b, depth)
}

func (r *resolver) bindingResult(ff *codeintel.FileFacts, b *codeintel.TypeBinding, depth int) string {
	// A qualifier is a package import (`testing.T`, `store.New()`) or, for a
	// call, a receiver variable (`s.Store()`).
	var qualFiles map[string]bool
	recvType := ""
	if b.Qualifier != "" {
		if bs := r.scope(ff).byName[b.Qualifier]; len(bs) > 0 {
			qualFiles = map[string]bool{}
			for _, bb := range bs {
				if bb.target.External != nil {
					return externalType
				}
				for _, f := range bb.target.Files {
					qualFiles[f] = true
				}
			}
		} else if b.Call != "" && depth > 1 {
			recvType = r.bindingType(ff, b.Qualifier, b.Offset, depth-1)
			if recvType == externalType {
				return externalType
			}
		}
	}
	switch {
	case b.Type != "":
		return b.Type
	case b.Call != "":
		if b.Index == 0 && r.typeNames[b.Call] && recvType == "" {
			return b.Call // a constructor or class call
		}
		var cands []retEntry
		for _, e := range r.returns[b.Call] {
			switch {
			case e.rt.Index != b.Index:
			case qualFiles != nil && !qualFiles[e.ff.File]:
			case recvType != "" && e.rt.Owner != recvType:
			case qualFiles == nil && recvType == "" && b.Qualifier == "" && e.rt.Owner != "":
			default:
				cands = append(cands, e)
			}
		}
		e := pickReturn(ff, cands)
		if e == nil {
			return ""
		}
		if e.rt.Qualifier != "" {
			for _, bb := range r.scope(e.ff).byName[e.rt.Qualifier] {
				if bb.target.External != nil {
					return externalType
				}
			}
		}
		return e.rt.Type
	case b.Alias != "":
		return r.bindingType(ff, b.Alias, b.Offset, depth-1)
	}
	return ""
}

// pickReturn chooses the declared result for a call: the one in the calling
// file, else in its directory, else the only one; agreeing types count once.
func pickReturn(ff *codeintel.FileFacts, cands []retEntry) *retEntry {
	unique := func(keep func(retEntry) bool) *retEntry {
		var found *retEntry
		for i := range cands {
			if !keep(cands[i]) {
				continue
			}
			if found != nil && (found.rt.Type != cands[i].rt.Type || found.rt.Qualifier != cands[i].rt.Qualifier) {
				return nil
			}
			if found == nil {
				found = &cands[i]
			}
		}
		return found
	}
	if e := unique(func(e retEntry) bool { return e.ff.File == ff.File }); e != nil {
		return e
	}
	dir := path.Dir(ff.File)
	if e := unique(func(e retEntry) bool { return path.Dir(e.ff.File) == dir }); e != nil {
		return e
	}
	return unique(func(retEntry) bool { return true })
}

// isTypeKind reports definition kinds that can own methods.
func isTypeKind(kind string) bool {
	switch kind {
	case "class", "interface", "type", "struct", "enum", "object", "trait":
		return true
	}
	return false
}

// finalizeEdges builds the reverse labelled index.
func (g *Graph) finalizeEdges() {
	g.inEdges = map[string][]Edge{}
	for _, id := range g.Order {
		for _, e := range g.Symbols[id].Edges {
			g.inEdges[e.To] = append(g.inEdges[e.To], Edge{To: id, Kind: e.Kind, Origin: e.Origin, Confidence: e.Confidence})
		}
	}
}
