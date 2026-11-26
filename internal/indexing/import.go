package indexing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// ImportError is a snapshot that was not imported. Reason is one of the
// Import* constants. Every refusal leaves the state directory unchanged
// (OKF-GRGF6NN9NVWE REQ-1003).
type ImportError struct {
	Reason string
	Err    error
}

func (e *ImportError) Error() string { return e.Err.Error() }
func (e *ImportError) Unwrap() error { return e.Err }

// Import refusal reasons.
const (
	ImportInvalid       = "invalid"        // a checksum, a manifest field, or the layout is wrong
	ImportLegacy        = "legacy"         // schema 1
	ImportTool          = "tool"           // built by another intelligence tool version
	ImportMissingCommit = "missing-commit" // the snapshot's commit is not in this clone
	ImportNotAncestor   = "not-ancestor"   // the snapshot's commit is not an ancestor of HEAD
	ImportAncestry      = "ancestry"       // git could not answer the ancestry question
	ImportReadOnly      = "read-only"      // --read-only is on
)

// markerName is the file that records an imported snapshot's revision, so
// that the next `intel update` brings it to HEAD incrementally (design 3.9).
const markerName = "imported.json"

type marker struct {
	Revision string `json:"revision"`
}

// Import verifies the snapshot in dir and publishes it as this store's
// snapshot, with repository as its repository ID (design 3.9, steps 1 to 5).
// check runs on the verified manifest before anything is written; the caller
// uses it for the tool version and the commit's ancestry, and an *ImportError
// it returns passes through unchanged.
//
// Nothing is written before every check passes. Publish then writes the
// segment and, last, the manifest, so an import that stops before the
// manifest's rename leaves the old snapshot in force. The marker is written
// after the manifest: an import that stops between the two leaves a correct
// snapshot whose next update runs in full.
func (s *Store) Import(ctx context.Context, dir, repository string, check func(Manifest) error) (Manifest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	v, e := readSnapshotDir(dir)
	if e != nil {
		return Manifest{}, &ImportError{ImportInvalid, fmt.Errorf("snapshot %s does not verify: %w", dir, e)}
	}
	if v.Snapshot.Legacy {
		return Manifest{}, &ImportError{ImportLegacy, errors.New("the snapshot uses the legacy schema, which an import cannot bring to HEAD")}
	}
	if check != nil {
		if e := check(v.Manifest); e != nil {
			var ie *ImportError
			if errors.As(e, &ie) {
				return Manifest{}, e
			}
			return Manifest{}, &ImportError{ImportInvalid, e}
		}
	}
	if statepath.ReadOnly() {
		return Manifest{}, &ImportError{ImportReadOnly, &statepath.WriteError{Op: "import a snapshot into", Path: s.Dir}}
	}
	snap := v.Snapshot
	snap.Repository = repository
	if e := s.Publish(ctx, snap); e != nil {
		return Manifest{}, e
	}
	data, e := json.Marshal(marker{Revision: snap.Revision})
	if e != nil {
		return Manifest{}, e
	}
	if e := safepath.AtomicWrite(statepath.Confine(s.Root), filepath.Join(s.Dir, markerName), data, 0o600, 0o700); e != nil {
		return Manifest{}, e
	}
	m := v.Manifest
	m.Repository = repository
	return m, nil
}

// ImportedRevision returns the revision that the last import recorded, and
// whether an import marker exists.
func (s *Store) ImportedRevision() (string, bool) {
	b, e := readRegular(filepath.Join(s.Dir, markerName))
	if e != nil {
		return "", false
	}
	var m marker
	if json.Unmarshal(b, &m) != nil {
		return "", true
	}
	return m.Revision, true
}

// ClearImported removes the import marker. A missing marker is not an error.
func (s *Store) ClearImported() error {
	e := statepath.Remove(filepath.Join(s.Dir, markerName))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
