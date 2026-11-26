package cli

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
)

var graphCmd = &cobra.Command{
	Use:   "graph [store]",
	Short: "Build and query the code dependency graph (deterministic, offline)",
	Long: `Build a two-tier (file + symbol) dependency graph from code intelligence
over the configured code roots, then query it. Subviews (choose one; --centrality
is the default):

  --centrality     rank symbols by PageRank (the hubs)
  --communities    logical modules via label propagation
  --cycles         dependency cycles (strongly-connected components)
  --reachability   symbols reachable from entry points vs. the unreachable rest
  --edges          labelled edges: kind, resolution origin, and confidence

Every reference edge links a name to every definition of that name, and is
labelled with how it was resolved. Origins, strongest first, with their fixed
confidence: local_scope 0.95, import_resolved 0.90, receiver_typed 0.85,
same_file 0.75, same_package 0.65, name_unique 0.55, name_ambiguous 0.30. Edge
kinds are calls, references, imports, extends, implements, and type_use.
Imports no repository file defines become external package nodes
("external:<ecosystem>:<package>"), which the analyses above never include.

The analyses above use every edge, whatever its confidence, so their output is
unchanged by resolution. Traversals (the get_blast_radius,
get_dependency_path, and get_execution_flows MCP tools) apply a confidence
floor, 0.50 by default, which excludes name_ambiguous edges.

With --json, --edges prints an "edges" array of {from, to, kind, origin,
confidence}, the external nodes, and per-kind resolution counts;
--min-confidence filters it. The other subviews' JSON is unchanged.

Read-only, offline, no LLM; deterministic (identical repo state → identical
output). Algorithms are standard and self-contained (PageRank, label propagation,
Tarjan SCC); betweenness centrality and Leiden are intentionally not used.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runGraph,
}

func init() {
	rootCmd.AddCommand(graphCmd)
	graphCmd.Flags().Bool("centrality", false, "Rank symbols by PageRank (default view)")
	graphCmd.Flags().Bool("communities", false, "Show label-propagation communities")
	graphCmd.Flags().Bool("cycles", false, "Show dependency cycles (SCCs)")
	graphCmd.Flags().Bool("reachability", false, "Show reachable vs. unreachable symbols")
	graphCmd.Flags().Bool("edges", false, "Show labelled edges (kind, origin, confidence)")
	graphCmd.Flags().Float64("min-confidence", 0, "With --edges, only edges at or above this confidence (0–1)")
	graphCmd.Flags().Int("limit", 20, "Max rows for the centrality and edges views")
	graphCmd.Flags().String("scope", "", "Restrict the graph to a subdirectory")
	graphCmd.Flags().Int("node-cap", 0, "Cap the number of symbol nodes (0 = no cap)")
	graphCmd.Flags().Bool("json", false, "Output as JSON")
}

func runGraph(cmd *cobra.Command, args []string) error {
	storeRoot := "."
	if len(args) == 1 {
		storeRoot = args[0]
	}
	jsonOut, _ := cmd.Flags().GetBool("json")
	limit, _ := cmd.Flags().GetInt("limit")
	scope, _ := cmd.Flags().GetString("scope")
	nodeCap, _ := cmd.Flags().GetInt("node-cap")

	cfg, err := config.Load(storeRoot)
	if err != nil {
		return err
	}
	ops := codeintel.NewOps(nil, storeRoot)
	var roots []string
	for _, r := range cfg.CodeRoots {
		roots = append(roots, filepath.Join(storeRoot, r))
	}
	opts := codegraph.Options{NodeCap: nodeCap}
	if scope != "" {
		opts.Scope = filepath.Join(storeRoot, scope)
	}
	g, err := codegraph.Build(ops, roots, opts)
	if err != nil {
		return err
	}

	comm, _ := cmd.Flags().GetBool("communities")
	cyc, _ := cmd.Flags().GetBool("cycles")
	reach, _ := cmd.Flags().GetBool("reachability")
	edges, _ := cmd.Flags().GetBool("edges")
	minConf, _ := cmd.Flags().GetFloat64("min-confidence")

	switch {
	case edges:
		return renderEdges(g, limit, minConf, jsonOut)
	case comm:
		return renderCommunities(g, jsonOut)
	case cyc:
		return renderCycles(g, jsonOut)
	case reach:
		return renderReachability(g, jsonOut)
	default: // centrality
		return renderCentrality(g, limit, jsonOut)
	}
}

func graphHeader(g *codegraph.Graph) {
	fmt.Printf("pyra graph — %d symbols\n", g.NodeCount())
	if g.Truncated {
		fmt.Println("(graph truncated by --node-cap)")
	}
}

func renderCentrality(g *codegraph.Graph, limit int, jsonOut bool) error {
	top := g.TopCentral(limit)
	if jsonOut {
		printJSON(map[string]any{"total": g.NodeCount(), "truncated": g.Truncated, "centrality": top})
		return nil
	}
	graphHeader(g)
	fmt.Printf("Top %d by PageRank:\n", len(top))
	for _, c := range top {
		fmt.Printf("  %.5f  %s\n", c.Score, c.ID)
	}
	return nil
}

func renderCommunities(g *codegraph.Graph, jsonOut bool) error {
	cs := g.Communities()
	if jsonOut {
		printJSON(map[string]any{"total": g.NodeCount(), "communities": cs})
		return nil
	}
	graphHeader(g)
	fmt.Printf("%d communities:\n", len(cs))
	for _, c := range cs {
		fmt.Printf("  community %d (%d symbols)\n", c.ID, len(c.Members))
		for _, m := range c.Members {
			fmt.Printf("    %s\n", m)
		}
	}
	return nil
}

func renderCycles(g *codegraph.Graph, jsonOut bool) error {
	cycles := g.Cycles()
	if jsonOut {
		printJSON(map[string]any{"cycles": cycles})
		return nil
	}
	graphHeader(g)
	if len(cycles) == 0 {
		fmt.Println("No dependency cycles.")
		return nil
	}
	fmt.Printf("%d cycle(s):\n", len(cycles))
	for i, c := range cycles {
		fmt.Printf("  cycle %d (%d symbols): %v\n", i, len(c), c)
	}
	return nil
}

func renderReachability(g *codegraph.Graph, jsonOut bool) error {
	r := g.Reachability()
	if jsonOut {
		printJSON(r)
		return nil
	}
	graphHeader(g)
	fmt.Printf("Entry points: %d · reachable: %d · unreachable: %d\n",
		len(r.EntryPoints), len(r.Reachable), len(r.Unreachable))
	for _, id := range r.Unreachable {
		fmt.Printf("  unreachable: %s\n", id)
	}
	return nil
}

// graphEdge is one labelled edge in `pyra graph --edges` output.
type graphEdge struct {
	From       string  `json:"from"`
	To         string  `json:"to"`
	Kind       string  `json:"kind"`
	Origin     string  `json:"origin"`
	Confidence float64 `json:"confidence"`
}

// renderEdges prints the labelled edges (OKF-N3GWW3KZRC56 REQ-603).
func renderEdges(g *codegraph.Graph, limit int, minConf float64, jsonOut bool) error {
	var edges []graphEdge
	for _, id := range g.Order {
		for _, e := range g.Symbols[id].Edges {
			if e.Confidence >= minConf {
				edges = append(edges, graphEdge{From: id, To: e.To, Kind: e.Kind, Origin: e.Origin, Confidence: e.Confidence})
			}
		}
	}
	external := make([]*codegraph.ExternalNode, 0, len(g.External))
	for _, n := range g.External {
		external = append(external, n)
	}
	sort.Slice(external, func(i, j int) bool { return external[i].ID < external[j].ID })
	kinds := []string{codegraph.KindCalls, codegraph.KindReferences, codegraph.KindTypeUse, codegraph.KindExtends, codegraph.KindImplements}
	resolution := map[string]codegraph.ResolutionStats{}
	for _, k := range kinds {
		if st := g.Stats(k); st.Total > 0 {
			resolution[k] = st
		}
	}
	if jsonOut {
		if edges == nil {
			edges = []graphEdge{}
		}
		printJSON(map[string]any{
			"total": g.NodeCount(), "truncated": g.Truncated, "min_confidence": minConf,
			"default_min_confidence": codegraph.DefaultMinConfidence,
			"edges":                  edges, "external": external, "resolution": resolution, "diagnostics": g.Diagnostics,
		})
		return nil
	}
	graphHeader(g)
	fmt.Printf("%d labelled edge(s); traversal floor %.2f excludes name_ambiguous\n", len(edges), codegraph.DefaultMinConfidence)
	for _, k := range kinds {
		st, ok := resolution[k]
		if !ok {
			continue
		}
		fmt.Printf("  %-10s %6d edges, %5.1f%% above name_ambiguous\n", k, st.Total, 100*st.Share())
	}
	fmt.Printf("%d external package node(s)\n", len(external))
	shown := edges
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	for _, e := range shown {
		fmt.Printf("  %s -> %s  %s %s %.2f\n", e.From, e.To, e.Kind, e.Origin, e.Confidence)
	}
	if len(shown) < len(edges) {
		fmt.Printf("  ... %d more (raise --limit or use --json)\n", len(edges)-len(shown))
	}
	for _, d := range g.Diagnostics {
		fmt.Printf("diagnostic: %s\n", d)
	}
	return nil
}
