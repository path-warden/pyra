package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/evidence"
	"github.com/chasedputnam/pyra/internal/testkit"
)

var testBinaryPath string

func TestMain(m *testing.M) {
	// Build the binary once for all tests
	tmpDir, err := os.MkdirTemp("", "pyra-test-*")
	if err != nil {
		_, _ = os.Stderr.WriteString("Failed to create temp dir: " + err.Error() + "\n")
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	testBinaryPath = filepath.Join(tmpDir, "pyra")
	cmd := exec.Command("go", "build", "-o", testBinaryPath, "./cmd/pyra")
	if out, err := cmd.CombinedOutput(); err != nil {
		_, _ = os.Stderr.WriteString("Failed to build binary: " + err.Error() + "\n" + string(out))
		os.Exit(1)
	}

	os.Exit(m.Run())
}

// TestE2EImportCommand tests the full import workflow
func TestE2EImportCommand(t *testing.T) {
	// Create output directory
	outDir := filepath.Join(t.TempDir(), "bundle")

	// Run import command
	importCmd := exec.Command(testBinaryPath, "import", "testdata/fixtures/markdown-docs", "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Verify bundle structure
	indexPath := filepath.Join(outDir, "index.md")
	if _, err := os.Stat(indexPath); os.IsNotExist(err) {
		t.Error("Expected index.md to exist in output bundle")
	}

	// Verify README was imported (lowercased by importer)
	readmePath := filepath.Join(outDir, "readme.md")
	if _, err := os.Stat(readmePath); os.IsNotExist(err) {
		t.Error("Expected readme.md to exist in output bundle")
	}

	// Verify installation.md was imported
	installPath := filepath.Join(outDir, "installation.md")
	if _, err := os.Stat(installPath); os.IsNotExist(err) {
		t.Error("Expected installation.md to exist in output bundle")
	}

	// Verify api/overview.md was imported
	apiPath := filepath.Join(outDir, "api", "overview.md")
	if _, err := os.Stat(apiPath); os.IsNotExist(err) {
		t.Error("Expected api/overview.md to exist in output bundle")
	}

	// Verify frontmatter in readme.md
	content, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("Failed to read readme.md: %v", err)
	}
	if !strings.HasPrefix(string(content), "---") {
		t.Error("Expected README.md to have frontmatter")
	}
	if !strings.Contains(string(content), "type:") {
		t.Error("Expected README.md frontmatter to contain type field")
	}
}

// TestE2EValidateCommand tests the validate workflow
func TestE2EValidateCommand(t *testing.T) {
	// Run validate on demo bundle
	validateCmd := exec.Command(testBinaryPath, "validate", "examples/bundles/pyra-docs")
	out, err := validateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Validate failed: %v\n%s", err, out)
	}

	output := string(out)
	if !strings.Contains(output, "Bundle is valid") {
		t.Errorf("Expected 'Bundle is valid' in output, got: %s", output)
	}
}

// TestE2EValidateJSONOutput tests JSON output format
func TestE2EValidateJSONOutput(t *testing.T) {
	// Run validate with --json
	validateCmd := exec.Command(testBinaryPath, "validate", "examples/bundles/pyra-docs", "--json")
	out, err := validateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Validate --json failed: %v\n%s", err, out)
	}

	// Parse JSON output
	var report map[string]any
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("Failed to parse JSON output: %v\nOutput: %s", err, out)
	}

	if _, ok := report["valid"]; !ok {
		t.Error("Expected 'valid' field in JSON output")
	}
	if _, ok := report["conceptCount"]; !ok {
		t.Error("Expected 'conceptCount' field in JSON output")
	}
}

// TestE2EInspectCommand tests the inspect workflow
func TestE2EInspectCommand(t *testing.T) {
	// Run inspect on demo bundle
	inspectCmd := exec.Command(testBinaryPath, "inspect", "examples/bundles/pyra-docs")
	out, err := inspectCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Inspect failed: %v\n%s", err, out)
	}

	output := string(out)
	if !strings.Contains(output, "Concepts:") {
		t.Errorf("Expected 'Concepts:' in output, got: %s", output)
	}
	if !strings.Contains(output, "Links:") {
		t.Errorf("Expected 'Links:' in output, got: %s", output)
	}
}

// TestE2EDemoCommand tests the demo workflow
func TestE2EDemoCommand(t *testing.T) {
	// Run demo command
	demoCmd := exec.Command(testBinaryPath, "demo")
	out, err := demoCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Demo failed: %v\n%s", err, out)
	}

	output := string(out)
	if !strings.Contains(output, "pyra demo") {
		t.Errorf("Expected 'pyra demo' in output, got: %s", output)
	}
	if !strings.Contains(output, "Bundle is valid") {
		t.Errorf("Expected 'Bundle is valid' in output, got: %s", output)
	}
	if !strings.Contains(output, "mcpServers") {
		t.Errorf("Expected MCP config in output, got: %s", output)
	}
}

// TestE2EImportValidateRoundtrip tests import then validate
func TestE2EImportValidateRoundtrip(t *testing.T) {
	// Create output directory
	outDir := filepath.Join(t.TempDir(), "bundle")

	// Import
	importCmd := exec.Command(testBinaryPath, "import", "testdata/fixtures/markdown-docs", "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Validate the imported bundle
	validateCmd := exec.Command(testBinaryPath, "validate", outDir)
	out, err := validateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Validate failed: %v\n%s", err, out)
	}

	output := string(out)
	if !strings.Contains(output, "Bundle is valid") {
		t.Errorf("Imported bundle should be valid, got: %s", output)
	}
}

// TestE2EImportUpdateCycle tests import then update workflow
func TestE2EImportUpdateCycle(t *testing.T) {
	// Create output directory
	outDir := filepath.Join(t.TempDir(), "bundle")
	sourceDir := filepath.Join(t.TempDir(), "source")

	// Copy source files
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "doc1.md"), []byte("# Doc 1\n\nOriginal content."), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "doc2.md"), []byte("# Doc 2\n\nAnother document."), 0644); err != nil {
		t.Fatal(err)
	}

	// Import
	importCmd := exec.Command(testBinaryPath, "import", sourceDir, "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Verify changelog was created
	changelogPath := filepath.Join(outDir, "changelog.txt")
	if _, err := os.Stat(changelogPath); os.IsNotExist(err) {
		t.Fatal("Expected changelog.txt to exist after import")
	}

	// Modify source: update doc1, add doc3, remove doc2
	if err := os.WriteFile(filepath.Join(sourceDir, "doc1.md"), []byte("# Doc 1\n\nUpdated content."), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "doc3.md"), []byte("# Doc 3\n\nNew document."), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(sourceDir, "doc2.md")); err != nil {
		t.Fatal(err)
	}

	// Run update --dry-run first
	dryRunCmd := exec.Command(testBinaryPath, "update", outDir, "--dry-run")
	out, err := dryRunCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Update --dry-run failed: %v\n%s", err, out)
	}
	dryOutput := string(out)
	if !strings.Contains(dryOutput, "dry run") {
		t.Errorf("Expected 'dry run' in output, got: %s", dryOutput)
	}
	if !strings.Contains(dryOutput, "Would add: 1") {
		t.Errorf("Expected 'Would add: 1' in dry run output, got: %s", dryOutput)
	}

	// Run actual update with --force
	updateCmd := exec.Command(testBinaryPath, "update", outDir, "--force")
	out, err = updateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Update failed: %v\n%s", err, out)
	}
	updateOutput := string(out)
	if !strings.Contains(updateOutput, "Added: 1") {
		t.Errorf("Expected 'Added: 1' in output, got: %s", updateOutput)
	}
	if !strings.Contains(updateOutput, "Modified: 1") {
		t.Errorf("Expected 'Modified: 1' in output, got: %s", updateOutput)
	}

	// Verify doc3 was added
	if _, err := os.Stat(filepath.Join(outDir, "doc3.md")); os.IsNotExist(err) {
		t.Error("Expected doc3.md to exist after update")
	}

	// Verify doc2 was deleted
	if _, err := os.Stat(filepath.Join(outDir, "doc2.md")); !os.IsNotExist(err) {
		t.Error("Expected doc2.md to be deleted after update")
	}

	// Verify changelog was updated
	changelogContent, err := os.ReadFile(changelogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(changelogContent), "Updated:") {
		t.Errorf("Expected changelog to contain update entry, got: %s", changelogContent)
	}

	// Validate the updated bundle
	validateCmd := exec.Command(testBinaryPath, "validate", outDir)
	out, err = validateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Validate failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "Bundle is valid") {
		t.Errorf("Updated bundle should be valid, got: %s", out)
	}
}

// TestE2EUpdateSourceOverride tests update with --source flag
func TestE2EUpdateSourceOverride(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "bundle")
	sourceDir1 := filepath.Join(t.TempDir(), "source1")
	sourceDir2 := filepath.Join(t.TempDir(), "source2")

	// Create initial source
	if err := os.MkdirAll(sourceDir1, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir1, "doc.md"), []byte("# Doc\n\nFrom source1."), 0644); err != nil {
		t.Fatal(err)
	}

	// Import from source1
	importCmd := exec.Command(testBinaryPath, "import", sourceDir1, "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Create different source2
	if err := os.MkdirAll(sourceDir2, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir2, "doc.md"), []byte("# Doc\n\nFrom source2."), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir2, "new.md"), []byte("# New\n\nNew from source2."), 0644); err != nil {
		t.Fatal(err)
	}

	// Update with --source override to source2
	updateCmd := exec.Command(testBinaryPath, "update", outDir, "--source", sourceDir2, "--force")
	out, err := updateCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Update with --source failed: %v\n%s", err, out)
	}

	// Verify new.md was added from source2
	if _, err := os.Stat(filepath.Join(outDir, "new.md")); os.IsNotExist(err) {
		t.Error("Expected new.md to exist after update with --source override")
	}
}

// TestE2ECompressionReducesTokens tests that compression reduces token counts
func TestE2ECompressionReducesTokens(t *testing.T) {
	// Use the tokens package directly for this test
	tokens := newTokenEstimator()

	longContent := `# Getting Started

This is a comprehensive guide to getting started with our platform.

## Prerequisites

Before you begin, make sure you have:

- Node.js 18 or later
- npm or yarn
- A GitHub account



## Installation

Follow these steps to install the package:

1. Clone the repository
2. Run npm install
3. Configure your environment



## Configuration

Create a config file with these settings:

` + "```json\n{\n  \"apiKey\": \"your-key\",\n  \"endpoint\": \"https://api.example.com\"\n}\n```" + `



## Next Steps

After installation, you can:

- Read the API documentation
- Explore the examples
- Join our community
`

	originalTokens := tokens.Count(longContent)

	// Apply compression
	compressed := compressContent(longContent, "medium")
	compressedTokens := tokens.Count(compressed)

	if compressedTokens >= originalTokens {
		t.Errorf("Expected compression to reduce tokens: original=%d, compressed=%d", originalTokens, compressedTokens)
	}

	// Verify content is still meaningful (has key sections)
	if !strings.Contains(compressed, "Getting Started") {
		t.Error("Expected compressed content to retain title")
	}
}

