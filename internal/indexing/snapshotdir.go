package indexing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// verified is a snapshot directory whose manifest and segment agree: the
// bytes as stored, and the decoded snapshot.
type verified struct {
	Manifest      Manifest
	ManifestBytes []byte
	SegmentName   string
	SegmentBytes  []byte
	Snapshot      Snapshot
}

// segmentName is the only segment file name Publish writes. A manifest that
// names anything else, such as "../x", is refused before any read.
var segmentName = regexp.MustCompile(`^segment-[0-9a-f]{16}\.json$`)

// commitID matches a full SHA-1 or SHA-256 object name.
var commitID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// readSnapshotDir reads and verifies the snapshot in dir: a manifest with one
// segment, the segment's checksum against both checksums in the manifest, a
// readable schema, and the manifest's schema, revision, repository, tool, and
// provider against the segment's (OKF-GRGF6NN9NVWE design 3.9, fact 3). A
// manifest that names a later commit than its segment holds is refused.
func readSnapshotDir(dir string) (verified, error) {
	var v verified
	b, e := readRegular(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return v, e
	}
	var m Manifest
	if e = json.Unmarshal(b, &m); e != nil {
		return v, errors.Join(errors.New("corrupt manifest"), e)
	}
	if (m.Schema != SchemaVersion && m.Schema != LegacySchemaVersion) || len(m.Segments) != 1 {
		return v, errors.New("unsupported snapshot schema")
	}
	seg := m.Segments[0]
	if !segmentName.MatchString(seg.Name) {
		return v, fmt.Errorf("snapshot manifest names an invalid segment %q", seg.Name)
	}
	d, e := readRegular(filepath.Join(dir, seg.Name))
	if e != nil {
		return v, e
	}
	if checksum(d) != seg.Checksum || checksum(d) != m.Checksum {
		return v, errors.New("snapshot checksum mismatch")
	}
	var snap Snapshot
	if e = json.Unmarshal(d, &snap); e != nil {
		return v, e
	}
	if snap.Schema != m.Schema {
		return v, errors.New("unsupported snapshot schema")
	}
	for _, f := range [][3]string{
		{"revision", m.Revision, snap.Revision},
		{"repository", m.Repository, snap.Repository},
		{"tool", m.Tool, snap.Tool},
		{"provider", m.Provider, snap.Provider},
	} {
		if f[1] != f[2] {
			return v, fmt.Errorf("snapshot manifest does not match its segment: %s", f[0])
		}
	}
	snap.Legacy = snap.Schema == LegacySchemaVersion
	return verified{Manifest: m, ManifestBytes: b, SegmentName: seg.Name, SegmentBytes: d, Snapshot: snap}, nil
}

// readRegular reads a regular file and refuses a symbolic link or anything
// else, so that a snapshot directory cannot point a read elsewhere.
func readRegular(path string) ([]byte, error) {
	fi, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return os.ReadFile(path)
}

// ExportError is a snapshot that cannot be exported, or a destination that
// cannot take it. Reason is one of the Export* constants.
type ExportError struct {
	Reason string
	Err    error
}

func (e *ExportError) Error() string { return e.Err.Error() }
func (e *ExportError) Unwrap() error { return e.Err }

// Export refusal reasons.
const (
	ExportMissing     = "missing"      // no readable, verified snapshot
	ExportLegacy      = "legacy"       // schema 1, which an import would refuse
	ExportNotCommit   = "not-a-commit" // a -dirty- or working-tree revision
	ExportDestination = "destination"  // DIR exists and is not an empty directory
)

// Export copies the verified snapshot to out, byte for byte: the segment
// first and manifest.json last, so a reader of out never sees a manifest
// without its segment (REQ-1001). out must be absent or an empty directory.
// It refuses a missing or legacy snapshot and a revision that is not a commit,
// because an import could not check that revision's ancestry.
func (s *Store) Export(ctx context.Context, out string) (Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	v, e := readSnapshotDir(s.Dir)
	if e != nil {
		return Manifest{}, &ExportError{ExportMissing, fmt.Errorf("no verified snapshot to export: %w", e)}
	}
	if v.Snapshot.Legacy {
		return Manifest{}, &ExportError{ExportLegacy, errors.New("the snapshot uses the legacy schema; run `pyra intel reindex` first")}
	}
	if !commitID.MatchString(v.Manifest.Revision) {
		return Manifest{}, &ExportError{ExportNotCommit, fmt.Errorf("the snapshot was built from revision %q, not a commit; commit or stash the changes and run `pyra intel reindex`", v.Manifest.Revision)}
	}
	if e := emptyDestination(out); e != nil {
		return Manifest{}, &ExportError{ExportDestination, e}
	}
	if e := statepath.MkdirAll(out, 0o700); e != nil {
		return Manifest{}, e
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{v.SegmentName, v.SegmentBytes}, {"manifest.json", v.ManifestBytes}} {
		dst := filepath.Join(out, f.name)
		tmp := dst + ".pyra-tmp"
		if e := statepath.WriteFile(tmp, f.data, 0o600); e != nil {
			return Manifest{}, e
		}
		if e := statepath.Rename(tmp, dst); e != nil {
			_ = statepath.Remove(tmp)
			return Manifest{}, e
		}
	}
	return v.Manifest, nil
}

// emptyDestination accepts a path that does not exist or is an empty
// directory, and refuses a symbolic link, a file, or a directory with entries.
func emptyDestination(out string) error {
	fi, e := os.Lstat(out)
	if errors.Is(e, fs.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s exists and is not a directory", out)
	}
	entries, e := os.ReadDir(out)
	if e != nil {
		return e
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty", out)
	}
	return nil
}
