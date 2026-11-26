package codegraph

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// provenCoincidental are the ambiguity reasons under which the resolver proved
// a name match is not the target (see resolve.go).
var provenCoincidental = []string{
	reasonShadowed, reasonExternalName, reasonExternalType, reasonMethodOnly, reasonForeignLang, reasonOutranked,
}

// BenchmarkResolutionShare builds the graph of the Pyra repository and reports
// the share of calls edges with an origin stronger than name_ambiguous
// (OKF-N3GWW3KZRC56 success metric; non-blocking). It also reports the share
// among edges the resolver could decide, excluding name matches it proved
// coincidental. Run: go test ./internal/codegraph -bench ResolutionShare -run ^$
func BenchmarkResolutionShare(b *testing.B) {
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
	var st ResolutionStats
	for i := 0; i < b.N; i++ {
		g, err := Build(codeintel.NewOps(nil, root), []string{root}, Options{})
		if err != nil {
			b.Fatal(err)
		}
		st = g.Stats(KindCalls)
	}
	proven := 0
	for _, r := range provenCoincidental {
		proven += st.AmbiguousByReason[r]
	}
	b.ReportMetric(float64(st.Total), "calls_edges")
	b.ReportMetric(100*st.Share(), "pct_resolved")
	if decidable := st.Total - proven; decidable > 0 {
		b.ReportMetric(100*float64(st.Resolved)/float64(decidable), "pct_resolved_of_decidable")
	}
	b.ReportMetric(float64(st.AmbiguousByReason[reasonUndecided]), "undecided_edges")
}

// TestResolutionIsOffline builds and resolves the polyglot fixture with the
// network denied (REQ-704).
func TestResolutionIsOffline(t *testing.T) {
	testkit.WithNoNetwork(t)
	g := buildTree(t, testkit.PolyglotGraphFixture())
	if st := g.Stats(KindCalls); st.Total == 0 {
		t.Fatal("no calls edges resolved")
	}
}
