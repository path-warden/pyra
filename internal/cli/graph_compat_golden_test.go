package cli

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// updateGraphCompatGolden rewrites testdata/graph-compat. These goldens were
// captured before graph edge resolution (OKF-N3GWW3KZRC56) and pin the
// `pyra graph` subviews and `pyra dead-code` byte for byte (REQ-304–REQ-306).
// Do not rewrite them to absorb a behavior change.
var updateGraphCompatGolden = flag.Bool("update-graph-compat-golden", false, "rewrite internal/cli/testdata/graph-compat")

func polyglotRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, testkit.PolyglotGraphFixture())
	return root
}

// runWithFlags runs a command's RunE with flags set, restoring them afterward,
// and returns stdout with the temporary root replaced by $ROOT.
func runWithFlags(t *testing.T, cmd *cobra.Command, run func(*cobra.Command, []string) error, root string, flags map[string]string) string {
	t.Helper()
	for k, v := range flags {
		prev := cmd.Flags().Lookup(k).Value.String()
		if err := cmd.Flags().Set(k, v); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Flags().Set(k, prev) })
	}
	out := captureStdout(t, func() {
		// Dead-code rows print through fatih/color, whose writer is bound to
		// the process stdout at init; point it at the captured stdout.
		prevOut := color.Output
		color.Output = os.Stdout
		defer func() { color.Output = prevOut }()
		if err := run(cmd, []string{root}); err != nil {
			t.Fatal(err)
		}
	})
	return string(normalizeGateRoot(root, []byte(out)))
}

// TestGraphCompatGolden pins `pyra graph` (every subview, text and JSON) and
// `pyra dead-code` (text and JSON) on the existing fixtures.
func TestGraphCompatGolden(t *testing.T) {
	repos := map[string]func(t *testing.T) string{
		"basic":    graphRepo,
		"polyglot": polyglotRepo,
		"deadcode": deadCodeRepo,
	}
	views := []struct {
		name  string
		cmd   *cobra.Command
		run   func(*cobra.Command, []string) error
		flags map[string]string
	}{
		{"centrality.txt", graphCmd, runGraph, map[string]string{"centrality": "true"}},
		{"communities.txt", graphCmd, runGraph, map[string]string{"communities": "true"}},
		{"cycles.txt", graphCmd, runGraph, map[string]string{"cycles": "true"}},
		{"reachability.txt", graphCmd, runGraph, map[string]string{"reachability": "true"}},
		{"centrality.json", graphCmd, runGraph, map[string]string{"centrality": "true", "json": "true"}},
		{"communities.json", graphCmd, runGraph, map[string]string{"communities": "true", "json": "true"}},
		{"cycles.json", graphCmd, runGraph, map[string]string{"cycles": "true", "json": "true"}},
		{"reachability.json", graphCmd, runGraph, map[string]string{"reachability": "true", "json": "true"}},
		{"deadcode.txt", deadCodeCmd, runDeadCode, map[string]string{}},
		{"deadcode.json", deadCodeCmd, runDeadCode, map[string]string{"json": "true"}},
	}
	for repoName, setup := range repos {
		root := setup(t)
		for _, v := range views {
			t.Run(repoName+"/"+v.name, func(t *testing.T) {
				got := runWithFlags(t, v.cmd, v.run, root, v.flags)
				compareGraphCompatGolden(t, filepath.Join("testdata", "graph-compat", repoName, v.name), got)
			})
		}
	}
}

func compareGraphCompatGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGraphCompatGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing graph compat golden %s: %v", path, err)
	}
	if string(want) != got {
		t.Fatalf("output drifted from %s\n--- want\n%s\n--- got\n%s", path, want, strings.TrimSpace(got))
	}
}

// TestGateRiskGoldenPinsWillBreak guards the premise of OKF-N3GWW3KZRC56
// REQ-307: the byte-compared `gate --risk` golden must contain a will_break
// directive, so TestGateGolden proves edge resolution leaves it unchanged.
func TestGateRiskGoldenPinsWillBreak(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "gate-golden", "risk-staged.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"risk-will-break"`) {
		t.Fatal("risk-staged gate golden has no will_break directive")
	}
}

// TestGraphHelpGolden pins the `pyra graph --help` description, which must
// describe the edge origins, the confidence floor, and the JSON edges field
// while keeping the betweenness/Leiden deferral (OKF-N3GWW3KZRC56 REQ-603).
func TestGraphHelpGolden(t *testing.T) {
	for _, want := range []string{"local_scope 0.95", "name_ambiguous 0.30", "0.50 by default", `"edges" array`, "Leiden are intentionally not used"} {
		if !strings.Contains(graphCmd.Long, want) {
			t.Errorf("pyra graph --help lacks %q", want)
		}
	}
	compareGraphCompatGolden(t, filepath.Join("testdata", "graph-help.txt"), graphCmd.Long+"\n")
}

// TestRunGraph_EdgesJSON: the --edges subview reports every labelled edge
// with kind, origin, and confidence, plus external nodes and resolution counts.
func TestRunGraph_EdgesJSON(t *testing.T) {
	root := polyglotRepo(t)
	out := runWithFlags(t, graphCmd, runGraph, root, map[string]string{"edges": "true", "json": "true"})
	var payload struct {
		Edges []struct {
			From, To, Kind, Origin string
			Confidence             float64
		} `json:"edges"`
		External []struct {
			ID string `json:"id"`
		} `json:"external"`
		Resolution map[string]struct {
			Total int `json:"total"`
		} `json:"resolution"`
		Default float64 `json:"default_min_confidence"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("edges JSON: %v\n%s", err, out)
	}
	if len(payload.Edges) == 0 || payload.Resolution["calls"].Total == 0 || payload.Default != 0.5 {
		t.Fatalf("edges payload = %+v", payload)
	}
	if len(payload.External) != 1 || payload.External[0].ID != "external:npm:react" {
		t.Errorf("external = %+v", payload.External)
	}
	filtered := runWithFlags(t, graphCmd, runGraph, root, map[string]string{"edges": "true", "json": "true", "min-confidence": "0.5"})
	payload.Edges = nil
	if err := json.Unmarshal([]byte(filtered), &payload); err != nil {
		t.Fatal(err)
	}
	for _, e := range payload.Edges {
		if e.Origin == "name_ambiguous" {
			t.Fatalf("--min-confidence 0.5 kept %+v", e)
		}
	}
}
