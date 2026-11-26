package intelligence

import (
	"context"
	"testing"
)

// OKF-N3GWW3KZRC56 REQ-302: the graph-traversal tools declare min_confidence
// and pass it to the analyzer; other tools report it as ignored.
func TestToolSpecs_MinConfidence(t *testing.T) {
	for _, name := range []string{"get_blast_radius", "get_dependency_path", "get_execution_flows"} {
		spec, ok := ToolSpecByName(name)
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		req, ignored := spec.Request(map[string]any{"min_confidence": 0.3})
		if len(ignored) != 0 || req.MinConfidence == nil || *req.MinConfidence != 0.3 {
			t.Errorf("%s: min_confidence not parsed (req %+v, ignored %v)", name, req.MinConfidence, ignored)
		}
		if bad, _ := spec.Request(map[string]any{"min_confidence": 7}); bad.MinConfidence != nil {
			t.Errorf("%s: an out-of-range min_confidence must be dropped", name)
		}
	}
	spec, _ := ToolSpecByName("get_answer")
	if _, ignored := spec.Request(map[string]any{"min_confidence": 0.3}); len(ignored) != 1 || ignored[0] != "min_confidence" {
		t.Errorf("get_answer must report min_confidence as ignored, got %v", ignored)
	}

	f := &fakeAnalyzer{}
	r, err := NewRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.WithAnalyzer(f)
	floor := 0.7
	for _, mode := range []string{"get_blast_radius", "get_dependency_path", "get_execution_flows"} {
		if _, err := r.Query(context.Background(), QueryRequest{Mode: mode, Text: "a b", MinConfidence: &floor}); err != nil {
			t.Fatal(err)
		}
	}
	if f.blast.MinConfidence == nil || *f.blast.MinConfidence != floor {
		t.Errorf("blast radius floor = %v", f.blast.MinConfidence)
	}
	if f.pathFloor == nil || *f.pathFloor != floor || f.flowsFloor == nil || *f.flowsFloor != floor {
		t.Errorf("path/flows floors = %v, %v", f.pathFloor, f.flowsFloor)
	}
}
