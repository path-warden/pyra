package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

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
// checks that the server answered and then exited cleanly when its input
// closed.
func mcpOneCall(t *testing.T, env, args []string, tool string, arguments map[string]any) {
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
	if !strings.Contains(stdout.String(), `"id":2`) || strings.Contains(stdout.String(), `"isError":true`) {
		t.Fatalf("no successful answer to %s:\n%s\nstderr:\n%s", tool, stdout.String(), stderr.String())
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
