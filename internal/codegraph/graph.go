// Package codegraph builds a persistent, in-memory two-tier code graph from one
// codeintel walk of the code roots, and runs standard whole-graph analyses:
// PageRank centrality, label-propagation communities, Tarjan strongly-connected
// components (cycles), and entry-point reachability.
//
// It lives outside internal/canon/... (like internal/codeintel, on which it
// depends); the authority path may not import it (a boundary test enforces this).
// It is an independent implementation — standard algorithms, no external graph
// library, no learned constants — and every analysis iterates nodes and neighbors
// in sorted symbol-id order with fixed iteration caps, so identical repository
// state yields byte-identical output.
package codegraph

// SymbolNode is one definition in the graph, keyed by its stable symbol-id.
type SymbolNode struct {
	ID       string   `json:"id"` // "<lang>:<rel>#<name>@<line>"
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	File     string   `json:"file"` // repo-relative
	Lang     string   `json:"lang"`
	Parent   string   `json:"parent,omitempty"` // enclosing def name, "" if top-level
	Exported bool     `json:"exported"`
	Out      []string `json:"out,omitempty"` // reference edges → target symbol-ids (sorted, deduped)
	// Edges labels every Out target with its kind, resolution origin, and
	// confidence, in Out order, followed by edges to external package nodes
	// (OKF-N3GWW3KZRC56 REQ-101). Analyses that predate edge resolution keep
	// iterating Out, so their output is unchanged.
	Edges []Edge `json:"edges,omitempty"`
}

// Edge is one labelled reference edge.
type Edge struct {
	To         string  `json:"to"`
	Kind       string  `json:"kind"`   // calls|references|imports|extends|implements|type_use
	Origin     string  `json:"origin"` // see edge_constants.go
	Confidence float64 `json:"confidence"`
}

// ExternalNode is a package no repository file defines, reached by an import
// (REQ-210). It is kept out of Symbols, so centrality, communities, cycles,
// and reachability never see it (REQ-301).
type ExternalNode struct {
	ID        string `json:"id"` // "external:<ecosystem>:<package>"
	Package   string `json:"package"`
	Ecosystem string `json:"ecosystem"`
}

// Options tunes a graph build.
type Options struct {
	Scope   string // optional subdirectory to restrict the graph
	NodeCap int    // 0 = no cap
}

// Graph is the built two-tier code graph.
type Graph struct {
	Symbols   map[string]*SymbolNode `json:"symbols"`
	Order     []string               `json:"order"`      // all symbol-ids, sorted (canonical iteration)
	In        map[string][]string    `json:"-"`          // reverse reference edges, sorted
	Files     map[string][]string    `json:"files"`      // file → symbol-ids it defines
	FileEdges map[string][]string    `json:"file_edges"` // file → files it depends on
	Truncated bool                   `json:"truncated"`
	// External holds the external package nodes, keyed by id.
	External map[string]*ExternalNode `json:"external,omitempty"`
	// FileImports lists, per file, the external nodes its imports reach.
	FileImports map[string][]string `json:"file_imports,omitempty"`
	// Diagnostics records files whose edges fell back to name matching
	// (REQ-209) and manifests import resolution could not read, sorted.
	Diagnostics []string `json:"diagnostics,omitempty"`

	inEdges   map[string][]Edge // reverse labelled edges: target → edges whose To is the source
	ambiguity map[string]string // from + "\x00" + to → why a name_ambiguous edge selected nothing
}

// NodeCount is the number of symbol nodes in the graph.
func (g *Graph) NodeCount() int { return len(g.Order) }
