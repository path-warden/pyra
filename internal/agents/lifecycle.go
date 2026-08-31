package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// UninstallPlan describes only repository-local integration files that contain
// Pyra-owned configuration. It is intentionally a plan: no authority or
// intelligence data is removed and no filesystem mutation occurs.
type UninstallPlan struct {
	Root   string
	Agents []ID
	Files  []string
}

// PlanUninstall discovers selected integration files without touching them.
// Callers can review the returned paths before applying their own removal.
func PlanUninstall(root string, selected []ID) (UninstallPlan, error) {
	ids, err := normalizeIDs(selected)
	if err != nil {
		return UninstallPlan{}, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return UninstallPlan{}, err
	}
	paths := map[ID][]string{Claude: {filepath.Join(root, ".mcp.json")}, Pi: {filepath.Join(root, ".pi", "settings.json")}, Codex: {filepath.Join(root, ".codex", "config.toml")}, OpenCode: {filepath.Join(root, "opencode.json"), filepath.Join(root, "opencode.jsonc")}, Kiro: {filepath.Join(root, ".kiro", "settings", "mcp.json")}, VSCode: {filepath.Join(root, ".vscode", "mcp.json")}, Cursor: {filepath.Join(root, ".cursor", "mcp.json")}, Hermes: {filepath.Join(root, ".hermes", "mcp.json")}}
	out := UninstallPlan{Root: root, Agents: ids}
	for _, id := range ids {
		for _, p := range paths[id] {
			if _, statErr := os.Stat(p); statErr == nil {
				out.Files = append(out.Files, p)
			} else if !os.IsNotExist(statErr) {
				return UninstallPlan{}, fmt.Errorf("inspect %s: %w", p, statErr)
			}
		}
	}
	sort.Strings(out.Files)
	return out, nil

}
