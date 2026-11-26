package codeintel

import (
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
)

// This file exposes a small, read-only view of a parsed file for analysis
// packages outside codeintel (for example internal/contracts) that run their
// own tree-sitter queries. It hides the runtime's types so callers depend only
// on codeintel.

// ParsedFile is one parsed source file.
type ParsedFile struct {
	eng *Engine
	p   *parsed
}

// Node is a read-only syntax node. The zero Node is "absent".
type Node struct {
	n *gts.Node
	p *parsed
}

// Capture is one named query capture.
type Capture struct {
	Name string
	Node Node
}

// Match is one query match.
type Match struct {
	Captures []Capture
}

// Get returns the first capture named name.
func (m Match) Get(name string) Node {
	for _, c := range m.Captures {
		if c.Name == name {
			return c.Node
		}
	}
	return Node{}
}

// Parse parses the file at rel (relative to the working root, confined to it).
func (o *Ops) Parse(rel string) (*ParsedFile, error) {
	openPath, err := o.confinedPath(rel)
	if err != nil {
		return nil, err
	}
	p, err := o.eng.parseFile(openPath, o.rel(openPath))
	if err != nil {
		return nil, err
	}
	return &ParsedFile{eng: o.eng, p: p}, nil
}

// Lang is the file's registry language name.
func (f *ParsedFile) Lang() string { return f.p.lang.Name }

// Profile returns the language profile of the parsed file.
func (f *ParsedFile) Profile() Profile { return f.p.lang.Profile }

// Path is the file's path relative to the working root.
func (f *ParsedFile) Path() string { return f.p.rel }

// Source is the file content.
func (f *ParsedFile) Source() []byte { return f.p.src }

// Root is the tree's root node.
func (f *ParsedFile) Root() Node { return Node{n: f.p.tree.RootNode(), p: f.p} }

type customQueryKey struct{ lang, src string }

var (
	customQueriesMu sync.Mutex
	customQueries   = map[customQueryKey]*gts.Query{}
)

// Query runs a tree-sitter query over the file. Compiled queries are cached per
// language and query text.
func (f *ParsedFile) Query(src string) ([]Match, error) {
	key := customQueryKey{f.p.lang.Name, src}
	customQueriesMu.Lock()
	q, ok := customQueries[key]
	if !ok {
		var err error
		q, err = gts.NewQuery(src, f.p.lang.Grammar)
		if err != nil {
			customQueriesMu.Unlock()
			return nil, err
		}
		customQueries[key] = q
	}
	customQueriesMu.Unlock()
	var out []Match
	for _, m := range q.Execute(f.p.tree) {
		mm := Match{}
		for _, c := range m.Captures {
			mm.Captures = append(mm.Captures, Capture{Name: c.Name, Node: Node{n: c.Node, p: f.p}})
		}
		out = append(out, mm)
	}
	return out, nil
}

// IsZero reports an absent node.
func (n Node) IsZero() bool { return n.n == nil }

// Type is the node kind ("" when absent).
func (n Node) Type() string {
	if n.n == nil {
		return ""
	}
	return n.n.Type(n.p.lang.Grammar)
}

// Text is the node's source text.
func (n Node) Text() string {
	if n.n == nil {
		return ""
	}
	return n.n.Text(n.p.src)
}

// Line is the 1-based start line.
func (n Node) Line() int {
	if n.n == nil {
		return 0
	}
	return int(n.n.StartPoint().Row) + 1
}

// StartByte and EndByte bound the node's source.
func (n Node) StartByte() int {
	if n.n == nil {
		return 0
	}
	return int(n.n.StartByte())
}

func (n Node) EndByte() int {
	if n.n == nil {
		return 0
	}
	return int(n.n.EndByte())
}

// IsNamed reports a named (non-token) node.
func (n Node) IsNamed() bool { return n.n != nil && n.n.IsNamed() }

// Parent is the enclosing node.
func (n Node) Parent() Node {
	if n.n == nil {
		return Node{}
	}
	pn := n.n.Parent()
	if pn == nil {
		return Node{}
	}
	return Node{n: pn, p: n.p}
}

// Field returns the child in the named grammar field.
func (n Node) Field(name string) Node {
	if n.n == nil {
		return Node{}
	}
	c := n.n.ChildByFieldName(name, n.p.lang.Grammar)
	if c == nil {
		return Node{}
	}
	return Node{n: c, p: n.p}
}

// Children returns the named children.
func (n Node) Children() []Node {
	if n.n == nil {
		return nil
	}
	out := make([]Node, 0, n.n.NamedChildCount())
	for i := 0; i < n.n.NamedChildCount(); i++ {
		if c := n.n.NamedChild(i); c != nil {
			out = append(out, Node{n: c, p: n.p})
		}
	}
	return out
}

// AllChildren returns every child, including anonymous tokens.
func (n Node) AllChildren() []Node {
	if n.n == nil {
		return nil
	}
	out := make([]Node, 0, n.n.ChildCount())
	for i := 0; i < n.n.ChildCount(); i++ {
		if c := n.n.Child(i); c != nil {
			out = append(out, Node{n: c, p: n.p})
		}
	}
	return out
}

// FirstChild returns the first named child of kind (any kind when "").
func (n Node) FirstChild(kind string) Node {
	for _, c := range n.Children() {
		if kind == "" || c.Type() == kind {
			return c
		}
	}
	return Node{}
}

// Same reports whether two nodes span the same source.
func (n Node) Same(o Node) bool {
	return n.n != nil && o.n != nil && n.StartByte() == o.StartByte() && n.EndByte() == o.EndByte() && n.Type() == o.Type()
}

// Ancestor returns the nearest ancestor of kind.
func (n Node) Ancestor(kind string) Node {
	for a := n.Parent(); !a.IsZero(); a = a.Parent() {
		if a.Type() == kind {
			return a
		}
	}
	return Node{}
}

// Dump renders the subtree with field names, for tests and diagnostics.
func (n Node) Dump() string {
	var b strings.Builder
	var walk func(x *gts.Node, field string, depth int)
	walk = func(x *gts.Node, field string, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		if field != "" {
			b.WriteString(field + ": ")
		}
		b.WriteString(x.Type(n.p.lang.Grammar))
		if x.NamedChildCount() == 0 {
			b.WriteString(" `" + x.Text(n.p.src) + "`")
		}
		b.WriteString("\n")
		for i := 0; i < x.ChildCount(); i++ {
			c := x.Child(i)
			if c.IsNamed() {
				walk(c, x.FieldNameForChild(i, n.p.lang.Grammar), depth+1)
			}
		}
	}
	if n.n != nil {
		walk(n.n, "", 0)
	}
	return b.String()
}
