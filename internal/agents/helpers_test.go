package agents

import (
	"path/filepath"
	"testing"
)

// canonicalTempDir returns t.TempDir() with symlinks resolved. BuildPlan
// canonicalizes the store root (for example macOS /var → /private/var), so tests
// that compare generated paths or MCP arguments must use the canonical form.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}
