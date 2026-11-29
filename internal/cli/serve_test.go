package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/mcp"
)

func TestStdioServeCompositionRegistersAnnexBTools(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.md"), []byte("# Fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := newStdioServer(root, "test", 12000, "all")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.MCP {
		if entry.Routed() && !mcp.IsOptIn(entry.RepowiseName) && !server.HasTool(entry.RepowiseName) {
			t.Errorf("stdio server missing %s", entry.RepowiseName)
		}
	}
}

// TestServeContextManifestFlag (OKF-GRGF6NN9NVWE REQ-1101): `serve` and
// `serve mcp` take --context-manifest, off by default, and the stdio server
// built with it lists each result's sources.
func TestServeContextManifestFlag(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"serve", "mcp"}} {
		cmd, _, err := rootCmd.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		f := cmd.Flags().Lookup("context-manifest")
		if f == nil || f.DefValue != "false" {
			t.Errorf("pyra %v: --context-manifest = %+v, want a flag that defaults to false", args, f)
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc Alpha() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo, err := newIntelRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	for _, manifest := range []bool{false, true} {
		server, err := newStdioServerWith(mcp.ServerOptions{BundleDir: root, ToolProfile: "all", ContextManifest: manifest})
		if err != nil {
			t.Fatal(err)
		}
		text, err := server.CallTool(context.Background(), "search_codebase", map[string]any{"query": "Alpha"})
		_ = server.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(text, `"sources":`) && strings.Contains(text, `"path": "a.go"`); got != manifest {
			t.Errorf("ContextManifest=%v: result lists sources = %v\n%s", manifest, got, text)
		}
	}
}

// TestServeMaxIndexAgeFlag (OKF-GRGF6NN9NVWE REQ-1102): `serve` and `serve
// mcp` take --max-index-age, 0 by default, and the stdio server built with a
// limit refuses a call on a repository that has no index.
func TestServeMaxIndexAgeFlag(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"serve", "mcp"}} {
		cmd, _, err := rootCmd.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		if f := cmd.Flags().Lookup("max-index-age"); f == nil || f.DefValue != "0" {
			t.Errorf("pyra %v: --max-index-age = %+v, want a flag that defaults to 0", args, f)
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := newStdioServerWith(mcp.ServerOptions{BundleDir: root, ToolProfile: "all", MaxIndexAge: 60})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if _, err := server.CallTool(context.Background(), "search_codebase", map[string]any{"query": "a"}); err == nil || !strings.Contains(err.Error(), intelligence.CodeIndexTooOld) {
		t.Errorf("a call with no index under a limit: err = %v, want %s", err, intelligence.CodeIndexTooOld)
	}
}

// TestServeUntrustedCanonFlag (OKF-GRGF6NN9NVWE REQ-1103): `serve` and `serve
// mcp` take --untrusted-canon, off by default.
func TestServeUntrustedCanonFlag(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"serve", "mcp"}} {
		cmd, _, err := rootCmd.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		if f := cmd.Flags().Lookup("untrusted-canon"); f == nil || f.DefValue != "false" {
			t.Errorf("pyra %v: --untrusted-canon = %+v, want a flag that defaults to false", args, f)
		}
	}
}
