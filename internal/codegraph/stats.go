package codegraph

// ResolutionStats summarizes the labelled edges of one edge kind.
type ResolutionStats struct {
	Kind     string         `json:"kind"`
	Total    int            `json:"total"`
	ByOrigin map[string]int `json:"by_origin"`
	// Resolved counts edges with an origin stronger than name_ambiguous.
	Resolved int `json:"resolved"`
	// AmbiguousByReason splits the name_ambiguous edges by why their site
	// selected no candidate: shadowed_by_local, bound_to_external_import,
	// receiver_of_external_type, bare_call_matches_only_methods,
	// matches_only_other_languages, and outranked_by_selected_candidate (a
	// stronger origin chose another definition) are proven coincidental name
	// matches;
	// undecided edges are the ones the resolver could not settle.
	AmbiguousByReason map[string]int `json:"ambiguous_by_reason"`
}

// Share is the fraction of edges stronger than name_ambiguous.
func (s ResolutionStats) Share() float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.Resolved) / float64(s.Total)
}

// Stats returns the resolution summary for edges of kind (e.g. KindCalls).
// Edges to external nodes are not counted.
func (g *Graph) Stats(kind string) ResolutionStats {
	st := ResolutionStats{Kind: kind, ByOrigin: map[string]int{}, AmbiguousByReason: map[string]int{}}
	for _, id := range g.Order {
		for _, e := range g.Symbols[id].Edges {
			if e.Kind != kind || g.IsExternal(e.To) {
				continue
			}
			st.Total++
			st.ByOrigin[e.Origin]++
			if e.Origin == OriginNameAmbiguous {
				reason := g.ambiguity[id+"\x00"+e.To]
				if reason == "" {
					reason = reasonUndecided
				}
				st.AmbiguousByReason[reason]++
			} else {
				st.Resolved++
			}
		}
	}
	return st
}
