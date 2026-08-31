package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func TestStdioServeCompositionRegistersAnnexBTools(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.md"), []byte("# Fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := newStdioServer(root, "test", 12000)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.MCP {
		if !server.HasTool(entry.RepowiseName) {
			t.Errorf("stdio server missing %s", entry.RepowiseName)
		}
	}
}
