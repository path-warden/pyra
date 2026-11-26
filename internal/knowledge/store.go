package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// Store persists generated intelligence separately from the authority store.
// It never reads or writes Canon; all content here is advisory and may be
// regenerated at any time.
type Store struct {
	base string
	root string
	mu   sync.Mutex
}

type diskEnvelope struct {
	Version  int    `json:"version"`
	Model    Model  `json:"model"`
	Checksum string `json:"checksum"`
}

var ErrCorrupt = errors.New("knowledge store is corrupt")

// NewStore creates a store rooted below repoRoot/.pyra/intelligence/knowledge.
// The directory is private because generated intelligence can contain source
// excerpts and model output.
func NewStore(repoRoot string) *Store {
	if repoRoot == "" {
		repoRoot = "."
	}
	if abs, err := filepath.Abs(repoRoot); err == nil {
		repoRoot = abs
	}
	if real, err := filepath.EvalSymlinks(repoRoot); err == nil {
		repoRoot = real
	}
	return &Store{base: repoRoot, root: statepath.Intelligence(repoRoot, "knowledge")}
}

// Open is an alias useful to callers that prefer an explicit name.
func Open(repoRoot string) *Store { return NewStore(repoRoot) }

// NewStoreAt opens an explicitly selected intelligence directory. It is
// intended for callers that already resolved the repository metadata root.
func NewStoreAt(path string) *Store { return &Store{base: path, root: path} }

// Root returns the private persistence directory.
func (s *Store) Root() string {
	if s == nil {
		return ""
	}
	return s.root
}

func (s *Store) ensure() error {
	if s == nil || s.root == "" {
		return errors.New("nil knowledge store")
	}
	if err := safepath.EnsureDir(statepath.Confine(s.base), s.root, 0o700); err != nil {
		return err
	}
	return statepath.Chmod(s.root, 0o700)
}

func checksumModel(m Model) (string, []byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return "", nil, err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), b, nil
}

// Load reads the model. A missing model is an empty model, while malformed or
// tampered data is rejected rather than silently discarded.
func (s *Store) Load() (Model, error) {
	if s == nil {
		return Model{}, errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(s.root, "model.json"))
	if os.IsNotExist(err) {
		return Model{}, nil
	}
	if err != nil {
		return Model{}, err
	}
	var e diskEnvelope
	if err := json.Unmarshal(b, &e); err != nil {
		return Model{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if e.Version != 1 || e.Checksum == "" {
		return Model{}, fmt.Errorf("%w: invalid envelope", ErrCorrupt)
	}
	got, _, err := checksumModel(e.Model)
	if err != nil || !strings.EqualFold(got, e.Checksum) {
		return Model{}, ErrCorrupt
	}
	return e.Model, nil
}

// Model is a convenience alias for Load.
func (s *Store) Model() (Model, error) { return s.Load() }

// Save atomically persists a complete model and its saved items.
func (s *Store) Save(m Model) error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(m)
}

func (s *Store) saveLocked(m Model) error {
	if err := s.ensure(); err != nil {
		return err
	}
	sum, _, err := checksumModel(m)
	if err != nil {
		return err
	}
	e := diskEnvelope{Version: 1, Model: m, Checksum: sum}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomicKnowledgeWrite(statepath.Confine(s.base), filepath.Join(s.root, "model.json"), b)
}

func atomicKnowledgeWrite(root, path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := safepath.Check(root, path); err != nil {
		return err
	}
	f, err := statepath.CreateTemp(dir, ".knowledge-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = statepath.Remove(name) }()
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = safepath.Check(root, path); err != nil {
		return err
	}
	if err = statepath.Rename(name, path); err != nil {
		return err
	}
	d, openErr := os.Open(dir)
	if openErr != nil {
		return nil
	} // rename is still durable at the file level
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// ApplyCorrection applies an optimistic correction and records it durably.
// Repeating the same correction is idempotent. The expected fingerprint may
// be either the complete fact fingerprint or the evidence-only fingerprint.
func (s *Store) ApplyCorrection(c Correction) error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	for _, old := range m.Corrections {
		if old == c {
			return nil
		}
	}
	if err := m.ApplyCorrection(c); err != nil {
		return err
	}
	m.Corrections = append(m.Corrections, c)
	return s.saveLocked(m)
}

func (s *Store) loadUnlocked() (Model, error) {
	b, err := os.ReadFile(filepath.Join(s.root, "model.json"))
	if os.IsNotExist(err) {
		return Model{}, nil
	}
	if err != nil {
		return Model{}, err
	}
	var e diskEnvelope
	if json.Unmarshal(b, &e) != nil || e.Version != 1 {
		return Model{}, ErrCorrupt
	}
	got, _, _ := checksumModel(e.Model)
	if !strings.EqualFold(got, e.Checksum) {
		return Model{}, ErrCorrupt
	}
	return e.Model, nil
}

// Invalidate persists invalidation for only pages whose evidence cites paths.
func (s *Store) Invalidate(paths []string) error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	m.Invalidate(paths)
	return s.saveLocked(m)
}

// Regenerate replaces one page, preserving all unrelated pages and saved items.
func (s *Store) Regenerate(page Page) error {
	if s == nil || page.ID == "" {
		return errors.New("invalid page")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	found := false
	for i := range m.Pages {
		if m.Pages[i].ID == page.ID {
			m.Pages[i] = page
			found = true
			break
		}
	}
	if !found {
		m.Pages = append(m.Pages, page)
	}
	m.reapplyCorrections()
	return s.saveLocked(m)
}

// Remove deletes only this intelligence knowledge directory.
func (s *Store) Remove() error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return statepath.RemoveAll(s.root)
}

// SaveItem durably adds one saved item without changing generated pages.
func (s *Store) SaveItem(item SavedItem) error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	if err := m.Save(item); err != nil {
		return err
	}
	return s.saveLocked(m)
}

// UnsaveItem durably removes a saved item. It is idempotent.
func (s *Store) UnsaveItem(id string) error {
	if s == nil {
		return errors.New("nil knowledge store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	m.Unsave(id)
	return s.saveLocked(m)
}

// CorrectionRecords returns the durable correction log.
func (s *Store) CorrectionRecords() ([]Correction, error) {
	m, err := s.Load()
	if err != nil {
		return nil, err
	}
	return append([]Correction(nil), m.Corrections...), nil
}

// SaveModel is an explicit spelling of Save for route handlers.
func (s *Store) SaveModel(m Model) error { return s.Save(m) }
