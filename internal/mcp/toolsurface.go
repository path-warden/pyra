package mcp

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/intelligence"
)

// ToolSurface selects which intelligence tools the MCP server registers
// (OKF-6XT62SP2VB99 Requirement 5). It is read from .okf/config.yaml:
//
//	mcp:
//	  tools:
//	    profile: default   # default | lean | all
//	    add: [get_execution_flows]
//	    remove: [get_overview]
//
// Authority, code-navigation, and Reference tools are outside the surface and
// always registered (REQ-504).
type ToolSurface struct {
	Profile string   `yaml:"profile"`
	Add     []string `yaml:"add"`
	Remove  []string `yaml:"remove"`
}

// LoadToolSurface reads mcp.tools from <root>/.okf/config.yaml. A missing or
// unreadable file yields the zero surface (the default profile).
func LoadToolSurface(root string) ToolSurface {
	var fc struct {
		MCP struct {
			Tools ToolSurface `yaml:"tools"`
		} `yaml:"mcp"`
	}
	data, err := os.ReadFile(config.Path(root))
	if err != nil || yaml.Unmarshal(data, &fc) != nil {
		return ToolSurface{}
	}
	return fc.MCP.Tools
}

// surfaceTool is one profile-filterable tool.
type surfaceTool struct {
	Name     string
	Profiles []string
	OptIn    bool
}

// analysisSurface lists the legacy-handler tools the profiles govern. The
// legacy analysis tools get_health, get_dead_code, get_hotspots,
// get_ownership, get_graph_centrality, get_communities, and get_cycles are
// deliberately absent: Accepted Canon requires them whenever the MCP server
// runs (OKF-9YDTJPJ59W6X REQ-1003, the dead-code REQ-503, OKF-BGBM6E7V1CPH
// REQ-503, OKF-SGZ2E6T4HZZM REQ-602), so, like the authority tools, they are
// always registered.
var analysisSurface = []surfaceTool{
	// set_finding_status writes triage state (OKF-GZQ0FA2VP32F REQ-406).
	{Name: "set_finding_status", OptIn: true},
}

// surfaceCatalog is every profile-filterable tool, sorted by name.
func surfaceCatalog(specs []intelligence.ToolSpec) []surfaceTool {
	out := append([]surfaceTool(nil), analysisSurface...)
	for _, s := range specs {
		out = append(out, surfaceTool{Name: s.Name, Profiles: s.Profiles, OptIn: s.OptIn})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Resolve returns the enabled tool names for the surface, with override (the
// `pyra serve --tools` value) taking precedence over the configured profile
// (REQ-503). Additions and then removals apply after the profile (REQ-502);
// opt-in tools are enabled only by name in Add (REQ-505). Any unknown profile
// or tool name falls back to the plain default profile, with one warning per
// unknown value.
func (ts ToolSurface) Resolve(catalog []surfaceTool, override string, core func(string) bool) (map[string]bool, []string) {
	profile := strings.TrimSpace(ts.Profile)
	if o := strings.TrimSpace(override); o != "" {
		profile = o
	}
	if profile == "" {
		profile = intelligence.ProfileDefault
	}
	known := map[string]surfaceTool{}
	for _, t := range catalog {
		known[t.Name] = t
	}
	var warnings []string
	switch profile {
	case intelligence.ProfileDefault, intelligence.ProfileLean, intelligence.ProfileAll:
	default:
		warnings = append(warnings, fmt.Sprintf("unknown MCP tool profile %q", profile))
	}
	for _, list := range [][]string{ts.Add, ts.Remove} {
		for _, name := range list {
			name = strings.TrimSpace(name)
			if _, ok := known[name]; ok {
				continue
			}
			if core != nil && core(name) {
				warnings = append(warnings, fmt.Sprintf("MCP tool %q is always registered and cannot be added or removed", name))
				continue
			}
			warnings = append(warnings, fmt.Sprintf("unknown MCP tool %q in mcp.tools", name))
		}
	}
	add, remove := ts.Add, ts.Remove
	fallback := false
	for _, w := range warnings {
		if strings.HasPrefix(w, "unknown") {
			fallback = true
		}
	}
	if fallback {
		profile, add, remove = intelligence.ProfileDefault, nil, nil
		warnings = append(warnings, "using the default MCP tool profile")
	}

	enabled := map[string]bool{}
	for _, t := range catalog {
		if t.OptIn {
			continue
		}
		if profile == intelligence.ProfileAll || contains(t.Profiles, profile) {
			enabled[t.Name] = true
		}
	}
	for _, name := range add {
		if _, ok := known[strings.TrimSpace(name)]; ok {
			enabled[strings.TrimSpace(name)] = true
		}
	}
	for _, name := range remove {
		delete(enabled, strings.TrimSpace(name))
	}
	return enabled, warnings
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// applyToolSurface unregisters the profile-filterable tools the surface does
// not enable. It runs after every tool is registered, so authority tools are
// registered first and never filtered (REQ-504).
func (s *Server) applyToolSurface(opts ServerOptions) {
	ts := LoadToolSurface(opts.BundleDir)
	catalog := surfaceCatalog(s.intelligenceSpecs())
	inCatalog := map[string]bool{}
	for _, t := range catalog {
		inCatalog[t.Name] = true
	}
	core := func(name string) bool { return !inCatalog[name] && s.mcpServer.GetTool(name) != nil }
	enabled, warnings := ts.Resolve(catalog, opts.ToolProfile, core)
	warn := opts.Warnings
	if warn == nil {
		warn = os.Stderr
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintf(warn, "pyra serve: %s\n", w)
	}
	var drop []string
	for _, t := range catalog {
		if !enabled[t.Name] && s.mcpServer.GetTool(t.Name) != nil {
			drop = append(drop, t.Name)
		}
	}
	if len(drop) > 0 {
		s.mcpServer.DeleteTools(drop...)
	}
}

// IsOptIn reports whether name is an opt-in tool, registered only when
// mcp.tools.add names it (OKF-6XT62SP2VB99 REQ-505).
func IsOptIn(name string) bool {
	for _, t := range surfaceCatalog(intelligence.ToolSpecs()) {
		if t.Name == name {
			return t.OptIn
		}
	}
	return false
}