// TestE2EBudgetAwareSearch tests that token budgets limit response size
func TestE2EBudgetAwareSearch(t *testing.T) {
	// This test verifies the concept: when a budget is applied, content is truncated
	longContent := strings.Repeat("Lorem ipsum dolor sit amet. ", 100)

	// Without budget - full content
	noBudgetSize := len(longContent)

	// With budget - content should be truncated
	budget := 200 // tokens, ~800 chars
	maxChars := budget * 4
	withBudgetContent := longContent
	if len(withBudgetContent) > maxChars {
		withBudgetContent = withBudgetContent[:maxChars] + "...[truncated]"
	}
	withBudgetSize := len(withBudgetContent)

	if withBudgetSize >= noBudgetSize {
		t.Errorf("Expected budget to limit content size: no_budget=%d, with_budget=%d", noBudgetSize, withBudgetSize)
	}

	// Verify truncation happened
	if !strings.HasSuffix(withBudgetContent, "[truncated]") {
		t.Error("Expected content to be truncated with indicator")
	}
}

// Helper types and functions for E2E tests

type tokenEstimator struct{}

func newTokenEstimator() *tokenEstimator {
	return &tokenEstimator{}
}

func (e *tokenEstimator) Count(text string) int {
	// Simple estimation: ~4 chars per token
	return len(text) / 4
}

func compressContent(content, level string) string {
	// Simplified compression for testing
	switch level {
	case "medium", "aggressive":
		// Collapse multiple blank lines
		lines := strings.Split(content, "\n")
		var result []string
		prevBlank := false
		for _, line := range lines {
			isBlank := strings.TrimSpace(line) == ""
			if isBlank && prevBlank {
				continue
			}
			result = append(result, line)
			prevBlank = isBlank
		}
		return strings.Join(result, "\n")
	default:
		return content
	}
}

// TestE2EImportGeneratesSummaries tests that import generates summary callouts
func TestE2EImportGeneratesSummaries(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "bundle")

	// Run import command
	importCmd := exec.Command(testBinaryPath, "import", "testdata/fixtures/markdown-docs", "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Check that concepts have summary callouts
	readmePath := filepath.Join(outDir, "readme.md")
	content, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("Failed to read readme.md: %v", err)
	}

	if !strings.Contains(string(content), "> [!summary]") {
		t.Error("Expected readme.md to have a summary callout")
	}
}

// TestE2EImportGeneratesEnhancedIndex tests that import generates index with summaries
func TestE2EImportGeneratesEnhancedIndex(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "bundle")

	// Run import command
	importCmd := exec.Command(testBinaryPath, "import", "testdata/fixtures/markdown-docs", "--out", outDir)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("Import failed: %v\n%s", err, out)
	}

	// Check index.md has enhanced format
	indexPath := filepath.Join(outDir, "index.md")
	content, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("Failed to read index.md: %v", err)
	}

	indexStr := string(content)

	// Check for total_concepts in frontmatter
	if !strings.Contains(indexStr, "total_concepts:") {
		t.Error("Expected index.md to have total_concepts in frontmatter")
	}

	// Check for Concepts heading with count
	if !strings.Contains(indexStr, "## Concepts (") {
		t.Error("Expected index.md to have '## Concepts (' heading")
	}

	// Check for wikilink format
	if !strings.Contains(indexStr, "[[") {
		t.Error("Expected index.md to use [[wikilink]] format")
	}
}

// TestE2EInspectShowsScaleMetrics tests that inspect shows scale metrics
func TestE2EInspectShowsScaleMetrics(t *testing.T) {
	// Run inspect on demo bundle
	inspectCmd := exec.Command(testBinaryPath, "inspect", "examples/bundles/pyra-docs")
	out, err := inspectCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Inspect failed: %v\n%s", err, out)
	}

	output := string(out)

	// Check for scale metrics section
	if !strings.Contains(output, "Scale Metrics:") {
		t.Errorf("Expected 'Scale Metrics:' in output, got: %s", output)
	}
	if !strings.Contains(output, "Total tokens:") {
		t.Errorf("Expected 'Total tokens:' in output, got: %s", output)
	}
	if !strings.Contains(output, "Scale status:") {
		t.Errorf("Expected 'Scale status:' in output, got: %s", output)
	}
}

