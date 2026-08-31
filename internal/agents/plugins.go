package agents

import (
	"fmt"
	"path/filepath"
	"strings"
)

// PluginPath resolves a checked-in plugin asset under root and rejects
// traversal or absolute paths. It is suitable for installers copying command
// and skill assets into a repository-local directory.
func PluginPath(root string, id ID, relative string) (string, error) {
	if id != Claude && id != Codex {
		return "", fmt.Errorf("unsupported plugin agent %q", id)
	}
	if relative == "" || filepath.IsAbs(relative) {
		return "", fmt.Errorf("plugin path must be relative")
	}
	clean := filepath.Clean(relative)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("plugin path escapes plugin root: %q", relative)
	}
	base, err := filepath.Abs(filepath.Join(root, "plugins", string(id)))
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(base, clean)
	rel, err := filepath.Rel(base, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("plugin path escapes plugin root: %q", relative)
	}
	return candidate, nil
}
