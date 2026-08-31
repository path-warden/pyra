package agents

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginPathRejectsTraversal(t *testing.T) {
	for _, p := range []string{"../escape", ".", "/tmp/escape", "skills/../../escape"} {
		if _, err := PluginPath(t.TempDir(), Claude, p); err == nil {
			t.Errorf("accepted unsafe path %q", p)
		}
	}
}
func TestPluginPathResolvesSupportedAsset(t *testing.T) {
	root := t.TempDir()
	got, err := PluginPath(root, Codex, "skills/pyra/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "plugins", "codex", "skills", "pyra", "SKILL.md")
	if got != want || strings.Contains(got, "..") {
		t.Fatalf("path=%q want %q", got, want)
	}
}
