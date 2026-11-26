package mcp

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func surfaceServer(t *testing.T, yaml, override string) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.md"), []byte("# Fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if yaml != "" {
		_ = os.MkdirAll(filepath.Join(root, ".okf"), 0o755)
		if err := os.WriteFile(filepath.Join(root, ".okf", "config.yaml"), []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var warn bytes.Buffer
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: pagedRepo{n: 1}, ToolProfile: override, Warnings: &warn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, warn.String()
}

// surfaced lists the registered profile-filterable tools.
func surfaced(s *Server) []string {
	var out []string
	for _, tool := range surfaceCatalog(s.intelligenceSpecs()) {
		if s.HasTool(tool.Name) {
			out = append(out, tool.Name)
		}
	}
	sort.Strings(out)
	return out
}

var (
	leanTools    = []string{"get_answer", "get_blast_radius", "get_change_risk", "get_risk", "get_symbol", "search_codebase"}
	defaultTools = []string{"get_answer", "get_architecture", "get_blast_radius", "get_change_risk", "get_overview", "get_risk", "get_symbol", "get_why", "search_codebase"}
	// coreTools include the Canon-mandated analysis tools, which no profile
	// may remove.
	coreTools = []string{"get_artifact", "find_decisions", "get_related", "get_summary", "get_context", "code_for_artifact", "artifacts_for_symbol", "search_concepts", "outline", "compression_stats",
		"get_health", "get_dead_code", "get_hotspots", "get_ownership", "get_graph_centrality", "get_communities", "get_cycles"}
)

// TestToolProfiles pins each profile's tool list and proves authority and
// other core tools are registered under every profile (OKF-6XT62SP2VB99
// REQ-501, REQ-504).
func TestToolProfiles(t *testing.T) {
	var all []string
	for _, tool := range surfaceCatalog(intelligence.ToolSpecs()) {
		if !tool.OptIn {
			all = append(all, tool.Name)
		}
	}
	for profile, want := range map[string][]string{"lean": leanTools, "default": defaultTools, "": defaultTools, "all": all} {
		s, warn := surfaceServer(t, "", profile)
		if got := surfaced(s); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("profile %q:\n got %v\nwant %v", profile, got, want)
		}
		if warn != "" {
			t.Errorf("profile %q: unexpected warning %q", profile, warn)
		}
		for _, name := range coreTools {
			if !s.HasTool(name) {
				t.Errorf("profile %q: core tool %s must always be registered", profile, name)
			}
		}
	}
}

// TestToolProfileConfigAddRemoveAndOverride covers configured profiles,
// add-then-remove ordering, and --tools precedence (REQ-502, REQ-503).
func TestToolProfileConfigAddRemoveAndOverride(t *testing.T) {
	cfg := "mcp:\n  tools:\n    profile: lean\n    add: [get_execution_flows, get_overview]\n    remove: [get_overview, get_risk]\n"
	s, warn := surfaceServer(t, cfg, "")
	if warn != "" {
		t.Errorf("unexpected warning %q", warn)
	}
	got := strings.Join(surfaced(s), ",")
	if got != "get_answer,get_blast_radius,get_change_risk,get_execution_flows,get_symbol,search_codebase" {
		t.Errorf("lean + add - remove = %s", got)
	}
	s, _ = surfaceServer(t, cfg, "all")
	if s.HasTool("get_overview") || s.HasTool("get_risk") || !s.HasTool("get_execution_flows") {
		t.Error("--tools overrides the profile but configured add/remove still apply")
	}
	if ts := LoadToolSurface(t.TempDir()); ts.Profile != "" || ts.Add != nil {
		t.Errorf("missing config should load the zero surface, got %+v", ts)
	}
}

