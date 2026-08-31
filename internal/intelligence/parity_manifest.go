package intelligence

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed parity_manifest.json
var parityManifestJSON []byte

const (
	ParityManifestSchemaVersion = 1
	ParityKindCLI               = "cli"
	ParityKindMCP               = "mcp"
	ParityStatusPending         = "pending"
	ParityStatusImplemented     = "implemented"
	ParityStatusBlocked         = "blocked"
)

// ParityEntry records one observable Repowise capability and its Pyra mapping.
type ParityEntry struct {
	Kind           string   `json:"kind"`
	RepowiseName   string   `json:"repowise_name"`
	Capability     string   `json:"capability"`
	PyraRoute      string   `json:"pyra_route"`
	OwnerPhase     int      `json:"owner_phase"`
	RequirementIDs []string `json:"requirement_ids"`
	FixtureID      string   `json:"fixture_id"`
	Status         string   `json:"status"`
	Notes          string   `json:"notes,omitempty"`
}

// ParityManifest is the machine-readable Annex A/B parity ledger.
type ParityManifest struct {
	SchemaVersion int           `json:"schema_version"`
	CLI           []ParityEntry `json:"cli"`
	MCP           []ParityEntry `json:"mcp"`
}

var expectedCLI = []string{"augment", "init", "delete", "generate-claude-md", "costs", "update", "generate", "dead-code", "health", "risk", "decision", "coverage", "impacted-tests", "search", "ask", "context", "symbol", "why", "distill", "expand", "saved", "security", "corrections", "export", "hook", "agents", "uninstall", "status", "doctor", "watch", "serve", "mcp", "reindex", "restyle", "wiki-styles", "whats-new", "telemetry", "login", "logout", "whoami", "workspace"}
var expectedMCP = []string{"get_answer", "get_context", "get_symbol", "search_codebase", "get_risk", "get_change_risk", "get_why", "get_overview", "get_dead_code", "get_health", "list_repos", "get_architecture", "get_blast_radius", "get_dependency_path", "get_execution_flows", "generate_refactoring_code", "get_conformance"}

// LoadParityManifest loads the embedded ledger and validates its complete inventory.
func LoadParityManifest() (ParityManifest, error) {
	var manifest ParityManifest
	if err := json.Unmarshal(parityManifestJSON, &manifest); err != nil {
		return ParityManifest{}, fmt.Errorf("decode parity manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return ParityManifest{}, err
	}
	return manifest, nil
}

// RenderParityMarkdown renders the human-readable compatibility inventory from
// the validated machine manifest.
func RenderParityMarkdown() (string, error) {
	manifest, err := LoadParityManifest()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Repowise compatibility inventory\n\n")
	b.WriteString("Generated from `internal/intelligence/parity_manifest.json`; do not edit capability lists by hand.\n")
	render := func(title string, entries []ParityEntry) {
		implemented := 0
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.Status == ParityStatusImplemented {
				implemented++
			}
			names = append(names, "`"+entry.RepowiseName+"`")
		}
		fmt.Fprintf(&b, "\n## %s (%d/%d implemented)\n\n%s\n", title, implemented, len(entries), strings.Join(names, ", "))
	}
	render("CLI", manifest.CLI)
	render("MCP", manifest.MCP)
	return b.String(), nil
}

// Validate rejects malformed entries and requires exact Annex A/B inventories.
func (m ParityManifest) Validate() error {
	if m.SchemaVersion != ParityManifestSchemaVersion {
		return fmt.Errorf("parity manifest: unsupported schema version %d", m.SchemaVersion)
	}
	if err := validateEntries(m.CLI, ParityKindCLI, expectedCLI); err != nil {
		return fmt.Errorf("cli parity: %w", err)
	}
	if err := validateEntries(m.MCP, ParityKindMCP, expectedMCP); err != nil {
		return fmt.Errorf("mcp parity: %w", err)
	}
	return nil
}

func validateEntries(entries []ParityEntry, kind string, expected []string) error {
	expectedSet := make(map[string]struct{}, len(expected))
	for _, name := range expected {
		expectedSet[name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(entries))
	for i, entry := range entries {
		if entry.Kind != kind {
			return fmt.Errorf("entry %d has kind %q, want %q", i, entry.Kind, kind)
		}
		if strings.TrimSpace(entry.RepowiseName) == "" || strings.TrimSpace(entry.Capability) == "" || strings.TrimSpace(entry.PyraRoute) == "" {
			return fmt.Errorf("entry %d is missing capability name or Pyra route", i)
		}
		if entry.Capability != entry.RepowiseName {
			return fmt.Errorf("%q has capability %q, want %q", entry.RepowiseName, entry.Capability, entry.RepowiseName)
		}
		if _, ok := seen[entry.RepowiseName]; ok {
			return fmt.Errorf("duplicate capability %q", entry.RepowiseName)
		}
		seen[entry.RepowiseName] = struct{}{}
		if _, ok := expectedSet[entry.RepowiseName]; !ok {
			return fmt.Errorf("unknown capability %q", entry.RepowiseName)
		}
		if entry.OwnerPhase < 0 || entry.OwnerPhase > 9 {
			return fmt.Errorf("%q has invalid owner phase %d", entry.RepowiseName, entry.OwnerPhase)
		}
		if len(entry.RequirementIDs) == 0 {
			return fmt.Errorf("%q is missing requirement trace", entry.RepowiseName)
		}
		for _, requirement := range entry.RequirementIDs {
			if strings.TrimSpace(requirement) == "" {
				return fmt.Errorf("%q has an empty requirement ID", entry.RepowiseName)
			}
		}
		if strings.TrimSpace(entry.FixtureID) == "" {
			return fmt.Errorf("%q is missing fixture ID", entry.RepowiseName)
		}
		if entry.Status != ParityStatusPending && entry.Status != ParityStatusImplemented && entry.Status != ParityStatusBlocked {
			return fmt.Errorf("%q has unknown status %q", entry.RepowiseName, entry.Status)
		}
	}
	if len(seen) != len(expectedSet) {
		missing := make([]string, 0)
		for name := range expectedSet {
			if _, ok := seen[name]; !ok {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		return fmt.Errorf("wrong inventory: missing %v (got %d, want %d)", missing, len(entries), len(expected))
	}
	return nil
}