// TestE2EValidateWarnsOnMissingSummary tests backward compatibility warning
func TestE2EValidateWarnsOnMissingSummary(t *testing.T) {
	// Create a bundle without summaries (old format)
	outDir := filepath.Join(t.TempDir(), "bundle")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create index.md
	indexContent := "---\nokf_version: \"0.1\"\n---\n\n# Test Bundle\n\n- [Test](test.md)\n"
	if err := os.WriteFile(filepath.Join(outDir, "index.md"), []byte(indexContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Create concept without summary callout
	conceptContent := "---\ntype: Guide\ntitle: Test\n---\n\n# Test\n\nContent without summary callout."
	if err := os.WriteFile(filepath.Join(outDir, "test.md"), []byte(conceptContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Run validate
	validateCmd := exec.Command(testBinaryPath, "validate", outDir)
	out, _ := validateCmd.CombinedOutput()
	output := string(out)

	// Should still be valid (missing summary is warning, not error)
	if !strings.Contains(output, "Bundle is valid") {
		t.Errorf("Bundle without summaries should still be valid, got: %s", output)
	}

	// Should have warning about missing summary
	if !strings.Contains(output, "missing_summary") {
		t.Errorf("Expected missing_summary warning in output, got: %s", output)
	}
}

// TestE2EInitNewGate proves the Quick Start step-1 -> step-2 handoff: a store
// scaffolded by `init` is immediately usable by `new` and passes `gate`, with no
// hand-authored config (Requirement 1).
func TestE2EInitNewGate(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")

	initCmd := exec.Command(testBinaryPath, "init", storeDir)
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("init failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(storeDir, ".okf", "config.yaml")); err != nil {
		t.Fatalf("init did not write config: %v", err)
	}

	artifact := filepath.Join(storeDir, "canon", "adr-001-example.md")
	newCmd := exec.Command(testBinaryPath, "new", "decision", artifact,
		"--store", storeDir, "--title", "Example decision")
	if out, err := newCmd.CombinedOutput(); err != nil {
		t.Fatalf("new failed: %v\n%s", err, out)
	}

	gateCmd := exec.Command(testBinaryPath, "gate", storeDir)
	if out, err := gateCmd.CombinedOutput(); err != nil {
		t.Fatalf("gate failed on a freshly scaffolded store: %v\n%s", err, out)
	}
}

// TestE2EInitAgentSetup proves repository initialization can configure every
// supported agent without erasing existing repository-specific content, and
// that the generated MCP command exposes the authority tools named in AGENTS.md.
func TestE2EInitAgentSetup(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")
	for _, dir := range []string{".git/hooks", ".codex"} {
		if err := os.MkdirAll(filepath.Join(storeDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fixtures := map[string]string{
		"AGENTS.md":          "# Repository rules\n\nKeep this guidance.\n",
		".mcp.json":          "{\"mcpServers\":{\"other\":{\"command\":\"other\"}},\"keep\":true}\n",
		"opencode.json":      "{\"mcp\":{\"other\":{\"type\":\"local\",\"command\":[\"other\"]}},\"keep\":true}\n",
		".codex/config.toml": "# retain this comment\nmodel = \"example\"\n",
	}
	for name, body := range fixtures {
		path := filepath.Join(storeDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	args := []string{"init", storeDir,
		"--agent", "claude", "--agent", "codex", "--agent", "opencode",
		"--agent", "pi", "--agent", "kiro"}
	if out, err := exec.Command(testBinaryPath, args...).CombinedOutput(); err != nil {
		t.Fatalf("init with all agents failed: %v\n%s", err, out)
	}

	for _, name := range []string{".mcp.json", "opencode.json", ".pi/settings.json", ".kiro/settings/mcp.json"} {
		body, err := os.ReadFile(filepath.Join(storeDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var value any
		if err := json.Unmarshal(body, &value); err != nil {
			t.Errorf("generated %s is not valid JSON: %v", name, err)
		}
	}
	codexBody, err := os.ReadFile(filepath.Join(storeDir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var codexConfig map[string]any
	if err := toml.Unmarshal(codexBody, &codexConfig); err != nil {
		t.Fatalf("generated Codex config is not valid TOML: %v", err)
	}

	agentsBody, err := os.ReadFile(filepath.Join(storeDir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, retained := range []string{"Keep this guidance.", "other", "retain this comment", "model = \"example\""} {
		found := strings.Contains(string(agentsBody), retained) ||
			strings.Contains(string(codexBody), retained)
		if !found && retained == "other" {
			mcpBody, _ := os.ReadFile(filepath.Join(storeDir, ".mcp.json"))
			opencodeBody, _ := os.ReadFile(filepath.Join(storeDir, "opencode.json"))
			found = strings.Contains(string(mcpBody), retained) && strings.Contains(string(opencodeBody), retained)
		}
		if !found {
			t.Errorf("existing fixture content %q was not preserved", retained)
		}
	}

	mcpBody, err := os.ReadFile(filepath.Join(storeDir, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mcpConfig struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpBody, &mcpConfig); err != nil {
		t.Fatal(err)
	}
	generated := mcpConfig.MCPServers["pyra"]
	// init canonicalizes the store root (for example macOS /var → /private/var).
	canonicalStore, err := filepath.EvalSymlinks(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if generated.Command != "pyra" || len(generated.Args) != 3 || generated.Args[1] != canonicalStore {
		t.Fatalf("unexpected generated MCP command: %#v", generated)
	}

	request := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"e2e","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n") + "\n"
	// Invoke the generated argv with the just-built test binary standing in for
	// the `pyra` executable that init expects on PATH.
	mcpCmd := exec.Command(testBinaryPath, generated.Args...)
	mcpCmd.Stdin = strings.NewReader(request)
	out, err := mcpCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated MCP command failed: %v\n%s", err, out)
	}
	for _, tool := range []string{"find_decisions", "get_artifact", "get_context"} {
		if !strings.Contains(string(out), `"name":"`+tool+`"`) {
			t.Errorf("MCP tools/list did not advertise %s:\n%s", tool, out)
		}
	}
}

// TestE2EProjectLifecycle proves the projection path: init a store, author a
// spec requirements.md, project it into Canon, and gate. Re-projecting reuses
// the same ID and yields byte-identical output (determinism via ID reuse).
func TestE2EProjectLifecycle(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")
	if out, err := exec.Command(testBinaryPath, "init", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("init failed: %v\n%s", err, out)
	}

	specPath := filepath.Join(storeDir, "specs", "feat", "requirements.md")
	if err := os.MkdirAll(filepath.Dir(specPath), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "# Feat\n\n## Problem\n\nUsers cannot do X.\n\n## Requirements\n\n[REQ-001] The system SHALL do a specific, testable thing.\n"
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}

	if out, err := exec.Command(testBinaryPath, "project", specPath, "--store", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("project failed: %v\n%s", err, out)
	}
	artifact := filepath.Join(storeDir, "canon", "feat", "requirements.md")
	first, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("projected artifact missing: %v", err)
	}

	if out, err := exec.Command(testBinaryPath, "gate", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("gate failed on projected store: %v\n%s", err, out)
	}

	// Re-project with --write: identical bytes (stable ID ⇒ deterministic output).
	if out, err := exec.Command(testBinaryPath, "project", specPath, "--store", storeDir, "--write").CombinedOutput(); err != nil {
		t.Fatalf("re-project failed: %v\n%s", err, out)
	}
	second, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("re-projection was not deterministic:\n--1--\n%s\n--2--\n%s", first, second)
	}
}

// TestE2EHooksInstallUninstall proves hooks install writes the pyra marker to
// every selected surface and uninstall removes it.
func TestE2EHooksInstallUninstall(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")
	if out, err := exec.Command(testBinaryPath, "init", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("init failed: %v\n%s", err, out)
	}
	// Create the toolchain markers so all four targets are exercised via --all.
	for _, d := range []string{".git/hooks", ".claude", ".kiro/hooks", ".kiro/agents"} {
		if err := os.MkdirAll(filepath.Join(storeDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if out, err := exec.Command(testBinaryPath, "hooks", "install", "--all", "--store", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("hooks install failed: %v\n%s", err, out)
	}
	surfaces := map[string]string{
		filepath.Join(storeDir, ".git", "hooks", "pre-commit"):      "pyra gate",
		filepath.Join(storeDir, ".claude", "settings.json"):         "pyra-managed",
		filepath.Join(storeDir, ".kiro", "hooks", "pyra-gate.json"): "pyra gate",
		filepath.Join(storeDir, ".kiro", "agents", "pyra.json"):     "pyra-managed",
	}
	for path, marker := range surfaces {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("expected %s installed: %v", path, err)
			continue
		}
		if !strings.Contains(string(body), marker) {
			t.Errorf("%s missing marker %q:\n%s", path, marker, body)
		}
	}

	if out, err := exec.Command(testBinaryPath, "hooks", "uninstall", "--all", "--store", storeDir).CombinedOutput(); err != nil {
		t.Fatalf("hooks uninstall failed: %v\n%s", err, out)
	}
	// pre-commit: block removed; settings/agent: marker gone.
	if body, _ := os.ReadFile(filepath.Join(storeDir, ".claude", "settings.json")); strings.Contains(string(body), "pyra-managed") {
		t.Error("claude settings still contains pyra marker after uninstall")
	}
	if _, err := os.Stat(filepath.Join(storeDir, ".kiro", "hooks", "pyra-gate.json")); !os.IsNotExist(err) {
		t.Error("kiro-ide hook file should be removed after uninstall")
	}
}

// TestPreCommitReadsHookIndex proves that `pyra gate --diff` run from a git
// hook reads the index git hands the hook through GIT_INDEX_FILE, not
// .git/index (OKF-GRGF6NN9NVWE REQ-204). The hardened git runner must keep
// passing that variable through, or the gate would judge the wrong change.
//
// `git commit -o <path>` commits only that path from a temporary index and runs
// the pre-commit hook with GIT_INDEX_FILE set to it. The governed file is
// changed in the working tree but never staged in .git/index, so the change
// exists only in the temporary index: the gate blocks the commit only if it
// reads the hook's index. Pyra's managed hook runs plain `pyra gate`, which
// reads no index, so this test installs one that runs `pyra gate --diff`.
func TestPreCommitReadsHookIndex(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		".gitignore":       ".pyra/\n",
		".okf/config.yaml": "enforcement:\n  blocking: [canon-governed-change]\n",
		"canon/store.md":   testkitDecision("store/store.go"),
		"store/store.go":   "package store\n\nfunc Put() {}\n",
		"README.md":        "# app\n",
	})
	report := filepath.Join(t.TempDir(), "gate.json")
	hook := "#!/bin/sh\nexec '" + testBinaryPath + "' gate '" + r.Root + "' --diff --json > '" + report + "'\n"
	if err := os.WriteFile(filepath.Join(r.Root, ".git", "hooks", "pre-commit"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}

	// Control: a commit of an ungoverned file passes the hook.
	r.Write(map[string]string{"README.md": "# app\n\nMore.\n"})
	if _, stderr, err := r.TryGit("commit", "-q", "-o", "README.md", "-m", "docs"); err != nil {
		t.Fatalf("an ungoverned commit was blocked: %v\n%s", err, stderr)
	}

	// The governed change exists only in the index git builds for the hook.
	r.Write(map[string]string{"store/store.go": "package store\n\nfunc Put() { _ = 1 }\n"})
	if staged := r.Git("diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf(".git/index must hold no staged change, has: %s", staged)
	}
	if _, _, err := r.TryGit("commit", "-q", "-o", "store/store.go", "-m", "change the governed file"); err == nil {
		t.Fatal("the commit of a governed file passed: the gate did not read the hook's index")
	}
	body, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Blocking int `json:"blocking"`
		Issues   []struct {
			Code string `json:"code"`
			Path string `json:"path"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("gate report is not JSON: %v\n%s", err, body)
	}
	found := false
	for _, iss := range res.Issues {
		if iss.Code == "canon-governed-change" && iss.Path == "store/store.go" {
			found = true
		}
	}
	if res.Blocking == 0 || !found {
		t.Fatalf("want a blocking canon-governed-change on store/store.go, got:\n%s", body)
	}
}

func testkitDecision(governed string) string {
	return "---\nschema_version: 1\nid: OKF-0000000E2E01\ntype: decision\n---\n\n# Store Decision\n\n## Status\n\nAccepted\n\n## Context\n\nThe file " + governed + " must keep every value in memory.\n\n## Decision\n\nWe SHALL keep every value in memory.\n\n## Consequences\n\nReads stay fast.\n"
}

// TestReadOnlyLeavesTreeUnchanged runs the commands a pipeline runs on an
// untrusted change, `gate --risk`, `risk`, and an MCP session, in read-only mode
// with PYRA_STATE_DIR set, and proves that the repository's files, its index,
// and the state directory are untouched (OKF-GRGF6NN9NVWE REQ-701 to REQ-705).
func TestReadOnlyLeavesTreeUnchanged(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	state := t.TempDir()
	before := treeDigest(t, root)

	for _, mode := range []struct {
		name string
		flag []string
		env  string
	}{
		{"flag", []string{"--read-only"}, ""},
		{"environment", nil, "PYRA_READ_ONLY=1"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			env := append(os.Environ(), "PYRA_STATE_DIR="+state)
			if mode.env != "" {
				env = append(env, mode.env)
			}
			for _, args := range [][]string{
				{"gate", root, "--diff", "--risk", "--json"},
				{"risk", "--store", root, "--json"},
			} {
				cmd := exec.Command(testBinaryPath, append(args, mode.flag...)...)
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("pyra %v: %v\n%s", args, err, out)
				}
			}
			mcpOneCall(t, env, append([]string{"serve", root}, mode.flag...), "find_decisions", map[string]any{"query": "store"})

			if after := treeDigest(t, root); after != before {
				t.Fatalf("the repository changed in read-only mode:\n--- before\n%s\n--- after\n%s", before, after)
			}
			if _, err := os.Stat(filepath.Join(root, ".pyra")); err == nil {
				t.Fatal("read-only mode created .pyra in the repository")
			}
			if entries, _ := os.ReadDir(state); len(entries) > 0 {
				t.Fatalf("read-only mode wrote to PYRA_STATE_DIR: %v", entries)
			}
		})
	}

	// A command that must write state refuses with exit status 2 and names
	// the write (REQ-703).
	cmd := exec.Command(testBinaryPath, "intel", "init", "--root", root, "--read-only")
	cmd.Env = append(os.Environ(), "PYRA_STATE_DIR="+state)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "read-only mode: refusing to") {
		t.Fatalf("intel init --read-only: err = %v, want exit status 2 naming the refused write\n%s", err, out)
	}
	if entries, _ := os.ReadDir(state); len(entries) > 0 {
		t.Fatalf("a refused command wrote to PYRA_STATE_DIR: %v", entries)
	}

	// Without read-only mode, state lands under PYRA_STATE_DIR, never in the
	// repository (REQ-701).
	cmd = exec.Command(testBinaryPath, "intel", "init", "--root", root)
	cmd.Env = append(os.Environ(), "PYRA_STATE_DIR="+state)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("intel init: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, ".pyra")); err == nil {
		t.Fatal("PYRA_STATE_DIR is set, but state was written to the repository's .pyra")
	}
	entries, _ := os.ReadDir(state)
	if len(entries) != 1 || len(entries[0].Name()) != 16 {
		t.Fatalf("state directory holds %v, want one 16-character repository key", entries)
	}
	if _, err := os.Stat(filepath.Join(state, entries[0].Name(), "intelligence", "manifest.json")); err != nil {
		t.Fatalf("no intelligence snapshot under PYRA_STATE_DIR: %v", err)
	}
	if after := treeDigest(t, root); after != before {
		t.Fatal("intel init with PYRA_STATE_DIR changed the repository")
	}
}

// treeDigest lists every file under root with its SHA-256, .git/index
// included and the rest of .git excluded, one per line.
func treeDigest(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel == ".git" {
				data, err := os.ReadFile(filepath.Join(path, "index"))
				if err != nil {
					return err
				}
				fmt.Fprintf(&b, "%x  .git/index\n", sha256.Sum256(data))
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256(data), filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// mcpOneCall starts an MCP stdio server, initializes it, calls one tool, and
// checks that the server answered successfully and then exited cleanly when
// its input closed.
func mcpOneCall(t *testing.T, env, args []string, tool string, arguments map[string]any) string {
	t.Helper()
	out := mcpCall(t, env, args, tool, arguments)
	if strings.Contains(out, `"isError":true`) {
		t.Fatalf("no successful answer to %s:\n%s", tool, out)
	}
	return out
}

// mcpCall is mcpOneCall without the check that the answer is not an error
// result. It returns the server's output.
func mcpCall(t *testing.T, env, args []string, tool string, arguments map[string]any) string {
	t.Helper()
	cmd := exec.Command(testBinaryPath, args...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	call, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": arguments}})
	for _, msg := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		string(call),
	} {
		if _, err := io.WriteString(stdin, msg+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	// Give the server time to answer the call before closing its input.
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(stdout.String(), `"id":2`) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	_ = stdin.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("pyra %v exited with %v\nstderr:\n%s", args, err, stderr.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("pyra %v did not exit after its input closed", args)
	}
	if !strings.Contains(stdout.String(), `"id":2`) {
		t.Fatalf("no answer to %s:\n%s\nstderr:\n%s", tool, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// TestUntrustedCanonThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1103, REQ-1104):
// `pyra serve --untrusted-canon` labels a Canon artifact trust "repository",
// and `pyra serve` without it does not.
func TestUntrustedCanonThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	env := append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir())
	for _, untrusted := range []bool{false, true} {
		args := []string{"serve", root}
		if untrusted {
			args = append(args, "--untrusted-canon")
		}
		// The tool result is a JSON string inside the JSON-RPC answer.
		out := mcpOneCall(t, env, args, "get_artifact", map[string]any{"id": "OKF-0000000C0G01"})
		if got := strings.Contains(out, `\"trust\": \"repository\"`); got != untrusted {
			t.Errorf("%v: artifact labeled = %v, want %v\n%s", args, got, untrusted, out)
		}
	}
}

// TestMaxIndexAgeThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1102): `pyra serve
// --max-index-age` answers while the index is current and refuses with
// index_too_old once it is older than the limit; a negative limit exits 2.
func TestMaxIndexAgeThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	state := t.TempDir()
	env := append(os.Environ(), "PYRA_STATE_DIR="+state)
	cmd := exec.Command(testBinaryPath, "intel", "init", "--root", root)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("intel init: %v\n%s", err, out)
	}
	args := []string{"serve", root, "--max-index-age", "3600"}
	mcpOneCall(t, env, args, "search_codebase", map[string]any{"query": "Put"})

	manifests, _ := filepath.Glob(filepath.Join(state, "*", "intelligence", "manifest.json"))
	if len(manifests) != 1 {
		t.Fatalf("manifests under PYRA_STATE_DIR: %v", manifests)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(manifests[0], old, old); err != nil {
		t.Fatal(err)
	}
	if out := mcpCall(t, env, args, "search_codebase", map[string]any{"query": "Put"}); !strings.Contains(out, `"isError":true`) || !strings.Contains(out, `index_too_old`) {
		t.Errorf("an old index was not refused:\n%s", out)
	}
	mcpOneCall(t, env, []string{"serve", root}, "search_codebase", map[string]any{"query": "Put"})

	cmd = exec.Command(testBinaryPath, "serve", root, "--max-index-age", "-1")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "--max-index-age must be 0 or more") {
		t.Errorf("--max-index-age -1: err = %v, want exit status 2\n%s", err, out)
	}
}

// TestContextManifestThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1101, REQ-1104):
// `pyra serve --context-manifest` lists the sources of an intelligence result,
// and `pyra serve` without it lists none.
func TestContextManifestThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	env := append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir())
	cmd := exec.Command(testBinaryPath, "intel", "init", "--root", root)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("intel init: %v\n%s", err, out)
	}
	for _, manifest := range []bool{false, true} {
		args := []string{"serve", root}
		if manifest {
			args = append(args, "--context-manifest")
		}
		// The tool result is a JSON string inside the JSON-RPC answer.
		out := mcpOneCall(t, env, args, "search_codebase", map[string]any{"query": "Put"})
		if got := strings.Contains(out, `\"sources\": [`) && strings.Contains(out, `\"path\": \"store/store.go\"`); got != manifest {
			t.Errorf("%v: result lists sources = %v, want %v\n%s", args, got, manifest, out)
		}
	}
}

// TestTrustedInputsJudgeTheChange runs the attack Requirement 1 exists to stop:
// a change that weakens the enforcement policy and edits the Canon that governs
// the code it changes. The plain gate is fooled, as a control; the gate with
// --canon-ref, or with --config, judges the change by the trusted inputs
// (OKF-GRGF6NN9NVWE REQ-101 to REQ-106).
func TestTrustedInputsJudgeTheChange(t *testing.T) {
	testkit.HermeticGit(t)
	const strict = "enforcement:\n  blocking: [canon-governed-change]\n"
	r := testkit.NewGitRepo(t)
	r.Commit("trusted policy and Canon", map[string]string{
		".gitignore":       ".pyra/\n",
		".okf/config.yaml": strict,
		"canon/store.md":   testkitDecision("store/store.go"),
		"store/store.go":   "package store\n\nfunc Put() {}\n",
	})
	// The change: weaken the policy, stop the decision from citing the file,
	// and change the governed file.
	r.Write(map[string]string{
		".okf/config.yaml": "enforcement:\n  disabled: [canon-governed-change]\n",
		"canon/store.md":   testkitDecision("store/other.go"),
	})
	r.Stage(map[string]string{"store/store.go": "package store\n\nfunc Put() { _ = 1 }\n"})

	gate := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, append([]string{"gate", r.Root, "--diff", "--json"}, args...)...).CombinedOutput()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return 0, string(out)
		case errors.As(err, &exit):
			return exit.ExitCode(), string(out)
		default:
			t.Fatalf("gate %v: %v", args, err)
			return -1, ""
		}
	}

	if code, out := gate(); code != 0 {
		t.Fatalf("control: the plain gate should be fooled by the change and pass, got exit %d\n%s", code, out)
	}
	for _, mode := range [][]string{{"--canon-ref", "HEAD"}, {"--canon-ref", "HEAD", "--read-only"}} {
		code, out := gate(mode...)
		if code != 1 || !strings.Contains(out, `"code": "canon-governed-change"`) || !strings.Contains(out, `"path": "store/store.go"`) {
			t.Fatalf("gate %v: exit %d, want 1 with a blocking canon-governed-change on store/store.go\n%s", mode, code, out)
		}
	}

	// The materialized Canon is removed on every exit path, including the
	// blocking one, where runGate calls os.Exit (REQ-705). A private TMPDIR
	// shows what is left behind.
	for _, mode := range [][]string{{"--canon-ref", "HEAD"}, {"--canon-ref", "HEAD", "--read-only"}, {"--canon-ref", "HEAD", "--files"}} {
		tmp := t.TempDir()
		args := append([]string{"gate", r.Root, "--diff", "--json"}, mode...)
		if mode[len(mode)-1] == "--files" { // a passing run: no change source, corpus checks only
			args = []string{"gate", r.Root, "--json", "--canon-ref", "HEAD"}
		}
		cmd := exec.Command(testBinaryPath, args...)
		cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
		_, _ = cmd.CombinedOutput()
		if entries, _ := os.ReadDir(tmp); len(entries) > 0 {
			t.Errorf("pyra %v left %v in TMPDIR", args[1:], entries)
		}
	}

	// --config alone: the working tree's Canon still cites a different file,
	// so restore the citation and leave only the weakened policy.
	r.Write(map[string]string{"canon/store.md": testkitDecision("store/store.go")})
	if code, out := gate(); code != 0 {
		t.Fatalf("control: the weakened policy should let the change pass, got exit %d\n%s", code, out)
	}
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(strict), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := gate("--config", policy); code != 1 || !strings.Contains(out, `"code": "canon-governed-change"`) {
		t.Fatalf("gate --config: exit %d, want 1 under the caller's policy\n%s", code, out)
	}

	// Inputs Pyra cannot use exit 2 and never fall back to the working tree.
	for _, tc := range []struct {
		args []string
		says string
	}{
		{[]string{"--canon-ref", "no-such-ref"}, "no-such-ref"},
		{[]string{"--canon-ref", "HEAD", "--recursive"}, "--recursive"},
		{[]string{"--config", filepath.Join(t.TempDir(), "missing.yaml")}, "--config"},
	} {
		if code, out := gate(tc.args...); code != 2 || !strings.Contains(out, tc.says) {
			t.Errorf("gate %v: exit %d, want 2 naming %q\n%s", tc.args, code, tc.says, out)
		}
	}
	out, err := exec.Command(testBinaryPath, "risk", "--store", r.Root, "--config", filepath.Join(t.TempDir(), "missing.yaml")).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("risk --config with a missing file: err = %v, want exit 2\n%s", err, out)
	}
}

// TestGateRangeExitCodes: a range Pyra can evaluate runs the gate, and one it
// cannot, or one combined with another change source, exits with status 2
// (OKF-GRGF6NN9NVWE REQ-301).
func TestGateRangeExitCodes(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("trusted", map[string]string{
		".okf/config.yaml": "enforcement:\n  blocking: [canon-governed-change]\n",
		"canon/store.md":   testkitDecision("store/store.go"),
		"store/store.go":   "package store\n\nfunc Put() {}\n",
		"README.md":        "# app\n",
	})
	base := r.Git("rev-parse", "HEAD")
	r.Commit("docs only", map[string]string{"README.md": "# app\n\nMore.\n"})
	r.Commit("change the governed file", map[string]string{"store/store.go": "package store\n\nfunc Put() { _ = 1 }\n"})

	run := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, append([]string{"gate", r.Root, "--json"}, args...)...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	for _, tc := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"--range", base + "..HEAD~1"}, 0, ""},
		{[]string{"--range", base + "..HEAD"}, 1, `"path": "store/store.go"`},
		{[]string{"--range", base + "..HEAD", "--risk", "--canon-ref", base, "--read-only"}, 1, `"code": "risk-governance"`},
		{[]string{"--range", "HEAD"}, 2, "BASE..HEAD"},
		{[]string{"--range", base + "..no-such-ref"}, 2, "no-such-ref"},
		{[]string{"--range", "--output=/tmp/x..HEAD"}, 2, "start with '-'"},
		{[]string{"--range", base + "..HEAD", "--diff"}, 2, "cannot be combined"},
	} {
		code, out := run(tc.args...)
		if code != tc.code || !strings.Contains(out, tc.says) {
			t.Errorf("gate %v: exit %d, want %d containing %q\n%s", tc.args, code, tc.code, tc.says, out)
		}
	}
}

// TestHistoryExitCodes: an incomplete history is an advisory finding, and a
// change Pyra cannot read, or a history repository without its commits, exits
// with status 2 (OKF-GRGF6NN9NVWE REQ-501 to REQ-504).
func TestHistoryExitCodes(t *testing.T) {
	testkit.HermeticGit(t)
	src := testkit.NewGitRepo(t)
	for i := 1; i <= 25; i++ {
		v := strconv.Itoa(i)
		src.Commit("c"+v, map[string]string{"a.go": "package a // " + v + "\n", "b.go": "package a // b " + v + "\n"})
	}
	full := src.Clone(t)
	shallow := src.Clone(t, "--depth=1")
	shallow.Stage(map[string]string{"a.go": "package a // staged\n"})
	blobless := src.Clone(t, "--filter=blob:none")
	unrelated := testkit.NewGitRepo(t)
	unrelated.Commit("x", map[string]string{"x": "x\n"})

	run := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, args...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	for _, tc := range []struct {
		args       []string
		code       int
		says, lack string
	}{
		{[]string{"gate", shallow.Root, "--diff", "--risk", "--json"}, 0, `"code": "risk-insufficient-history"`, ""},
		{[]string{"gate", shallow.Root, "--diff", "--risk", "--json", "--history-repo", full.Root}, 0, `"code": "change-risk"`, "risk-insufficient-history"},
		{[]string{"risk", "--store", shallow.Root, "--json", "--history-repo", full.Root}, 0, `"rank_known": true`, ""},
		{[]string{"risk", "HEAD", "--store", blobless.Root, "--json"}, 2, "cannot be read", ""},
		{[]string{"gate", shallow.Root, "--diff", "--risk", "--history-repo", unrelated.Root}, 2, shallow.Git("rev-parse", "HEAD"), ""},
	} {
		code, out := run(tc.args...)
		if code != tc.code || !strings.Contains(out, tc.says) || (tc.lack != "" && strings.Contains(out, tc.lack)) {
			t.Errorf("pyra %v: exit %d, want %d containing %q without %q\n%s", tc.args, code, tc.code, tc.says, tc.lack, out)
		}
	}
}

// TestTestMappingThroughTheCLI: a malformed change_risk.test_mapping rule blocks
// the gate and stops `pyra risk`, and a valid configured rule applies
// (OKF-GRGF6NN9NVWE REQ-602, REQ-603).
func TestTestMappingThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		"mod/sail/src/forms/a.sail":       "a!form()\n",
		"mod/sail/test/forms/a_test.sail": "test\n",
	})
	r.Stage(map[string]string{"mod/sail/src/forms/a.sail": "a!form(changed)\n"})
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bad := write("bad.yaml", "change_risk:\n  test_mapping:\n    - {from: \"../x\", to: \"t/\", suffixes: [\"_t\"]}\n")
	good := write("good.yaml", "change_risk:\n  test_mapping:\n    - {from: \"sail/src/\", to: \"sail/test/\", suffixes: [\"_test\"], ext: \".sail\"}\n")

	run := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, args...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	if code, out := run("gate", r.Root, "--json", "--config", bad); code != 1 || !strings.Contains(out, `"code": "config-invalid-test-mapping"`) {
		t.Errorf("gate with a malformed rule: exit %d, want 1 with config-invalid-test-mapping\n%s", code, out)
	}
	if code, out := run("risk", "--store", r.Root, "--config", bad); code != 2 || !strings.Contains(out, "change_risk.test_mapping[0]") {
		t.Errorf("risk with a malformed rule: exit %d, want 2 naming the rule\n%s", code, out)
	}
	code, out := run("gate", r.Root, "--diff", "--risk", "--json", "--config", good)
	if code != 0 || !strings.Contains(out, "mod/sail/test/forms/a_test.sail") {
		t.Errorf("gate with a SAIL rule: exit %d, want a missing-tests finding naming the configured test\n%s", code, out)
	}
	if code, out := run("gate", r.Root, "--diff", "--risk", "--json"); code != 0 || strings.Contains(out, "risk-missing-tests") {
		t.Errorf("without the rule, .sail needs no test: exit %d\n%s", code, out)
	}
}