// TestToolProfileUnknownFallsBack proves unknown profile or tool names fall
// back to the default profile with a warning naming the value.
func TestToolProfileUnknownFallsBack(t *testing.T) {
	cases := map[string]string{
		"mcp:\n  tools:\n    profile: huge\n":                         `unknown MCP tool profile "huge"`,
		"mcp:\n  tools:\n    profile: lean\n    add: [get_nothing]\n": `unknown MCP tool "get_nothing"`,
	}
	for cfg, want := range cases {
		s, warn := surfaceServer(t, cfg, "")
		if !strings.Contains(warn, want) || !strings.Contains(warn, "using the default MCP tool profile") {
			t.Errorf("warning %q should contain %q", warn, want)
		}
		if got := surfaced(s); strings.Join(got, ",") != strings.Join(defaultTools, ",") {
			t.Errorf("fallback surface = %v", got)
		}
	}
	s, warn := surfaceServer(t, "", "tiny")
	if !strings.Contains(warn, `"tiny"`) || strings.Join(surfaced(s), ",") != strings.Join(defaultTools, ",") {
		t.Errorf("unknown --tools value should fall back to default: %q %v", warn, surfaced(s))
	}
	// Removing an authority tool is refused, not a fallback.
	s, warn = surfaceServer(t, "mcp:\n  tools:\n    profile: lean\n    remove: [get_artifact]\n", "")
	if !s.HasTool("get_artifact") || !strings.Contains(warn, "always registered") {
		t.Errorf("authority tools cannot be removed: %q", warn)
	}
	if strings.Join(surfaced(s), ",") != strings.Join(leanTools, ",") {
		t.Errorf("a refused removal must not change the profile: %v", surfaced(s))
	}
}

// TestOptInToolRegistration proves a state-writing tool registers only when
// named in add, annotated not read-only and not destructive (REQ-505, REQ-506).
func TestOptInToolRegistration(t *testing.T) {
	extraIntelligenceSpecs = []intelligence.ToolSpec{{Name: "set_test_finding_status", Mode: "get_overview", OptIn: true,
		Description: "test-only state-writing tool", Params: []intelligence.ToolParam{{Name: "id", Type: intelligence.ParamString}}}}
	t.Cleanup(func() { extraIntelligenceSpecs = nil })

	s, _ := surfaceServer(t, "", "all")
	if s.HasTool("set_test_finding_status") {
		t.Error("opt-in tool must not register under the all profile")
	}
	s, warn := surfaceServer(t, "mcp:\n  tools:\n    add: [set_test_finding_status]\n", "")
	if warn != "" {
		t.Errorf("unexpected warning %q", warn)
	}
	tool := s.mcpServer.GetTool("set_test_finding_status")
	if tool == nil {
		t.Fatal("opt-in tool named in add must register")
	}
	ann := tool.Tool.Annotations
	if ann.ReadOnlyHint == nil || *ann.ReadOnlyHint || ann.DestructiveHint == nil || *ann.DestructiveHint {
		t.Errorf("opt-in annotations = readOnly %v destructive %v, want false/false", ann.ReadOnlyHint, ann.DestructiveHint)
	}
	if ro := s.mcpServer.GetTool("get_answer").Tool.Annotations.ReadOnlyHint; ro == nil || !*ro {
		t.Error("read-only intelligence tools keep readOnlyHint true")
	}
}

// TestCanonMandatedToolsSurviveRemoval proves the analysis tools Accepted
// Canon requires stay registered even when a profile or remove list would
// drop them.
func TestCanonMandatedToolsSurviveRemoval(t *testing.T) {
	cfg := "mcp:\n  tools:\n    profile: lean\n    remove: [get_hotspots, get_health]\n"
	s, warn := surfaceServer(t, cfg, "")
	for _, name := range []string{"get_health", "get_dead_code", "get_hotspots", "get_ownership", "get_graph_centrality", "get_communities", "get_cycles"} {
		if !s.HasTool(name) {
			t.Errorf("%s is required by Canon and must always be registered", name)
		}
	}
	if !strings.Contains(warn, "always registered") {
		t.Errorf("removing a Canon-mandated tool should warn, got %q", warn)
	}
}
