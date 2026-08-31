// Package security provides deterministic, offline working-tree and Git-history
// checks for high-confidence credential and unsafe-source signals.
package security

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Config bounds scanning. Zero values select conservative defaults.
type Config struct {
	Root              string
	MaxFileBytes      int64
	MaxFiles          int
	MaxHistoryObjects int
	MaxHistoryBytes   int64
	Concurrency       int
	IncludeHistory    bool
}

// Finding intentionally contains no matched value. Fingerprint is SHA-256 of
// the exact matched bytes, and Preview is a short irreversible-ish redaction.
type Finding struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Preview     string `json:"preview"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Commit      string `json:"commit,omitempty"`
}

// Result is the complete scan result, sorted by path, line, type, fingerprint.
type Result struct {
	Findings []Finding `json:"findings"`
}

// Detector documents a built-in detector. Matching is kept private so callers
// cannot accidentally persist sensitive input.
type Detector struct {
	Name        string
	Description string
}

var registry = []Detector{
	{"private-key", "PEM private-key headers"},
	{"aws-access-key", "AWS access-key identifiers"},
	{"github-token", "GitHub personal access tokens"},
	{"credential-assignment", "high-confidence quoted credential assignments"},
	{"unsafe-source", "shell/eval source signals"},
}

// Detectors returns a copy of the stable built-in detector registry.
func Detectors() []Detector { return append([]Detector(nil), registry...) }

var patterns = []struct {
	typ string
	re  *regexp.Regexp
}{
	{"private-key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`)},
	{"aws-access-key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"github-token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`)},
	{"credential-assignment", regexp.MustCompile(`(?i)\b(?:password|passwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token)\b\s*[:=]\s*["'][^"'\r\n]{12,}["']`)},
	{"unsafe-source", regexp.MustCompile(`(?i)\b(?:eval|exec|os\.system|subprocess\.Popen)\s*\(`)},
}

func defaults(c Config) Config {
	if c.Root == "" {
		c.Root = "."
	}
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = 2 << 20
	}
	if c.MaxFiles <= 0 {
		c.MaxFiles = 10000
	}
	if c.MaxHistoryObjects <= 0 {
		c.MaxHistoryObjects = 10000
	}
	if c.MaxHistoryBytes <= 0 {
		c.MaxHistoryBytes = 64 << 20
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 4
	}
	return c
}

// Scan scans regular files below Config.Root without following symlinks.
func Scan(ctx context.Context, c Config) (Result, error) {
	c = defaults(c)
	root, err := filepath.Abs(c.Root)
	if err != nil {
		return Result{}, err
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return Result{}, fmt.Errorf("security root: %w", err)
	}
	ignore := loadIgnore(root)
	var out []Finding
	files := 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".git" || ignored(rel, true, ignore) {
				return filepath.SkipDir
			}
			return nil
		}
		if files >= c.MaxFiles {
			return filepath.SkipDir
		}
		if ignored(rel, false, ignore) || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > c.MaxFileBytes {
			return nil
		}
		files++
		f, e := os.Open(path)
		if e != nil {
			return nil
		}
		fs := scanReader(ctx, f, rel, c.MaxFileBytes)
		closeErr := f.Close()
		if fs.err != nil {
			return fs.err
		}
		if closeErr != nil {
			return closeErr
		}
		out = append(out, fs.findings...)
		return nil
	})
	sortFindings(out)
	return Result{Findings: out}, err
}

type scanResult struct {
	findings []Finding
	err      error
}

func scanReader(ctx context.Context, r io.Reader, path string, max int64) scanResult {
	// Keep only a small lookahead for binary detection; the body is consumed
	// incrementally by Scanner and never retained.
	lr := io.LimitReader(r, max+1)
	br := bufio.NewReaderSize(lr, 32<<10)
	probe, _ := br.Peek(min(int(max), 8192))
	if bytes.IndexByte(probe, 0) >= 0 {
		return scanResult{}
	}
	var out []Finding
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 4096), 1<<20)
	line, total := 0, int64(0)
	for sc.Scan() {
		line++
		total += int64(len(sc.Bytes())) + 1
		if total > max {
			return scanResult{}
		}
		if err := ctx.Err(); err != nil {
			return scanResult{err: err}
		}
		text := sc.Text()
		for _, p := range patterns {
			for _, m := range p.re.FindAllString(text, -1) {
				out = append(out, makeFinding(p.typ, m, path, line))
			}
		}
	}
	if sc.Err() != nil {
		return scanResult{err: sc.Err()}
	}
	if total > max {
		return scanResult{}
	}
	return scanResult{findings: out}
}
func makeFinding(typ, match, path string, line int) Finding {
	h := sha256.Sum256([]byte(match))
	return Finding{Type: typ, Fingerprint: hex.EncodeToString(h[:]), Preview: redact(match), Path: path, Line: line}
}
func redact(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 6 {
		return "[REDACTED]"
	}
	return s[:2] + "…[REDACTED]…" + s[len(s)-2:]
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func sortFindings(f []Finding) {
	sort.Slice(f, func(i, j int) bool {
		a, b := f[i], f[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.Fingerprint < b.Fingerprint
	})
}

func loadIgnore(root string) []string {
	b, e := os.ReadFile(filepath.Join(root, ".gitignore"))
	if e != nil {
		return nil
	}
	var p []string
	for _, x := range strings.Split(string(b), "\n") {
		x = strings.TrimSpace(x)
		if x != "" && !strings.HasPrefix(x, "#") {
			p = append(p, strings.TrimPrefix(x, "/"))
		}
	}
	return p
}
func ignored(path string, dir bool, pats []string) bool {
	for _, p := range pats {
		p = strings.TrimSuffix(p, "/")
		if ok, _ := filepath.Match(p, path); ok {
			return true
		}
		if strings.HasPrefix(path, p+"/") {
			return true
		}
		if dir && strings.HasPrefix(p, path+"/") {
			return false
		}
	}
	return false
}

// scanGit runs read-only Git plumbing and deduplicates blobs by object id.
func scanGit(ctx context.Context, c Config) (Result, error) {
	c = defaults(c)
	root, err := filepath.Abs(c.Root)
	if err != nil {
		return Result{}, err
	}
	ignore := loadIgnore(root)
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-list", "--objects", "--all")
	raw, err := cmd.Output()
	if err != nil {
		return Result{}, err
	}
	type obj struct{ id, path string }
	var objs []obj
	seen := map[string]bool{}
	for _, ln := range strings.Split(string(raw), "\n") {
		f := strings.Fields(ln)
		if len(f) != 2 || seen[f[0]] || ignored(filepath.ToSlash(f[1]), false, ignore) {
			continue
		}
		seen[f[0]] = true
		objs = append(objs, obj{f[0], filepath.ToSlash(f[1])})
		if len(objs) >= c.MaxHistoryObjects {
			break
		}
	}
	var out []Finding
	total := int64(0)
	for _, o := range objs {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		q := exec.CommandContext(ctx, "git", "-C", root, "cat-file", "blob", o.id)
		b, e := q.Output()
		if e != nil {
			continue
		}
		total += int64(len(b))
		if total > c.MaxHistoryBytes {
			break
		}
		sr := scanReader(ctx, bytes.NewReader(b), o.path, c.MaxFileBytes)
		if sr.err != nil {
			return Result{}, sr.err
		}
		commit := historyCommit(ctx, root, o.path)
		for i := range sr.findings {
			sr.findings[i].Commit = commit
		}
		out = append(out, sr.findings...)
	}
	sortFindings(out)
	return Result{Findings: out}, nil
}
func historyCommit(ctx context.Context, root, path string) string {
	b, e := exec.CommandContext(ctx, "git", "-C", root, "log", "--all", "-n", "1", "--format=%H", "--", path).Output()
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ScanHistory scans reachable Git blobs without checkout or mutation.
func ScanHistory(ctx context.Context, c Config) (Result, error) { return scanGit(ctx, c) }

// ScanAll scans the working tree and optionally reachable history.
func ScanAll(ctx context.Context, c Config) (Result, error) {
	r, e := Scan(ctx, c)
	if e != nil {
		return r, e
	}
	if !c.IncludeHistory {
		return r, nil
	}
	h, e := ScanHistory(ctx, c)
	if e != nil {
		return r, e
	}
	r.Findings = append(r.Findings, h.Findings...)
	sortFindings(r.Findings)
	return r, nil
}

// Scanner is a reusable scanner with immutable bounds.
type Scanner struct{ Config Config }

// NewScanner constructs a scanner. The configuration is copied.
func NewScanner(c Config) *Scanner { return &Scanner{Config: c} }

// Scan executes a working-tree scan.
func (s *Scanner) Scan(ctx context.Context) (Result, error) { return Scan(ctx, s.Config) }

// ScanHistory executes a bounded read-only history scan.
func (s *Scanner) ScanHistory(ctx context.Context) (Result, error) { return ScanHistory(ctx, s.Config) }

// ScanWorkingTree is an explicit alias for Scan.
func ScanWorkingTree(ctx context.Context, c Config) (Result, error) { return Scan(ctx, c) }

// DefaultDetectors is the conventional registry name.
func DefaultDetectors() []Detector { return Detectors() }