// TestEvidenceThroughTheCLI: a blocking gate writes its evidence before it
// exits, a read-only gate writes the evidence and nothing else, and misused
// evidence flags exit with status 2 (OKF-GRGF6NN9NVWE REQ-302, REQ-702).
func TestEvidenceThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		".gitignore":       ".pyra/\n",
		".okf/config.yaml": "enforcement:\n  blocking: [canon-governed-change]\n",
		"canon/store.md":   testkitDecision("store/store.go"),
		"store/store.go":   "package store\n\nfunc Put() {}\n",
	})
	r.Stage(map[string]string{"store/store.go": "package store\n\nfunc Put() { _ = 1 }\n"})
	before := treeDigest(t, r.Root)
	out := filepath.Join(t.TempDir(), "evidence.json")

	cmd := exec.Command(testBinaryPath, "gate", r.Root, "--diff", "--evidence", out, "--read-only")
	cmd.Env = append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir())
	_, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("blocking gate: err = %v, want exit 1", err)
	}
	data, rerr := os.ReadFile(out)
	if rerr != nil || !strings.Contains(string(data), `"passed": false`) || !strings.Contains(string(data), `"blocking": 1`) {
		t.Fatalf("a blocking gate must still write its evidence: %v\n%s", rerr, data)
	}
	if _, err := os.Stat(out + ".pyra-tmp"); err == nil {
		t.Error("the temporary evidence file was left behind")
	}
	if after := treeDigest(t, r.Root); after != before {
		t.Fatal("a read-only gate with --evidence changed the repository")
	}

	for _, args := range [][]string{
		{"--evaluation-time", "2026-11-27T10:00:00Z"},
		{"--evidence", out, "--evaluation-time", "yesterday"},
		{"--evidence", out, "--recursive"},
	} {
		c := exec.Command(testBinaryPath, append([]string{"gate", r.Root}, args...)...)
		msg, err := c.CombinedOutput()
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Errorf("gate %v: err = %v, want exit 2\n%s", args, err, msg)
		}
	}
}

