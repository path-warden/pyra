// Package triage persists code-health finding dispositions —
// false_positive, acknowledged, resolved — by stable fingerprint in
// .pyra/intelligence/triage.json, and feeds them back into code health
// (OKF-GZQ0FA2VP32F Requirement 4). Triage is operational state: it is
// never written to a Canon root and nothing on the `pyra gate` path reads it.
package triage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// Status is a recorded disposition.
type Status string

// Statuses (REQ-401).
const (
	FalsePositive Status = codehealth.TriageFalsePositive
	Acknowledged  Status = codehealth.TriageAcknowledged
	Resolved      Status = codehealth.TriageResolved
)

// ParseStatus validates a status name.
func ParseStatus(s string) (Status, error) {
	switch st := Status(strings.TrimSpace(s)); st {
	case FalsePositive, Acknowledged, Resolved:
		return st, nil
	}
	return "", fmt.Errorf("unknown triage status %q (want false_positive, acknowledged, or resolved)", s)
}

// Entry is one recorded disposition. FileSHA is the content hash of the
// finding's file when it was recorded; a resolved finding reopens when the
// content changes (REQ-405).
type Entry struct {
	Status     Status `json:"status"`
	Reason     string `json:"reason"`
	Marker     string `json:"marker"`
	File       string `json:"file"`
	FileSHA    string `json:"file_sha"`
	RecordedAt string `json:"recorded_at"`
}

const schemaVersion = 1

type fileFormat struct {
	SchemaVersion int              `json:"schema_version"`
	Entries       map[string]Entry `json:"entries"`
}

// ErrCorrupt reports a triage file that cannot be parsed; it is left in
// place (REQ-409).
var ErrCorrupt = errors.New("triage file is unreadable or corrupt")

// Store is the triage file of one repository.
type Store struct {
	root string
	cfg  config.Config
}

// Open returns the store for root.
func Open(root string, cfg config.Config) *Store { return &Store{root: root, cfg: cfg} }

// Path is the triage file location.
func (s *Store) Path() string { return statepath.Intelligence(s.root, "triage.json") }

// Load reads the entries. A missing file is empty; an unreadable or corrupt
// file returns ErrCorrupt and is never modified.
func (s *Store) Load() (map[string]Entry, error) {
	data, err := os.ReadFile(s.Path())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Entry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	var ff fileFormat
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ff); err != nil || ff.SchemaVersion != schemaVersion {
		if err == nil {
			err = fmt.Errorf("schema_version %d", ff.SchemaVersion)
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, s.Path(), err)
	}
	if ff.Entries == nil {
		ff.Entries = map[string]Entry{}
	}
	return ff.Entries, nil
}

// Set records e for fingerprint fp with an atomic write. It refuses to
// overwrite a corrupt file (REQ-409) and to write under a Canon root
// (REQ-408).
func (s *Store) Set(fp string, e Entry) error {
	if !fingerprintRe.MatchString(fp) {
		return fmt.Errorf("invalid finding fingerprint %q", fp)
	}
	if err := s.checkNotCanon(); err != nil {
		return err
	}
	entries, err := s.Load()
	if err != nil {
		return err
	}
	entries[fp] = e
	// encoding/json writes map keys sorted, so the file is deterministic.
	data, err := json.MarshalIndent(fileFormat{SchemaVersion: schemaVersion, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	return safepath.AtomicWrite(statepath.Confine(s.root), s.Path(), append(data, '\n'), 0o600, 0o700)
}

func (s *Store) checkNotCanon() error {
	rel, err := filepath.Rel(s.root, s.Path())
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	for _, cr := range s.cfg.CanonRoots {
		cr = strings.Trim(filepath.ToSlash(filepath.Clean(cr)), "/")
		if cr == "." || cr == "" || rel == cr || strings.HasPrefix(rel, cr+"/") {
			return fmt.Errorf("refusing to write triage state under Canon root %q", cr)
		}
	}
	return nil
}

var (
	fingerprintRe = regexp.MustCompile(`^[0-9a-f]{16}$`)
	wsRe          = regexp.MustCompile(`\s+`)
)

// Fingerprint is a stable finding identity: a hash of the marker, file,
// function, and the whitespace-normalized source snippet (REQ-401).
func Fingerprint(marker, file, symbol, snippet string) string {
	norm := strings.TrimSpace(wsRe.ReplaceAllString(snippet, " "))
	sum := sha256.Sum256([]byte(marker + "\x00" + file + "\x00" + symbol + "\x00" + norm))
	return hex.EncodeToString(sum[:8])
}

// Hook returns a codehealth.Inputs.Triage function over entries: it
// fingerprints each finding from its source line (none when it has no line)
// and reports the recorded status. A resolved entry reports open ("")
// once the file content differs from when it was recorded (REQ-405).
func Hook(root string, entries map[string]Entry) func(codehealth.Finding) (string, string, string) {
	var mu sync.Mutex
	lines := map[string][]string{}
	shas := map[string]string{}
	load := func(file string) {
		if _, ok := lines[file]; ok {
			return
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			lines[file], shas[file] = nil, ""
			return
		}
		lines[file] = strings.Split(string(data), "\n")
		shas[file] = contentSHA(data)
	}
	return func(f codehealth.Finding) (string, string, string) {
		mu.Lock()
		defer mu.Unlock()
		load(f.File)
		// A finding without a line (god_file, god_class) is identified by its
		// marker, file, and function alone: its details carry counts that
		// change with every edit and would re-fingerprint it (REQ-401).
		snippet := ""
		if ls := lines[f.File]; f.LineStart > 0 && f.LineStart <= len(ls) {
			snippet = ls[f.LineStart-1]
		}
		fp := Fingerprint(f.Biomarker, f.File, f.Function, snippet)
		e, ok := entries[fp]
		if !ok {
			return fp, "", ""
		}
		if e.Status == Resolved && e.FileSHA != shas[f.File] {
			return fp, "", "" // reopened: the file changed since it was resolved
		}
		return fp, string(e.Status), e.Reason
	}
}

// FileSHA hashes a repository file's content.
func FileSHA(root, file string) string {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return ""
	}
	return contentSHA(data)
}

func contentSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Record finds the finding with fingerprint fp in rep (analyzed with the
// Hook and IncludeTriaged so every finding carries its fingerprint) and
// stores its disposition.
func Record(s *Store, root string, rep codehealth.Report, fp string, status Status, reason string, now time.Time) (Entry, error) {
	if strings.TrimSpace(reason) == "" {
		return Entry{}, errors.New("a triage reason is required")
	}
	for _, f := range rep.Files {
		for _, fd := range f.Findings {
			if fd.Fingerprint != fp {
				continue
			}
			e := Entry{Status: status, Reason: strings.TrimSpace(reason), Marker: fd.Biomarker, File: fd.File,
				FileSHA: FileSHA(root, fd.File), RecordedAt: now.UTC().Format(time.RFC3339)}
			return e, s.Set(fp, e)
		}
	}
	return Entry{}, fmt.Errorf("no current finding has fingerprint %s (run `pyra health --json` to list fingerprints)", fp)
}
