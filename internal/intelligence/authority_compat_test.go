package intelligence

import (
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/canon"
	"github.com/chasedputnam/pyra/internal/canon/gate"
	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/canon/relate"
	"github.com/chasedputnam/pyra/internal/config"
)

// authorityFixture contains only deterministic Canon input. Intelligence state
// is added separately below so this test cannot accidentally make it authoritative.
//
//go:embed testdata/authority/canon/*.md
var authorityFixture embed.FS

func copyAuthorityFixture(t *testing.T, root string) {
	t.Helper()
	err := fs.WalkDir(authorityFixture, "testdata/authority/canon", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel("testdata/authority", path)
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(authorityFixture, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeIntelligenceState(t *testing.T, root, state string) {
	t.Helper()
	if state == "absent" {
		return
	}
	dir := filepath.Join(root, ".pyra", "intelligence")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name, contents := "state.json", `{"schema":1,"status":"`+state+`"}`
	if state == "disabled" {
		name, contents = "disabled", "true\n"
	}
	if state == "locked" {
		name, contents = ".lock", "authority-compatibility-fixture\n"
	}
	if state == "rebuilding" {
		name, contents = "rebuilding.json", `{"schema":1,"status":"rebuilding"}`
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

type relationshipSnapshot struct {
	Edges   map[string][]relate.Edge `json:"edges"`
	Inbound map[string][]relate.Edge `json:"inbound"`
	Issues  []string                 `json:"issues"`
}

func authorityOutputs(t *testing.T, root string) ([]byte, []byte) {
	t.Helper()
	cfg := config.Default()
	got, err := gate.Run(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	gateJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}

	arts, err := canon.LoadCorpus(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]relate.Entry, 0, len(arts))
	for _, art := range arts {
		entries = append(entries, relate.Entry{ID: art.ID, Type: art.Type, Status: art.Status, Retired: art.Retired, Path: art.Path, Aliases: art.Aliases, Product: art.Product})
	}
	graph, issues := relate.Build(entries, relate.DefaultSpecs())
	if graph == nil {
		t.Fatal("relationship graph is nil")
	}
	relJSON, err := json.Marshal(relationshipSnapshot{Edges: graph.Edges, Inbound: graph.Inbound, Issues: issueCodes(issues)})
	if err != nil {
		t.Fatal(err)
	}
	return gateJSON, relJSON
}

func issueCodes(issues []model.Issue) []string {
	codes := make([]string, len(issues))
	for i, issue := range issues {
		codes[i] = issue.Code
	}
	return codes
}

func TestAuthorityCompatibilityAcrossIntelligenceStates(t *testing.T) {
	states := []string{"disabled", "absent", "healthy", "stale", "locked", "corrupt", "rebuilding"}
	baselineRoot := t.TempDir()
	copyAuthorityFixture(t, baselineRoot)
	wantGate, wantRelationships := authorityOutputs(t, baselineRoot)
	var baselineResult gate.Result
	if err := json.Unmarshal(wantGate, &baselineResult); err != nil {
		t.Fatal(err)
	}
	if !baselineResult.Passed() {
		t.Fatalf("authority fixture must pass baseline gate: %+v", baselineResult)
	}

	for _, state := range states {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			copyAuthorityFixture(t, root)
			writeIntelligenceState(t, root, state)
			gotGate, gotRelationships := authorityOutputs(t, root)
			if !reflect.DeepEqual(gotGate, wantGate) {
				t.Fatalf("gate output changed with intelligence state %q:\nwant %s\n got %s", state, wantGate, gotGate)
			}
			if !reflect.DeepEqual(gotRelationships, wantRelationships) {
				t.Fatalf("relationship output changed with intelligence state %q:\nwant %s\n got %s", state, wantRelationships, gotRelationships)
			}
			var gotResult gate.Result
			if err := json.Unmarshal(gotGate, &gotResult); err != nil {
				t.Fatal(err)
			}
			if gotResult.Passed() != baselineResult.Passed() {
				t.Fatalf("gate exit semantics changed with intelligence state %q", state)
			}
		})
	}
}
