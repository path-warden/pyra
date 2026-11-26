package hookctx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// stateSchemaVersion versions the session de-duplication state file.
const stateSchemaVersion = 1

// statePruneAge is how long an untouched session state file is kept.
const statePruneAge = 7 * 24 * time.Hour

// sessionState records the artifacts already cited in one agent session
// (REQ-202). It lives at .pyra/intelligence/hooks/<session>.json.
type sessionState struct {
	SchemaVersion int      `json:"schema_version"`
	Cited         []string `json:"cited"`
	UpdatedAt     string   `json:"updated_at"`
}

// StateDir is the Pyra-owned directory holding hook session state.
func StateDir(root string) string {
	return statepath.Intelligence(root, "hooks")
}

var safeKeyRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// stateFile maps a session key to a file name. Keys that are not plain
// file-name characters (or would be hidden) are hashed.
func stateFile(root, key string) string {
	name := key
	if !safeKeyRe.MatchString(key) || strings.HasPrefix(key, ".") {
		sum := sha256.Sum256([]byte(key))
		name = "s-" + hex.EncodeToString(sum[:16])
	}
	return filepath.Join(StateDir(root), name+".json")
}

// loadState reads the session state; a missing or corrupt file yields an
// empty state (a corrupt file is replaced on the next save).
func loadState(root, key string) sessionState {
	data, err := os.ReadFile(stateFile(root, key))
	if err != nil {
		return sessionState{SchemaVersion: stateSchemaVersion}
	}
	var st sessionState
	if json.Unmarshal(data, &st) != nil || st.SchemaVersion != stateSchemaVersion {
		return sessionState{SchemaVersion: stateSchemaVersion}
	}
	return st
}

// saveState writes the state atomically and prunes stale session files.
func saveState(root, key string, st sessionState, now time.Time) error {
	st.SchemaVersion = stateSchemaVersion
	st.UpdatedAt = now.UTC().Format(time.RFC3339)
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := stateFile(root, key)
	if err := safepath.AtomicWrite(statepath.Confine(root), path, append(data, '\n'), 0o600, 0o700); err != nil {
		return err
	}
	pruneStates(root, path, now)
	return nil
}

// pruneStates removes session state files not updated within statePruneAge.
func pruneStates(root, keep string, now time.Time) {
	entries, err := os.ReadDir(StateDir(root))
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(StateDir(root), e.Name())
		if path == keep {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) <= statePruneAge {
			continue
		}
		if safepath.Check(statepath.Confine(root), path) == nil {
			_ = statepath.Remove(path)
		}
	}
}