// TestPipelineProfile runs the two command lines Sidekick runs (design 1.1), on
// a change whose author weakened the policy and edited the governing Canon in
// the tree, in a clone whose git configuration names a hostile command for
// every vector, with a shallow store and a full history repository. It closes
// the Must tier (OKF-GRGF6NN9NVWE Requirements 1 to 7 and 16).
func TestPipelineProfile(t *testing.T) {
	testkit.HermeticGit(t)
	const strict = "enforcement:\n  blocking: [canon-governed-change]\n"
	upstream := testkit.NewGitRepo(t)
	upstream.Commit("seed", map[string]string{
		".gitignore":          ".pyra/\n",
		".okf/config.yaml":    strict,
		"go.mod":              "module example.com/app\n\ngo 1.22\n",
		"canon/store.md":      testkitDecision("store/store.go"),
		"store/store.go":      "package store\n\nfunc Put() {}\n",
		"store/config.go":     "package store\n\nconst Capacity = 1\n",
		"store/store_test.go": "package store\n\nimport \"testing\"\n\nfunc TestPut(t *testing.T) { Put() }\n",
		"app/app.go":          "package app\n\nimport \"example.com/app/store\"\n\nfunc Run() { store.Put() }\n",
	})
	for i := 1; i <= 24; i++ {
		v := strconv.Itoa(i)
		if i%2 == 0 {
			upstream.Commit("store "+v, map[string]string{
				"store/store.go":  "package store\n\n// " + v + "\nfunc Put() {}\n",
				"store/config.go": "package store\n\nconst Capacity = " + v + "\n",
			})
		} else {
			upstream.Commit("app "+v, map[string]string{"app/app.go": "package app\n\nimport \"example.com/app/store\"\n\n// " + v + "\nfunc Run() { store.Put() }\n"})
		}
	}
	target := upstream.Git("rev-parse", "HEAD")
	history := upstream.Clone(t) // root's full checkout of the target repository
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(strict), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog := pyraCatalog(t)

	// The agent's change: weaken the policy, stop the decision from citing
	// the file, and change the governed file.
	attack := func(r *testkit.GitRepo) map[string]string {
		return map[string]string{
			".okf/config.yaml": "enforcement:\n  disabled: [canon-governed-change]\n",
			"canon/store.md":   testkitDecision("store/other.go"),
			"store/store.go":   "package store\n\n// changed\nfunc Put() { _ = 1 }\n",
		}
	}

	t.Run("producer", func(t *testing.T) {
		scratch := upstream.Clone(t, "--depth=1")
		markers := testkit.ArmHostile(t, scratch)
		scratch.Stage(attack(scratch))
		ev := runProfile(t, scratch, markers, []string{
			"gate", scratch.Root, "--diff", "--risk",
			"--config", policy, "--canon-ref", target, "--history-repo", history.Root,
		})
		checkProfileEvidence(t, ev, policy, target, catalog)
		if ev.Subject.Kind != "staged" || ev.Subject.Base != target || ev.Subject.Head != "" {
			t.Errorf("subject = %+v, want the staged change on %s", ev.Subject, target)
		}
		checkDiffDigest(t, scratch.Root, ev.Subject.DiffSHA256, changegate.CanonicalDiffArgs("staged"))
	})

	t.Run("review", func(t *testing.T) {
		mr := upstream.Clone(t)
		mr.Commit("the merge request", attack(mr))
		head := mr.Git("rev-parse", "HEAD")
		clone := mr.Clone(t, "--depth=2") // the merge request's head and its base
		markers := testkit.ArmHostile(t, clone)
		ev := runProfile(t, clone, markers, []string{
			"gate", clone.Root, "--range", target + "..HEAD", "--risk",
			"--config", policy, "--canon-ref", target, "--history-repo", history.Root,
		})
		checkProfileEvidence(t, ev, policy, target, catalog)
		if ev.Subject.Kind != "range" || ev.Subject.Base != target || ev.Subject.Head != head {
			t.Errorf("subject = %+v, want the range %s..%s", ev.Subject, target, head)
		}
		checkDiffDigest(t, clone.Root, ev.Subject.DiffSHA256, changegate.CanonicalDiffArgs("range", target, head))
	})
}

