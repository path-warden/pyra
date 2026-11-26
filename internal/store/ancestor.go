package store

import (
	"os"
	"path/filepath"

	"github.com/chasedputnam/pyra/internal/canon"
	"github.com/chasedputnam/pyra/internal/config"
)

// ResolveAncestor walks parent directories from storeRoot toward the repository
// root (detected via .git/ or filesystem boundary), looking for .okf/config.yaml
// files. For each ancestor store found, it loads the Canon corpus and checks
// whether the target artifact ID exists. Returns the artifact path and true if
// found, or empty string and false if not found. Errors in ancestor stores
// (malformed config, corrupt Canon) are silently ignored — the reference is
// treated as unresolved rather than causing a crash.
func ResolveAncestor(storeRoot, targetID string) (artifactPath string, found bool) {
	resolved := ResolveAncestors(storeRoot, []string{targetID})
	if p, ok := resolved[targetID]; ok {
		return p, true
	}
	return "", false
}

// ResolveAncestors resolves a batch of artifact IDs against ancestor stores.
// It walks parent directories once, loading each ancestor corpus at most once,
// and returns a map from resolved IDs to their artifact paths.
func ResolveAncestors(storeRoot string, targetIDs []string) map[string]string {
	if len(targetIDs) == 0 {
		return nil
	}
	abs, err := filepath.Abs(storeRoot)
	if err != nil {
		return nil
	}

	pending := make(map[string]bool, len(targetIDs))
	for _, id := range targetIDs {
		pending[id] = true
	}
	resolved := make(map[string]string)

	cur := filepath.Dir(abs) // start from parent of storeRoot
	for {
		if cur == "/" || cur == "." {
			break
		}

		if hasOKFConfig(cur) {
			arts := loadAncestorCorpus(cur)
			for _, a := range arts {
				if pending[a.ID] {
					resolved[a.ID] = a.Path
					delete(pending, a.ID)
				}
			}
			if len(pending) == 0 {
				break
			}
		}

		// Stop at repository root (presence of .git).
		if isRepoRoot(cur) {
			break
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			break // filesystem root
		}
		cur = parent
	}
	return resolved
}

func hasOKFConfig(dir string) bool {
	_, err := os.Stat(config.Path(dir))
	return err == nil
}

func isRepoRoot(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil // .git can be a directory or a file (worktrees/submodules)
}

func loadAncestorCorpus(dir string) []canon.Artifact {
	cfg, err := config.Load(dir)
	if err != nil {
		return nil
	}
	arts, err := canon.LoadCorpus(dir, cfg)
	if err != nil {
		return nil
	}
	return arts
}
