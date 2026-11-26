package agents

import (
	"strings"
	"testing"
)

func TestParseIDsStableAndDeduplicated(t *testing.T) {
	got, err := ParseIDs([]string{"pi", "claude", "pi", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	want := []ID{Claude, Codex, Pi}
	if len(got) != len(want) {
		t.Fatalf("ParseIDs=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParseIDs=%v want %v", got, want)
		}
	}
}

func TestParseIDsRejectsUnknownWithSupportedList(t *testing.T) {
	_, err := ParseIDs([]string{"unknown"})
	if err == nil {
		t.Fatal("expected unsupported agent error")
	}
	for _, s := range []string{"unknown", "claude", "codex", "vscode", "cursor", "opencode", "hermes", "pi", "kiro"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q missing %q", err, s)
		}
	}
}

func TestRenderAgentsCreatesAndPreservesContent(t *testing.T) {
	got, err := renderAgents("# Existing\n\nKeep this.\n", RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "# Existing\n\nKeep this.\n") {
		t.Fatalf("existing content changed:\n%s", got)
	}
	for _, required := range []string{
		agentsBegin, agentsEnd, "pyra project", "pyra gate .", "find_decisions",
		"get_artifact", "get_context", "pyra rebuild .", "pyra relationships . --summary --validate",
		"regardless of skill, command, prompt, or workflow name", "Accepted Canon", "blocking",
		"Before design", "approved requirements", "applicable Canon", "explicit human approval",
		"Do not implement unapproved or failing authority", "stop and report", "test evidence",
		"_meta.omitted", "retry", "Canon governing <path>",
	} {
		if !strings.Contains(got, required) {
			t.Errorf("managed instructions missing %q", required)
		}
	}
	if words := len(strings.Fields(managedInstructions)); words > 250 {
		t.Errorf("managed instructions are too verbose: %d words (limit 250)", words)
	}

	again, err := renderAgents(got, RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if again != got {
		t.Errorf("render is not idempotent\nfirst:\n%s\nsecond:\n%s", got, again)
	}
	if strings.Count(again, agentsBegin) != 1 || strings.Count(again, agentsEnd) != 1 {
		t.Errorf("managed block duplicated:\n%s", again)
	}
}

func TestRenderAgentsUpdatesOwnedBlock(t *testing.T) {
	existing := "before\n" + agentsBegin + "\nold\n" + agentsEnd + "\nafter\n"
	got, err := renderAgents(existing, RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "\nold\n") || !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "after\n") {
		t.Fatalf("owned replacement damaged surrounding content:\n%s", got)
	}
}

func TestRenderAgentsRejectsMalformedMarkers(t *testing.T) {
	for _, existing := range []string{
		agentsBegin + "\nmissing end\n",
		agentsEnd + "\nmissing begin\n",
		agentsBegin + "\na\n" + agentsEnd + "\n" + agentsBegin + "\nb\n" + agentsEnd,
	} {
		if _, err := renderAgents(existing, RenderOptions{}); err == nil {
			t.Errorf("expected marker error for %q", existing)
		}
	}
}

// TestRenderAgentsKiroAppendixContextHooks proves the Kiro appendix describes
// the opt-in context hooks (OKF-6XT62SP2VB99 REQ-605) only when Kiro is selected.
func TestRenderAgentsKiroAppendixContextHooks(t *testing.T) {
	kiro, err := renderAgents("", RenderOptions{Selected: []ID{Kiro}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"### Kiro CLI harness", "pyra hooks install --context", "agentSpawn", "never blocks", "no pre-edit context channel"} {
		if !strings.Contains(kiro, want) {
			t.Errorf("Kiro appendix missing %q", want)
		}
	}
	plain, err := renderAgents("", RenderOptions{Selected: []ID{Claude}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "agentSpawn") {
		t.Error("the Kiro appendix must render only for the kiro agent")
	}
}
