package codegraph

import "sort"

// Hop is a node reached by a confidence-bounded traversal. MinConfidence is the
// lowest edge confidence on the strongest shortest path that reached it.
type Hop struct {
	ID            string
	Depth         int
	MinConfidence float64
}

// OutEdges returns the labelled outgoing edges of id, including edges to
// external nodes.
func (g *Graph) OutEdges(id string) []Edge {
	if n := g.Symbols[id]; n != nil {
		return n.Edges
	}
	return nil
}

// InEdges returns the labelled incoming edges of id; each Edge.To is the
// referencing symbol.
func (g *Graph) InEdges(id string) []Edge {
	if g.inEdges == nil {
		g.finalizeEdges()
	}
	return g.inEdges[id]
}

// IsExternal reports whether id is an external package node.
func (g *Graph) IsExternal(id string) bool {
	_, ok := g.External[id]
	return ok
}

// ReverseWithin returns the symbols that reach any root within depth hops over
// edges of confidence at least minConf (REQ-302), sorted by depth then id.
// Roots are not included.
func (g *Graph) ReverseWithin(roots []string, depth int, minConf float64) []Hop {
	return g.within(roots, depth, minConf, g.InEdges)
}

// ForwardWithin returns the symbols reachable from any root within depth hops
// over edges of confidence at least minConf, sorted by depth then id. External
// nodes and roots are not included.
func (g *Graph) ForwardWithin(roots []string, depth int, minConf float64) []Hop {
	return g.within(roots, depth, minConf, g.OutEdges)
}

// within is a breadth-first traversal that, at equal depth, keeps the path
// whose weakest edge is strongest. Neighbors are visited in sorted order.
func (g *Graph) within(roots []string, depth int, minConf float64, next func(string) []Edge) []Hop {
	best := map[string]Hop{}
	isRoot := map[string]bool{}
	frontier := append([]string(nil), roots...)
	sort.Strings(frontier)
	conf := map[string]float64{}
	for _, id := range frontier {
		isRoot[id] = true
		conf[id] = 1
	}
	for d := 1; (depth <= 0 || d <= depth) && len(frontier) > 0; d++ {
		level := map[string]float64{}
		for _, id := range frontier {
			for _, e := range next(id) {
				if e.Confidence < minConf || isRoot[e.To] || g.IsExternal(e.To) {
					continue
				}
				if _, seen := best[e.To]; seen {
					continue
				}
				c := conf[id]
				if e.Confidence < c {
					c = e.Confidence
				}
				if prev, ok := level[e.To]; !ok || c > prev {
					level[e.To] = c
				}
			}
		}
		frontier = frontier[:0]
		for id, c := range level {
			best[id] = Hop{ID: id, Depth: d, MinConfidence: c}
			conf[id] = c
			frontier = append(frontier, id)
		}
		sort.Strings(frontier)
	}
	out := make([]Hop, 0, len(best))
	for _, h := range best {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].ID < out[j].ID
	})
	return out
}