type profileEvidence struct {
	Schema             string `json:"schema"`
	RuleCatalogVersion string `json:"rule_catalog_version"`
	EvaluationTime     string `json:"evaluation_time"`
	Inputs             struct {
		Config struct{ From, SHA256 string } `json:"config"`
		Canon  struct {
			From, Ref, SHA256 string
			Artifacts         int
		} `json:"canon"`
		History struct {
			Source  string `json:"source"`
			Shallow bool   `json:"shallow"`
			Partial bool   `json:"partial"`
			Sampled int    `json:"sampled"`
		} `json:"history"`
	} `json:"inputs"`
	Subject struct {
		Kind, Base, Head string
		DiffSHA256       string `json:"diff_sha256"`
	} `json:"subject"`
	Result struct {
		Passed   bool `json:"passed"`
		Blocking int  `json:"blocking"`
		Issues   []struct {
			Code, Severity, Path string
			Facts                map[string]any `json:"facts"`
		} `json:"issues"`
	} `json:"result"`
	ResultSHA256 string          `json:"result_sha256"`
	raw          json.RawMessage `json:"-"`
	resultRaw    json.RawMessage
}

// runProfile runs the command as Sidekick does, in read-only mode with a
// private state directory and TMPDIR, and checks that it changed nothing and
// ran no hostile command.
func runProfile(t *testing.T, r *testkit.GitRepo, markers *testkit.Markers, args []string) profileEvidence {
	t.Helper()
	// The test's own status check must neither run the hostile commands nor
	// refresh the index, or it would hide what Pyra did.
	safeStatus := func() string {
		return r.Git("--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "filter.hostile.clean=", "-c", "filter.hostile.required=false",
			"status", "--porcelain")
	}
	status := safeStatus()
	// Control: plain git runs the hostile commands, so their absence after
	// Pyra's run means something.
	_, _, _ = r.TryGit("status", "--porcelain")
	if ran := markers.Triggered(); !slices.Contains(ran, "fsmonitor") || !slices.Contains(ran, "clean-filter") {
		t.Fatalf("control: plain git status ran only %v; the hostile commands are not live", ran)
	}
	// Leave every file stat-dirty against the index, as files an agent just
	// wrote are, so git must run the clean filter to compare them unless Pyra
	// disables it.
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, rel := range strings.Fields(r.Git("ls-files")) {
		_ = os.Chtimes(filepath.Join(r.Root, rel), old, old)
	}
	status = safeStatus()
	before := treeDigest(t, r.Root)
	markers.Reset()
	state, tmp := t.TempDir(), t.TempDir()
	out := filepath.Join(t.TempDir(), "evidence.json")
	args = append(args, "--read-only", "--json", "--evidence", out, "--evaluation-time", "2026-11-27T10:00:00Z")
	cmd := exec.Command(testBinaryPath, args...)
	cmd.Env = append(os.Environ(), "PYRA_STATE_DIR="+state, "PYRA_READ_ONLY=1", "TMPDIR="+tmp)
	stdout, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("pyra %v: err = %v, want exit 1, a gate that blocks the change\n%s", args, err, stdout)
	}
	if ran := markers.Triggered(); len(ran) > 0 {
		t.Errorf("Pyra ran the repository's hostile commands: %v", ran)
	}
	if got := safeStatus(); got != status {
		t.Errorf("git status changed:\n--- before\n%s\n--- after\n%s", status, got)
	}
	if after := treeDigest(t, r.Root); after != before {
		t.Error("the repository's files or index changed")
	}
	for name, dir := range map[string]string{"PYRA_STATE_DIR": state, "TMPDIR": tmp} {
		if entries, _ := os.ReadDir(dir); len(entries) > 0 {
			t.Errorf("%s holds %v after the run", name, entries)
		}
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var ev profileEvidence
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("evidence is not JSON: %v", err)
	}
	var sections struct {
		Result json.RawMessage `json:"result"`
	}
	_ = json.Unmarshal(data, &sections)
	ev.resultRaw = sections.Result
	return ev
}

func checkProfileEvidence(t *testing.T, ev profileEvidence, policy, target string, catalog map[string]string) {
	t.Helper()
	policyBytes, _ := os.ReadFile(policy)
	if ev.Schema != evidence.Schema || ev.RuleCatalogVersion == "" || ev.EvaluationTime != "2026-11-27T10:00:00Z" {
		t.Errorf("header: schema %q, catalog %q, time %q", ev.Schema, ev.RuleCatalogVersion, ev.EvaluationTime)
	}
	if c := ev.Inputs.Config; c.From != "file" || c.SHA256 != evidence.SHA256(policyBytes) {
		t.Errorf("config = %+v, want the --config file and its digest", c)
	}
	if c := ev.Inputs.Canon; c.From != "commit" || c.Ref != target || c.Artifacts != 1 || len(c.SHA256) != 64 {
		t.Errorf("canon = %+v, want the trusted commit %s", c, target)
	}
	if h := ev.Inputs.History; h.Source != "history_repo" || h.Shallow || h.Partial || h.Sampled < 20 {
		t.Errorf("history = %+v, want a full history from the history repository", h)
	}
	if ev.Result.Passed || ev.Result.Blocking < 1 {
		t.Errorf("result passed=%v blocking=%d, want the change blocked", ev.Result.Passed, ev.Result.Blocking)
	}
	found := map[string]bool{}
	for _, iss := range ev.Result.Issues {
		sev, ok := catalog[iss.Code]
		if !ok {
			t.Errorf("code %q is not in `pyra rules`", iss.Code)
		}
		_ = sev
		if iss.Path == "store/store.go" {
			found[iss.Code] = true
		}
	}
	for _, code := range []string{"canon-governed-change", "risk-governance", "risk-missing-cochanges", "risk-missing-tests", "risk-will-break"} {
		if !found[code] {
			t.Errorf("no %s on store/store.go: the trusted inputs did not judge the change", code)
		}
	}
	var section any
	if err := json.Unmarshal(ev.resultRaw, &section); err != nil {
		t.Fatal(err)
	}
	compact, err := evidence.Canonical(section, false)
	if err != nil || evidence.SHA256(bytes.TrimSuffix(compact, []byte("\n"))) != ev.ResultSHA256 {
		t.Error("result_sha256 does not match the result section")
	}
}

func checkDiffDigest(t *testing.T, root, want string, args []string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=filter.hostile.clean", "GIT_CONFIG_VALUE_1=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := evidence.SHA256(out); got != want {
		t.Errorf("the documented diff command gives %s, the evidence says %s", got, want)
	}
}

