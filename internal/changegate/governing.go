package changegate

import (
	"sort"

	"github.com/chasedputnam/pyra/internal/store"
)

// Governing returns the governance findings for files — one per (file,
// governing live artifact) — using exactly the resolution the change-aware gate
// enforces, sorted by (File, Artifact). It is read-only and skips the drift
// pass, so callers outside the gate (the agent context hooks,
// OKF-6XT62SP2VB99 REQ-104, REQ-201) cite the same authority the gate would.
func Governing(s *store.Store, files []string) []Finding {
	if s == nil || len(files) == 0 {
		return nil
	}
	fileSet := make(map[string]bool, len(files))
	for _, f := range files {
		fileSet[f] = true
	}
	out := governanceFindings(s, fileSet)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Artifact < out[j].Artifact
	})
	return out
}

// IsGoverningStatus reports whether an artifact with this lifecycle status
// governs code under the change-aware gate: Accepted, or a requirement/design
// that carries no status section.
func IsGoverningStatus(status string) bool { return isGoverning(status) }
