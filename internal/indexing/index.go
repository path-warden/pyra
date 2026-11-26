// Package indexing contains the durable, deterministic snapshot substrate for repository intelligence.
package indexing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// SchemaVersion is the snapshot schema written. Version 2 added edge origin
// and confidence (OKF-N3GWW3KZRC56 REQ-105).
const SchemaVersion = 2

// LegacySchemaVersion is the pre-edge-metadata schema, still readable
// (REQ-106): its snapshots are returned with Legacy set.
const LegacySchemaVersion = 1

type FileFact struct {
	Path    string             `json:"path"`
	Digest  string             `json:"digest"`
	Bytes   int64              `json:"bytes"`
	Symbols int                `json:"symbols"`
	Source  string             `json:"source,omitempty"`
	Metrics map[string]float64 `json:"metrics,omitempty"`
	Git     map[string]any     `json:"git,omitempty"`
}
type SymbolFact struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	File       string   `json:"file"`
	Line       int      `json:"line"`
	Definition bool     `json:"definition"`
	References []string `json:"references,omitempty"`
}
type EdgeFact struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	// Origin and Confidence record how the edge was resolved; see
	// internal/codegraph/edge_constants.go. Legacy snapshots lack them.
	Origin     string  `json:"origin,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}
type Snapshot struct {
	Schema     int                `json:"schema"`
	Revision   string             `json:"revision"`
	Repository string             `json:"repository"`
	Tool       string             `json:"tool"`
	Provider   string             `json:"provider"`
	Files      []FileFact         `json:"files"`
	Symbols    []SymbolFact       `json:"symbols"`
	References []EdgeFact         `json:"references,omitempty"`
	Metrics    map[string]float64 `json:"metrics,omitempty"`
	Graph      []EdgeFact         `json:"graph,omitempty"`
	Git        map[string]any     `json:"git,omitempty"`
	Created    string             `json:"created"`
	// Legacy is set on read when the snapshot predates edge metadata.
	Legacy bool `json:"-"`
}
type Manifest struct {
	Schema     int       `json:"schema"`
	Revision   string    `json:"revision"`
	Repository string    `json:"repository"`
	Tool       string    `json:"tool"`
	Provider   string    `json:"provider"`
	Segments   []Segment `json:"segments"`
	Checksum   string    `json:"checksum"`
}
type Segment struct {
	Name     string `json:"name"`
	Checksum string `json:"checksum"`
	Bytes    int64  `json:"bytes"`
}

func checksum(b []byte) string         { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func StableJSON(v any) ([]byte, error) { return json.Marshal(v) }

// Store publishes complete snapshots atomically. Readers only trust a manifest
// whose segment checksums and schema agree.
type Store struct {
	Root string
	Dir  string
	mu   sync.RWMutex
}

func NewStore(root string) (*Store, error) {
	a, e := filepath.Abs(root)
	if e != nil {
		return nil, e
	}
	if real, err := filepath.EvalSymlinks(a); err == nil {
		a = real
	}
	return &Store{Root: a, Dir: statepath.Intelligence(a)}, nil
}
func (s *Store) lock() (*os.File, error) {
	return statepath.OpenFile(filepath.Join(s.Dir, ".lock"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}
func (s *Store) Publish(ctx context.Context, snap Snapshot) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := safepath.EnsureDir(statepath.Confine(s.Root), s.Dir, 0700); err != nil {
		return err
	}
	lock, e := s.lock()
	if e != nil {
		return fmt.Errorf("snapshot locked: %w", e)
	}
	defer func() {
		_ = lock.Close()
		_ = statepath.Remove(lock.Name())
	}()
	snap.Schema = SchemaVersion
	if snap.Created == "" {
		snap.Created = time.Unix(0, 0).UTC().Format(time.RFC3339)
	}
	sort.Slice(snap.Files, func(i, j int) bool { return snap.Files[i].Path < snap.Files[j].Path })
	sort.Slice(snap.Symbols, func(i, j int) bool { return snap.Symbols[i].ID < snap.Symbols[j].ID })
	data, e := json.Marshal(snap)
	if e != nil {
		return e
	}
	name := "segment-" + checksum(data)[:16] + ".json"
	if e = safepath.AtomicWrite(statepath.Confine(s.Root), filepath.Join(s.Dir, name), data, 0600, 0700); e != nil {
		return e
	}
	m := Manifest{Schema: SchemaVersion, Revision: snap.Revision, Repository: snap.Repository, Tool: snap.Tool, Provider: snap.Provider, Segments: []Segment{{Name: name, Checksum: checksum(data), Bytes: int64(len(data))}}, Checksum: checksum(data)}
	mb, e := json.Marshal(m)
	if e != nil {
		return e
	}
	return safepath.AtomicWrite(statepath.Confine(s.Root), filepath.Join(s.Dir, "manifest.json"), mb, 0600, 0700)
}
func (s *Store) Read(ctx context.Context) (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	default:
	}
	b, e := os.ReadFile(filepath.Join(s.Dir, "manifest.json"))
	if e != nil {
		return Snapshot{}, e
	}
	var m Manifest
	if e = json.Unmarshal(b, &m); e != nil {
		return Snapshot{}, errors.Join(errors.New("corrupt manifest"), e)
	}
	if (m.Schema != SchemaVersion && m.Schema != LegacySchemaVersion) || len(m.Segments) != 1 {
		return Snapshot{}, errors.New("unsupported snapshot schema")
	}
	seg := m.Segments[0]
	d, e := os.ReadFile(filepath.Join(s.Dir, seg.Name))
	if e != nil {
		return Snapshot{}, e
	}
	if checksum(d) != seg.Checksum || checksum(d) != m.Checksum {
		return Snapshot{}, errors.New("snapshot checksum mismatch")
	}
	var snap Snapshot
	if e = json.Unmarshal(d, &snap); e != nil {
		return Snapshot{}, e
	}
	if snap.Schema != m.Schema {
		return Snapshot{}, errors.New("unsupported snapshot schema")
	}
	snap.Legacy = snap.Schema == LegacySchemaVersion
	return snap, nil
}
func (s *Store) Remove() error { s.mu.Lock(); defer s.mu.Unlock(); return statepath.RemoveAll(s.Dir) }

func DigestFiles(ctx context.Context, root string, paths []string) ([]FileFact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	out := make([]FileFact, 0, len(paths))
	for _, p := range paths {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		b, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if e != nil {
			continue
		}
		out = append(out, FileFact{Path: p, Digest: checksum(b), Bytes: int64(len(b))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
func RepositoryID(root string) string {
	a, _ := filepath.Abs(root)
	a = filepath.Clean(a)
	return checksum([]byte(strings.TrimSuffix(a, string(filepath.Separator))))[:32]
}