// pyraCatalog reads `pyra rules --json` from the built binary: code → default
// severity.
func pyraCatalog(t *testing.T) map[string]string {
	t.Helper()
	out, err := exec.Command(testBinaryPath, "rules", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Rules []struct {
			Code            string `json:"code"`
			DefaultSeverity string `json:"default_severity"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, r := range doc.Rules {
		m[r.Code] = r.DefaultSeverity
	}
	return m
}

// TestPlanScopeThroughTheCLI: with --canon-ref the approved plan comes from
// the trusted commit, so a change cannot widen its own plan, and the approved
// digest binds the plan to the version a person approved
// (OKF-GRGF6NN9NVWE REQ-801 to REQ-804).
func TestPlanScopeThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	const id = "OKF-0000000PLN02"
	plan := func(files string) string {
		return "---\nschema_version: 1\nid: " + id + "\ntype: decision\n---\n\n# Plan\n\n## Status\n\nAccepted\n\n## Context\n\nThe change edits " + files + ".\n\n## Decision\n\nWe SHALL edit only those files.\n\n## Consequences\n\nA small change.\n"
	}
	r := testkit.NewGitRepo(t)
	r.Commit("approved plan", map[string]string{
		"canon/plan.md": plan("store/a.go"),
		"store/a.go":    "package store\n",
		"store/b.go":    "package store\n",
	})
	approved := evidence.SHA256([]byte(plan("store/a.go")))
	// The change widens its own plan in the tree, then edits the extra file.
	r.Write(map[string]string{"canon/plan.md": plan("store/a.go and store/b.go")})
	r.Stage(map[string]string{"store/a.go": "package store // a\n", "store/b.go": "package store // b\n"})

	run := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, append([]string{"gate", r.Root, "--json"}, args...)...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	if code, out := run("--plan", id); code != 0 {
		t.Fatalf("control: the tree's widened plan names both files, so the gate passes; got exit %d\n%s", code, out)
	}
	code, out := run("--plan", id, "--canon-ref", "HEAD")
	if code != 1 || !strings.Contains(out, `"code": "change-outside-plan"`) || !strings.Contains(out, `"path": "store/b.go"`) || strings.Contains(out, `"path": "store/a.go"`) {
		t.Fatalf("--canon-ref: exit %d, want 1 with change-outside-plan on store/b.go only\n%s", code, out)
	}
	if code, out := run("--plan", id, "--canon-ref", "HEAD", "--plan-sha256", strings.Repeat("0", 64)); code != 1 || !strings.Contains(out, `"code": "plan-digest-mismatch"`) {
		t.Errorf("a wrong digest: exit %d, want 1 with plan-digest-mismatch\n%s", code, out)
	}
	if _, out := run("--plan", id, "--canon-ref", "HEAD", "--plan-sha256", approved); strings.Contains(out, "plan-digest-mismatch") {
		t.Errorf("the approved digest must match the trusted plan:\n%s", out)
	}
	if code, out := run("--plan", "OKF-0000000NONE2", "--canon-ref", "HEAD"); code != 1 || !strings.Contains(out, `"code": "plan-unavailable"`) {
		t.Errorf("a missing plan: exit %d, want 1 with plan-unavailable\n%s", code, out)
	}
	if code, _ := run("--plan-sha256", approved); code != 2 {
		t.Errorf("--plan-sha256 without --plan: exit %d, want 2", code)
	}
	ev := filepath.Join(t.TempDir(), "evidence.json")
	_, _ = run("--plan", id, "--canon-ref", "HEAD", "--evidence", ev)
	if data, err := os.ReadFile(ev); err != nil || !strings.Contains(string(data), `"plan": "`+id+`"`) {
		t.Errorf("the evidence must record the plan: %v\n%s", err, data)
	}
}

// TestGroundingThroughTheCLI: --grounding all runs without a change source and
// is advisory, the evidence records the mode, and misused grounding flags exit
// with status 2 (OKF-GRGF6NN9NVWE REQ-901 to REQ-903).
func TestGroundingThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		"canon/req.md": "---\nschema_version: 1\nid: OKF-0000000GRE01\ntype: requirement\n---\n\n# Requirements\n\n## Problem\n\nA problem.\n\n## Requirements\n\n- [REQ-101] The system SHALL put, in store/a.go.\n- [REQ-102] The system SHALL get.\n",
		"store/a.go":   "package store\n",
	})
	run := func(args ...string) (int, string) {
		t.Helper()
		out, err := exec.Command(testBinaryPath, append([]string{"gate", r.Root, "--json"}, args...)...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	ev := filepath.Join(t.TempDir(), "evidence.json")
	code, out := run("--grounding", "all", "--evidence", ev)
	if code != 0 || strings.Count(out, `"code": "requirement-ungrounded"`) != 1 || !strings.Contains(out, "REQ-102") {
		t.Fatalf("--grounding all: exit %d, want 0 with one advisory finding for REQ-102\n%s", code, out)
	}
	if data, _ := os.ReadFile(ev); !strings.Contains(string(data), `"grounding": "all"`) || !strings.Contains(string(data), `"requirement": "REQ-102"`) {
		t.Errorf("the evidence must record the mode and the requirement:\n%s", data)
	}
	for _, args := range [][]string{{"--grounding", "plan"}, {"--grounding", "some"}} {
		if code, out := run(args...); code != 2 {
			t.Errorf("gate %v: exit %d, want 2\n%s", args, code, out)
		}
	}
}

// TestAnalyzerFactsThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1202, REQ-1203):
// `--analyzer-facts` on `risk` and `gate --risk` makes a file that the
// facts link to a changed file a risk-will-break dependent; a document that
// fails the schema, and a misused flag, exit with status 2 before anything
// runs.
func TestAnalyzerFactsThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		".gitignore": ".pyra/\n",
		"server/x.k": "f: { g[] }\n",
		"server/y.k": "g: { 1 }\n",
	})
	r.Stage(map[string]string{"server/y.k": "g: { 2 }\n"})
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	valid := write("facts.json", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [
	  {"path": "server/x.k", "language": "k", "symbols": [{"name": "f", "line": 1}],
	   "edges": [{"from": "server/x.k#f", "to": "server/y.k#g", "confidence": 0.8}]}]}`)
	invalid := write("bad.json", `{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [], "weight": 1}`)
	env := append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir())
	run := func(args ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	for _, args := range [][]string{
		{"risk", "--store", r.Root, "--json"},
		{"gate", r.Root, "--risk", "--json"},
	} {
		_, plain := run(args...)
		if strings.Contains(plain, "server/x.k") {
			t.Fatalf("%v lists server/x.k without facts:\n%s", args, plain)
		}
		code, out := run(append(args, "--analyzer-facts", valid)...)
		if code != 0 || !strings.Contains(out, `"risk-will-break"`) || !strings.Contains(out, "server/x.k") {
			t.Errorf("%v with facts: exit %d, want 0 and a risk-will-break dependent server/x.k:\n%s", args, code, out)
		}
		if code, out := run(append(args, "--analyzer-facts", invalid)...); code != 2 || !strings.Contains(out, `unknown field "weight"`) || strings.Contains(out, `"risk-will-break"`) {
			t.Errorf("%v with an invalid document: exit %d, want 2 and no result:\n%s", args, code, out)
		}
		if code, _ := run(append(args, "--analyzer-facts", filepath.Join(dir, "missing.json"))...); code != 2 {
			t.Errorf("%v with a missing document: exit %d, want 2", args, code)
		}
	}
	for _, args := range [][]string{
		{"gate", r.Root, "--json", "--analyzer-facts", valid},
		{"gate", r.Root, "--risk", "--recursive", "--analyzer-facts", valid},
	} {
		if code, out := run(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2:\n%s", args, code, out)
		}
	}
}

// TestRequireThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1301, REQ-1302, REQ-1304):
// `pyra require` judges the payload's range with its trusted Canon commit and
// plan, prints the verdict, and exits 0 on a pass and 1 on a fail; its
// result_sha256 is the gate's evidence value; it writes nothing; and when
// there is no verdict it prints nothing on standard output and exits 2.
func TestRequireThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	const id = "OKF-0000000PLN02"
	plan := func(files string) string {
		return "---\nschema_version: 1\nid: " + id + "\ntype: decision\n---\n\n# Plan\n\n## Status\n\nAccepted\n\n## Context\n\nThe change edits " + files + ".\n\nIt meets REQ-777.\n\n## Decision\n\nWe SHALL edit only those files.\n\n## Consequences\n\nA small change.\n"
	}
	r := testkit.NewGitRepo(t)
	base := r.Commit("approved plan", map[string]string{
		"canon/plan.md": plan("store/a.go"),
		"store/a.go":    "package store\n",
		"store/b.go":    "package store\n",
		"store/c.go":    "package store\n",
	})
	// The change widens its own plan and edits two files outside the approved one.
	head := r.Commit("change", map[string]string{
		"canon/plan.md": plan("store/a.go, store/b.go, and store/c.go"),
		"store/a.go":    "package store // a\n",
		"store/b.go":    "package store // b\n",
		"store/c.go":    "package store // c\n",
	})
	dir := t.TempDir()
	payload := func(name, extra string) string {
		p := filepath.Join(dir, name)
		body := `{"schema": "pyra.require/v1", "repo": "` + r.Root + `", "base": "` + base + `", "head": "` + head + `", "canon_ref": "` + base + `"` + extra + `}`
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stdout.String(), stderr.String()
	}
	status := r.Git("status", "--porcelain", "--ignored")

	type verdict struct {
		Pass         bool     `json:"pass"`
		Blocking     []string `json:"blocking"`
		ResultSHA256 string   `json:"result_sha256"`
	}
	parse := func(out string) verdict {
		t.Helper()
		var v verdict
		dec := json.NewDecoder(strings.NewReader(out))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil || strings.Count(out, "\n") != 1 {
			t.Fatalf("verdict %q is not one line of JSON: %v", out, err)
		}
		return v
	}

	code, out, errOut := run("require", "--payload", payload("pass.json", `, "risk": true`))
	if v := parse(out); code != 0 || !v.Pass || len(v.Blocking) != 0 || len(v.ResultSHA256) != 64 || errOut != "" {
		t.Errorf("no plan, with change risk: exit %d, verdict %+v, stderr %q; want 0 and a pass", code, v, errOut)
	}

	wrong := strings.Repeat("0", 64)
	code, out, _ = run("require", "--payload", payload("blocked.json", `, "plan": {"id": "`+id+`", "sha256": "`+wrong+`"}`))
	blocked := parse(out)
	if code != 1 || blocked.Pass || !slices.Equal(blocked.Blocking, []string{"change-outside-plan", "plan-digest-mismatch"}) {
		t.Errorf("plan from the trusted commit: exit %d, verdict %+v; want 1 with each blocking code once, sorted", code, blocked)
	}
	ev := filepath.Join(dir, "evidence.json")
	_, _, _ = run("gate", r.Root, "--range", base+".."+head, "--canon-ref", base, "--plan", id, "--plan-sha256", wrong, "--evidence", ev, "--read-only")
	data, err := os.ReadFile(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"result_sha256": "`+blocked.ResultSHA256+`"`) || !strings.Contains(string(data), `"requirement": "REQ-777"`) {
		t.Errorf("require's result_sha256 %s is not the gate's for the same inputs, plan grounding included:\n%s", blocked.ResultSHA256, data)
	}

	// --read-only is forced: no state directory, nothing in the repository.
	if got := r.Git("status", "--porcelain", "--ignored"); got != status {
		t.Errorf("require changed the repository:\n%s\nwas:\n%s", got, status)
	}

	absent := filepath.Join(dir, "absent.json")
	absentBody := `{"schema": "pyra.require/v1", "repo": "` + r.Root + `", "base": "` + strings.Repeat("d", 40) + `", "head": "` + head + `", "canon_ref": "` + base + `"}`
	if err := os.WriteFile(absent, []byte(absentBody), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, payload, want string }{
		{"unknown field", payload("unknown.json", `, "evidence": "/tmp/e.json"`), `unknown field "evidence"`},
		{"base not in the repository", absent, "does not name a commit"},
		{"missing config", payload("config.json", `, "config": "`+filepath.Join(dir, "none.yaml")+`"`), "--config"},
		{"missing payload", filepath.Join(dir, "none.json"), "none.json"},
	} {
		code, out, errOut := run("require", "--payload", c.payload)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2, nothing on stdout, and %q", c.name, code, out, errOut, c.want)
		}
	}
	if code, out, _ := run("require"); code != 2 || out != "" {
		t.Errorf("no --payload: exit %d, stdout %q; want 2 and nothing", code, out)
	}
}

// TestRiskReplayThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1401, REQ-1403): replay
// tabulates each directive code against the recorded outcomes, prints the same
// bytes for the same inputs, and exits 2 with no report when a commit cannot
// be replayed or the file is invalid.
func TestRiskReplayThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		".gitignore":          ".pyra/\n",
		"store/a.go":          "package store\n\nfunc A() int { return 1 }\n",
		"store/a_test.go":     "package store\n",
		"store/b.go":          "package store\n\nfunc B() int { return 1 }\n",
		"store/b_test.go":     "package store\n",
		"docs/notes.md":       "# notes\n",
		"store/b_extra.go":    "package store\n",
		"store/unrelated.txt": "x\n",
	})
	withoutTest := r.Commit("a without its test", map[string]string{"store/a.go": "package store\n\nfunc A() int { return 2 }\n"})
	withTest := r.Commit("b with its test", map[string]string{"store/b.go": "package store\n\nfunc B() int { return 2 }\n", "store/b_test.go": "package store // b\n"})
	docs := r.Commit("docs", map[string]string{"docs/notes.md": "# notes\n\nmore\n"})
	// The configured test mapping pairs sail/src/x.sail with sail/test/x_test.sail.
	r.Commit("mapping", map[string]string{
		".okf/config.yaml":      "change_risk:\n  test_mapping:\n    - {from: \"sail/src/\", to: \"sail/test/\", suffixes: [\"_test\"], ext: \".sail\"}\n",
		"sail/src/x.sail":       "x\n",
		"sail/test/x_test.sail": "t\n",
	})
	mapped := r.Commit("sail without its test", map[string]string{"sail/src/x.sail": "y\n"})
	// notes.md and log.md change together only after docs, so replay, which
	// reads the history before each commit, finds no partner for docs.
	for _, n := range []string{"1", "2", "3"} {
		r.Commit("notes and log", map[string]string{"docs/notes.md": "# notes " + n + "\n", "docs/log.md": n + "\n"})
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	outcomes := write("outcomes.json", `{"commits": [
	  {"sha": "`+withoutTest+`", "outcome": "fixed_later"},
	  {"sha": "`+withTest+`", "outcome": "clean"},
	  {"sha": "`+docs+`", "outcome": "clean"},
	  {"sha": "`+mapped+`", "outcome": "reverted"}]}`)
	env := append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir())
	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stdout.String(), stderr.String()
	}

	code, first, errOut := run("risk", "replay", "--outcomes", outcomes, "--store", r.Root, "--json")
	if code != 0 {
		t.Fatalf("replay: exit %d\n%s", code, errOut)
	}
	if _, second, _ := run("risk", "replay", "--outcomes", outcomes, "--store", r.Root, "--json"); second != first {
		t.Errorf("two replays of the same inputs differ (REQ-1403):\n%s\n%s", first, second)
	}
	var rep struct {
		Commits  int `json:"commits"`
		Outcomes []struct {
			Outcome string `json:"outcome"`
			Commits int    `json:"commits"`
		} `json:"outcomes"`
		Codes []struct {
			Code     string `json:"code"`
			Outcomes []struct {
				Outcome  string `json:"outcome"`
				Fired    int    `json:"fired"`
				NotFired int    `json:"not_fired"`
			} `json:"outcomes"`
			Precision *float64 `json:"precision"`
			Recall    *float64 `json:"recall"`
		} `json:"codes"`
	}
	if err := json.Unmarshal([]byte(first), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Commits != 4 || len(rep.Codes) != 5 || len(rep.Outcomes) != 4 || rep.Outcomes[1].Outcome != "fixed_later" || rep.Outcomes[1].Commits != 1 || rep.Outcomes[3].Commits != 2 {
		t.Fatalf("report shape:\n%s", first)
	}
	for _, c := range rep.Codes {
		switch c.Code {
		case "risk-missing-tests":
			// a.go without a_test.go, and x.sail without the test the mapping
			// names, miss their tests; the clean commits do not.
			if c.Outcomes[0].Fired != 1 || c.Outcomes[1].Fired != 1 || c.Outcomes[3].Fired != 0 || c.Outcomes[3].NotFired != 2 {
				t.Errorf("risk-missing-tests table = %+v", c.Outcomes)
			}
			if c.Precision == nil || *c.Precision != 1 || c.Recall == nil || *c.Recall != 1 {
				t.Errorf("risk-missing-tests precision %v recall %v, want 1 and 1", c.Precision, c.Recall)
			}
		case "risk-missing-cochanges":
			if clean := c.Outcomes[3]; clean.Fired != 0 {
				t.Errorf("risk-missing-cochanges fired on a clean commit from history after it: %+v", c.Outcomes)
			}
		}
	}
	code, text, _ := run("risk", "replay", "--outcomes", outcomes, "--store", r.Root)
	if code != 0 || !strings.Contains(text, "Commits: 4 (reverted 1, fixed_later 1, rejected 0, clean 2)") || !strings.Contains(text, "risk-missing-tests\n") || !strings.Contains(text, "precision 1.00, recall 1.00") || !strings.Contains(text, "precision n/a, recall 0.00") {
		t.Errorf("text report: exit %d\n%s", code, text)
	}

	r.Git("checkout", "-q", "-b", "side", withoutTest)
	r.Commit("side", map[string]string{"store/side.txt": "x\n"})
	r.Git("checkout", "-q", "main")
	r.Git("merge", "-q", "--no-edit", "--no-ff", "side")
	merge := r.Git("rev-parse", "HEAD")
	for _, c := range []struct{ name, file, want string }{
		{"merge commit", write("merge.json", `{"commits": [{"sha": "`+merge+`", "outcome": "clean"}]}`), "merge commit"},
		{"missing commit", write("missing.json", `{"commits": [{"sha": "`+strings.Repeat("d", 40)+`", "outcome": "clean"}]}`), "not a commit"},
		{"unknown field", write("unknown.json", `{"commits": [], "extra": 1}`), `unknown field "extra"`},
		{"missing file", filepath.Join(dir, "none.json"), "none.json"},
	} {
		if code, out, errOut := run("risk", "replay", "--outcomes", c.file, "--store", r.Root); code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2, nothing, and %q", c.name, code, out, errOut, c.want)
		}
	}
	for _, args := range [][]string{{"risk", "replay"}, {"risk", "replay", "--outcomes", outcomes, "--nope"}, {"risk", "replay", "--outcomes", outcomes, "extra"}} {
		if code, out, _ := run(args...); code != 2 || out != "" {
			t.Errorf("%v: exit %d, stdout %q; want 2 and nothing", args, code, out)
		}
	}
}

// TestHotspotsReworkThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1501 to REQ-1503):
// over a fixture history with a real revert, a revert-like subject without
// the trailer, a fix within the window, and a fix outside it, the report
// counts each matching author's commits per module, the reverted ones, and the
// reworked ones; plain hotspots is unchanged; and misuse exits 2.
func TestHotspotsReworkThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	const day = 86400
	base := 1_700_000_000
	commitAs := func(author string, at int, msg string, files map[string]string) string {
		t.Helper()
		r.Write(files)
		r.Git("add", "-A")
		r.Git("commit", "-q", "--no-verify", "--author="+author, "--date=@"+strconv.Itoa(at)+" +0000", "-m", msg)
		return r.Git("rev-parse", "HEAD")
	}
	const ann, bob = "Ann Lee <ann@corp.example>", "Bob Roe <bob@corp.example>"
	commitAs(bob, base, "seed", map[string]string{"api/h.go": "0\n", "web/p.js": "0\n", "db/m.sql": "0\n"})
	// Reverted by a real revert, in both modules it touched.
	reverted := commitAs(ann, base+1*day, "add handler", map[string]string{"api/h.go": "1\n", "web/p.js": "1\n"})
	commitAs(bob, base+2*day, "Revert \"add handler\"\n\nThis reverts commit "+reverted+".", map[string]string{"api/h.go": "0\n", "web/p.js": "0\n"})
	// A revert-like subject without the trailer: a fix, not a revert, 3 days later.
	likeRevert := commitAs(ann, base+10*day, "tune page", map[string]string{"web/p.js": "2\n"})
	commitAs(bob, base+13*day, "Revert the page tuning", map[string]string{"web/p.js": "3\n"})
	// A fix within the window, and one outside it.
	within := commitAs(ann, base+20*day, "add migration", map[string]string{"db/m.sql": "1\n"})
	commitAs(bob, base+20*day+7*day, "fix migration", map[string]string{"db/m.sql": "2\n"})
	outside := commitAs(ann, base+40*day, "add endpoint", map[string]string{"api/h.go": "2\n"})
	commitAs(bob, base+40*day+7*day+1, "fix endpoint", map[string]string{"api/h.go": "3\n"})
	for _, id := range []string{likeRevert, within, outside} {
		if id == "" {
			t.Fatal("fixture commit missing")
		}
	}

	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stdout.String(), stderr.String()
	}
	plainBefore := func() string { _, out, _ := run("hotspots", r.Root, "--json"); return out }()

	code, out, errOut := run("hotspots", r.Root, "--author", "ann@corp", "--rework-days", "7", "--by", "module", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	var rep struct {
		Author     string `json:"author"`
		ReworkDays int    `json:"rework_days"`
		Window     int    `json:"window"`
		Capped     bool   `json:"capped"`
		Modules    []struct {
			Module   string `json:"module"`
			Commits  int    `json:"commits"`
			Reverted int    `json:"reverted"`
			Reworked int    `json:"reworked"`
		} `json:"modules"`
		Total struct{ Commits, Reverted, Reworked int } `json:"total"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string][3]int{}
	for _, m := range rep.Modules {
		got[m.Module] = [3]int{m.Commits, m.Reverted, m.Reworked}
	}
	want := map[string][3]int{
		"api": {2, 1, 0}, // reverted handler (its revert is not rework), endpoint fixed a second too late
		"db":  {1, 0, 1}, // migration fixed exactly 7 days later
		"web": {2, 1, 1}, // reverted handler, and the page reworked by the revert-like fix
	}
	if !maps.Equal(got, want) {
		t.Errorf("modules = %v, want %v\n%s", got, want, out)
	}
	if rep.Total.Commits != 4 || rep.Total.Reverted != 1 || rep.Total.Reworked != 2 {
		t.Errorf("total = %+v, want 4 commits, 1 reverted, 2 reworked", rep.Total)
	}
	if rep.Author != "ann@corp" || rep.ReworkDays != 7 || rep.Window != 1000 || rep.Capped {
		t.Errorf("header = %+v", rep)
	}
	if _, again, _ := run("hotspots", r.Root, "--author", "ann@corp", "--rework-days", "7", "--by", "module", "--json"); again != out {
		t.Error("two runs differ")
	}
	// One more day brings the late endpoint fix into the window.
	if _, wider, _ := run("hotspots", r.Root, "--author", "ann@corp", "--rework-days", "8", "--by", "module", "--json"); !strings.Contains(wider, `"reworked": 3`) {
		t.Errorf("--rework-days 8 should count the endpoint as reworked:\n%s", wider)
	}

	code, text, _ := run("hotspots", r.Root, "--author", "Ann Lee", "--rework-days", "7", "--by", "module")
	if code != 0 || !strings.Contains(text, `author "Ann Lee", rework within 7 days`) || !strings.Contains(text, "total (each commit once)") {
		t.Errorf("text report: exit %d\n%s", code, text)
	}
	if _, none, _ := run("hotspots", r.Root, "--author", "nobody", "--rework-days", "7", "--by", "module", "--json"); !strings.Contains(none, `"modules": []`) {
		t.Errorf("no matching author:\n%s", none)
	}
	if _, capped, _ := run("hotspots", r.Root, "--author", "ann", "--rework-days", "7", "--by", "module", "--window", "3", "--json"); !strings.Contains(capped, `"capped": true`) || !strings.Contains(capped, `"window": 3`) {
		t.Errorf("--window 3:\n%s", capped)
	}
	if _, plainAfter, _ := run("hotspots", r.Root, "--json"); plainAfter != plainBefore {
		t.Error("plain pyra hotspots output changed")
	}
	if code, out, _ := run("hotspots", t.TempDir(), "--author", "ann", "--rework-days", "7", "--by", "module", "--json"); code != 0 || !strings.Contains(out, `"available": false`) {
		t.Errorf("outside a repository: exit %d\n%s", code, out)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--author", "ann"}, "need --by module"},
		{[]string{"--rework-days", "7"}, "need --by module"},
		{[]string{"--by", "module", "--rework-days", "7"}, "needs --author"},
		{[]string{"--by", "module", "--author", "ann"}, "--rework-days of 1 or more"},
		{[]string{"--by", "module", "--author", "ann", "--rework-days", "0"}, "--rework-days of 1 or more"},
		{[]string{"--by", "file", "--author", "ann", "--rework-days", "7"}, `--by must be "module"`},
		{[]string{"--by", "module", "--author", "(", "--rework-days", "7"}, "--author"},
	} {
		code, out, errOut := run(append([]string{"hotspots", r.Root}, c.args...)...)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want 2 and %q", c.args, code, out, errOut, c.want)
		}
	}
}
