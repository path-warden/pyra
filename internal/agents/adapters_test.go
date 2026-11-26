package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefinitionsIncludeAllAdapters(t *testing.T) {
	got := Definitions()
	want := []ID{Claude, Codex, VSCode, Cursor, OpenCode, Hermes, Pi, Kiro}
	if len(got) != len(want) {
		t.Fatalf("definitions=%v", got)
	}
	for i, d := range got {
		if d.ID != want[i] {
			t.Fatalf("definitions=%v", got)
		}
	}
}
func TestBuildPlanNewAdaptersPreservesCRLFAndUnrelated(t *testing.T) {
	root := canonicalTempDir(t)
	p := filepath.Join(root, ".vscode", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	existing := []byte("{\r\n  \"unrelated\": {\"keep\": true}\r\n}\r\n")
	if err := os.WriteFile(p, existing, 0644); err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(BuildOptions{StoreRoot: root, Selected: []ID{VSCode}})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, c := range plan.Changes {
		if c.Path == p {
			got = c.Bytes
		}
	}
	if !strings.Contains(string(got), "unrelated") || !strings.Contains(string(got), "\r\n") {
		t.Fatalf("content not preserved: %q", got)
	}
	again, err := BuildPlan(BuildOptions{StoreRoot: root, Selected: []ID{VSCode}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range again.Changes {
		if c.Path == p && string(c.Bytes) != string(got) {
			t.Fatal("not idempotent")
		}
	}
}
