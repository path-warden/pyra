// Package coverage parses common coverage report formats into deterministic repository-relative models.
package coverage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type Format string

const (
	FormatLCOV       Format = "lcov"
	FormatCobertura  Format = "cobertura"
	FormatClover     Format = "clover"
	FormatCoveragePy Format = "coverage.py"
)

type LineRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

func (r LineRange) Valid() bool { return r.Start > 0 && r.End >= r.Start }
func (r LineRange) Intersects(o LineRange) bool {
	return r.Valid() && o.Valid() && r.Start <= o.End && o.Start <= r.End
}

type LineCoverage struct {
	Line    int  `json:"line"`
	Hits    int  `json:"hits"`
	Covered bool `json:"covered"`
}
type FileCoverage struct {
	Path         string         `json:"path"`
	OriginalPath string         `json:"original_path,omitempty"`
	Unresolved   bool           `json:"unresolved,omitempty"`
	Lines        []LineCoverage `json:"lines,omitempty"`
	Ranges       []LineRange    `json:"ranges,omitempty"`
	LineRanges   []LineRange    `json:"line_ranges,omitempty"`
	Covered      int            `json:"covered"`
	Total        int            `json:"total"`
	CoveredLines int            `json:"covered_lines"`
	TotalLines   int            `json:"total_lines"`
}
type TestCoverage struct {
	ID     string         `json:"id"`
	TestID string         `json:"test_id,omitempty"`
	Files  []FileCoverage `json:"files"`
}
type UnresolvedPath struct {
	OriginalPath string `json:"original_path"`
	Reason       string `json:"reason"`
}
type CoverageRun struct {
	Digest     string           `json:"digest"`
	Format     Format           `json:"format"`
	Files      []FileCoverage   `json:"files"`
	Tests      []TestCoverage   `json:"tests,omitempty"`
	Unresolved []UnresolvedPath `json:"unresolved,omitempty"`
}
type ParseError struct {
	Format Format
	Err    error
}

func (e *ParseError) Error() string { return fmt.Sprintf("%s coverage: %v", e.Format, e.Err) }
func (e *ParseError) Unwrap() error { return e.Err }
func digest(b []byte) string        { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func resolve(root, original string) (string, bool, string) {
	p := strings.TrimSpace(filepath.FromSlash(original))
	if p == "" {
		return original, true, "empty path"
	}
	ar, err := filepath.Abs(root)
	if err != nil {
		return original, true, "invalid repository root"
	}
	ar, _ = filepath.EvalSymlinks(ar)
	var abs string
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Join(ar, p)
	}
	rel, err := filepath.Rel(ar, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return original, true, "outside repository root"
	}
	if real, e := filepath.EvalSymlinks(abs); e == nil {
		rr, e := filepath.Rel(ar, real)
		if e != nil || rr == ".." || strings.HasPrefix(rr, ".."+string(filepath.Separator)) {
			return original, true, "symlink escapes repository root"
		}
	}
	return filepath.ToSlash(rel), false, ""
}

type xmlLine struct {
	Number int    `xml:"number,attr"`
	Num    int    `xml:"num,attr"`
	Hits   int    `xml:"hits,attr"`
	Count  int    `xml:"count,attr"`
	Rate   string `xml:"line-rate,attr"`
}

func normalize(f *FileCoverage) {
	sort.SliceStable(f.Lines, func(i, j int) bool { return f.Lines[i].Line < f.Lines[j].Line })
	out := f.Lines[:0]
	for _, l := range f.Lines {
		if l.Line < 1 {
			continue
		}
		if len(out) > 0 && out[len(out)-1].Line == l.Line {
			if l.Hits > out[len(out)-1].Hits {
				out[len(out)-1].Hits = l.Hits
			}
			out[len(out)-1].Covered = out[len(out)-1].Covered || l.Covered || l.Hits > 0
		} else {
			l.Covered = l.Covered || l.Hits > 0
			out = append(out, l)
		}
	}
	f.Lines = out
	f.Total = len(out)
	f.Covered = 0
	for _, l := range out {
		if l.Covered || l.Hits > 0 {
			f.Covered++
		}
	}
	f.TotalLines = f.Total
	f.CoveredLines = f.Covered
	f.Ranges = nil
	for _, l := range out {
		if l.Covered || l.Hits > 0 {
			r := LineRange{l.Line, l.Line}
			if n := len(f.Ranges); n > 0 && f.Ranges[n-1].End+1 == r.Start {
				f.Ranges[n-1].End++
			} else {
				f.Ranges = append(f.Ranges, r)
			}
		}
	}
	f.LineRanges = append([]LineRange(nil), f.Ranges...)
}
func addPath(root string, f *FileCoverage, unresolved *[]UnresolvedPath) {
	p, u, reason := resolve(root, f.OriginalPath)
	f.Path = p
	f.Unresolved = u
	if u {
		*unresolved = append(*unresolved, UnresolvedPath{f.OriginalPath, reason})
	}
}
func finish(data []byte, format Format, root string, files []FileCoverage, tests []TestCoverage) CoverageRun {
	r := CoverageRun{Digest: digest(data), Format: format}
	merged := map[string]FileCoverage{}
	for _, f := range files {
		normalize(&f)
		if old, ok := merged[f.Path]; ok {
			old.Lines = append(old.Lines, f.Lines...)
			old.Unresolved = old.Unresolved || f.Unresolved
			merged[f.Path] = old
		} else {
			merged[f.Path] = f
		}
	}
	for _, f := range merged {
		normalize(&f)
		r.Files = append(r.Files, f)
	}
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Path < r.Files[j].Path })
	tm := map[string]TestCoverage{}
	for _, t := range tests {
		for i := range t.Files {
			normalize(&t.Files[i])
		}
		sort.Slice(t.Files, func(i, j int) bool { return t.Files[i].Path < t.Files[j].Path })
		if old, ok := tm[t.ID]; ok {
			old.Files = append(old.Files, t.Files...)
			tm[t.ID] = old
		} else {
			tm[t.ID] = t
		}
	}
	for _, t := range tm {
		for i := range t.Files {
			normalize(&t.Files[i])
		}
		r.Tests = append(r.Tests, t)
	}
	sort.Slice(r.Tests, func(i, j int) bool { return r.Tests[i].ID < r.Tests[j].ID })
	return r
}

func Parse(data []byte, root string) (CoverageRun, error) {
	t := bytes.TrimSpace(data)
	if len(t) == 0 {
		return CoverageRun{}, &ParseError{Err: errors.New("empty report")}
	}
	if t[0] == '<' {
		var h struct{ XMLName xml.Name }
		if err := xml.Unmarshal(t, &h); err != nil {
			return CoverageRun{}, &ParseError{Err: fmt.Errorf("malformed XML: %w", err)}
		}
		n := strings.ToLower(h.XMLName.Local)
		switch n {
		case "coverage":
			low := bytes.ToLower(t)
			if bytes.Contains(low, []byte("<project")) || bytes.Contains(low, []byte("clover")) {
				return ParseClover(data, root)
			}
			if bytes.Contains(low, []byte("version=")) && !bytes.Contains(low, []byte("branch-rate")) {
				return ParseCoveragePy(data, root)
			}
			return ParseCobertura(data, root)
		case "results", "report":
			return ParseClover(data, root)
		default:
			return CoverageRun{}, &ParseError{Err: fmt.Errorf("unsupported XML root %q", h.XMLName.Local)}
		}
	}
	return ParseLCOV(data, root)
}

type lcovRecord struct {
	path  string
	lines []LineCoverage
}

func ParseLCOV(data []byte, root string) (CoverageRun, error) {
	var fs []FileCoverage
	var ur []UnresolvedPath
	var rec lcovRecord
	flush := func() {
		if rec.path != "" {
			f := FileCoverage{OriginalPath: rec.path, Lines: rec.lines}
			addPath(root, &f, &ur)
			fs = append(fs, f)
		}
		rec = lcovRecord{}
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "SF:") {
			flush()
			rec.path = strings.TrimPrefix(line, "SF:")
		} else if strings.HasPrefix(line, "DA:") {
			p := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(p) < 2 {
				return CoverageRun{}, &ParseError{Format: FormatLCOV, Err: errors.New("invalid DA record")}
			}
			n, e := strconv.Atoi(strings.TrimSpace(p[0]))
			h, e2 := strconv.Atoi(strings.TrimSpace(p[1]))
			if e != nil || e2 != nil || n < 1 || h < 0 {
				return CoverageRun{}, &ParseError{Format: FormatLCOV, Err: errors.New("invalid line hit count")}
			}
			rec.lines = append(rec.lines, LineCoverage{Line: n, Hits: h, Covered: h > 0})
		} else if strings.HasPrefix(line, "end_of_record") {
			flush()
		}
	}
	flush()
	if len(fs) == 0 {
		return CoverageRun{}, &ParseError{Format: FormatLCOV, Err: errors.New("no file records")}
	}
	r := finish(data, FormatLCOV, root, fs, nil)
	r.Unresolved = uniqueUnresolved(ur)
	return r, nil
}

type xmlClass struct {
	Filename    string    `xml:"filename,attr"`
	Name        string    `xml:"name,attr"`
	Lines       []xmlLine `xml:"lines>line"`
	DirectLines []xmlLine `xml:"line"`
}
type xmlDoc struct {
	XMLName  xml.Name
	Packages []struct {
		Classes []xmlClass `xml:"classes>class"`
	} `xml:"packages>package"`
	Classes []xmlClass `xml:"classes>class"`
	Files   []xmlClass `xml:"files>file"`
	Project []struct {
		Packages []struct {
			Classes []xmlClass `xml:"file"`
		} `xml:"package"`
	} `xml:"project"`
}

func parseXML(data []byte, root string, format Format) (CoverageRun, error) {
	var d xmlDoc
	if err := xml.Unmarshal(data, &d); err != nil {
		return CoverageRun{}, &ParseError{Format: format, Err: err}
	}
	var cs []xmlClass
	for _, p := range d.Packages {
		cs = append(cs, p.Classes...)
	}
	cs = append(cs, d.Classes...)
	cs = append(cs, d.Files...)
	for _, p := range d.Project {
		for _, q := range p.Packages {
			cs = append(cs, q.Classes...)
		}
	}
	if len(cs) == 0 {
		return CoverageRun{}, &ParseError{Format: format, Err: errors.New("no file records")}
	}
	var fs []FileCoverage
	var ur []UnresolvedPath
	for _, c := range cs {
		path := c.Filename
		if path == "" {
			path = c.Name
		}
		if path == "" {
			continue
		}
		f := FileCoverage{OriginalPath: path}
		lines := append(append([]xmlLine{}, c.Lines...), c.DirectLines...)
		for _, l := range lines {
			n := l.Number
			if n == 0 {
				n = l.Num
			}
			if n < 1 {
				return CoverageRun{}, &ParseError{Format: format, Err: errors.New("invalid line number")}
			}
			h := l.Hits
			if h == 0 {
				h = l.Count
			}
			if h == 0 && l.Rate != "0" && l.Rate != "" {
				rate, e := strconv.ParseFloat(l.Rate, 64)
				if e != nil {
					return CoverageRun{}, &ParseError{Format: format, Err: e}
				}
				if rate > 0 {
					h = 1
				}
			}
			f.Lines = append(f.Lines, LineCoverage{Line: n, Hits: h, Covered: h > 0})
		}
		addPath(root, &f, &ur)
		fs = append(fs, f)
	}
	if len(fs) == 0 {
		return CoverageRun{}, &ParseError{Format: format, Err: errors.New("no file records")}
	}
	r := finish(data, format, root, fs, nil)
	r.Unresolved = uniqueUnresolved(ur)
	return r, nil
}
func ParseCobertura(d []byte, r string) (CoverageRun, error) { return parseXML(d, r, FormatCobertura) }
func ParseClover(d []byte, r string) (CoverageRun, error)    { return parseXML(d, r, FormatClover) }
func ParseCoveragePy(d []byte, r string) (CoverageRun, error) {
	return parseXML(d, r, FormatCoveragePy)
}
func uniqueUnresolved(in []UnresolvedPath) []UnresolvedPath {
	m := map[string]UnresolvedPath{}
	for _, u := range in {
		m[u.OriginalPath] = u
	}
	out := make([]UnresolvedPath, 0, len(m))
	for _, u := range m {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OriginalPath < out[j].OriginalPath })
	return out
}
func ParseReport(d []byte, r string) (CoverageRun, error) { return Parse(d, r) }
func Import(d []byte, r string) (CoverageRun, error)      { return Parse(d, r) }

type ImpactedTests struct {
	Measured []string `json:"measured"`
	Inferred []string `json:"inferred"`
}

func Impacted(run CoverageRun, changed map[string][]LineRange) ([]string, []string) {
	seen := map[string]bool{}
	for _, t := range run.Tests {
		for _, f := range t.Files {
			ranges := f.Ranges
			if len(ranges) == 0 {
				for _, l := range f.Lines {
					if l.Covered || l.Hits > 0 {
						ranges = append(ranges, LineRange{l.Line, l.Line})
					}
				}
			}
			for _, have := range ranges {
				for _, want := range changed[f.Path] {
					if have.Intersects(want) {
						seen[t.ID] = true
					}
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for x := range seen {
		out = append(out, x)
	}
	sort.Strings(out)
	return out, nil
}

// StoreSchema is the durable coverage format version.
const StoreSchema = 1

// CoverageSnapshot is the persisted, raw-report-free coverage view. Runs are
// retained by digest so importing the same report is idempotent.
type coverageSegment struct {
	Digest   string `json:"digest"`
	Checksum string `json:"checksum"`
}
type coverageManifest struct {
	Schema   int               `json:"schema"`
	Segments []coverageSegment `json:"segments"`
	Checksum string            `json:"checksum"`
}
type CoverageSnapshot struct {
	Schema    int           `json:"schema"`
	Runs      []CoverageRun `json:"runs"`
	Aggregate CoverageRun   `json:"aggregate"`
}

// Store persists coverage only below root/.pyra/intelligence/coverage.
type Store struct {
	Root string
	Dir  string
	mu   sync.RWMutex
}

func NewStore(root string) (*Store, error) {
	a, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	a = filepath.Clean(a)
	if real, e := filepath.EvalSymlinks(a); e == nil {
		a = real
	}
	if st, e := os.Stat(a); e != nil || !st.IsDir() {
		if e == nil {
			e = errors.New("repository root is not a directory")
		}
		return nil, e
	}
	return &Store{Root: a, Dir: statepath.Intelligence(a, "coverage")}, nil
}

func (s *Store) ensureDir() error {
	if err := safepath.EnsureDir(statepath.Confine(s.Root), s.Dir, 0700); err != nil {
		return err
	}
	return statepath.Chmod(s.Dir, 0700)
}

func mergeRuns(runs []CoverageRun) CoverageRun {
	aggregate := CoverageRun{Format: Format("aggregate")}
	files := map[string]FileCoverage{}
	tests := map[string]TestCoverage{}
	for _, run := range runs {
		for _, f := range run.Files {
			normalize(&f)
			old, ok := files[f.Path]
			if !ok {
				files[f.Path] = f
				continue
			}
			old.OriginalPath = f.OriginalPath
			old.Unresolved = old.Unresolved || f.Unresolved
			old.Lines = append(old.Lines, f.Lines...)
			normalize(&old)
			files[f.Path] = old
		}
		for _, test := range run.Tests {
			old, ok := tests[test.ID]
			if !ok {
				tests[test.ID] = test
				continue
			}
			byPath := map[string]FileCoverage{}
			for _, f := range old.Files {
				byPath[f.Path] = f
			}
			for _, f := range test.Files {
				normalize(&f)
				if prior, exists := byPath[f.Path]; exists {
					prior.Lines = append(prior.Lines, f.Lines...)
					normalize(&prior)
					byPath[f.Path] = prior
				} else {
					byPath[f.Path] = f
				}
			}
			old.Files = old.Files[:0]
			for _, f := range byPath {
				old.Files = append(old.Files, f)
			}
			sort.Slice(old.Files, func(i, j int) bool { return old.Files[i].Path < old.Files[j].Path })
			tests[test.ID] = old
		}
	}
	for _, f := range files {
		aggregate.Files = append(aggregate.Files, f)
	}
	sort.Slice(aggregate.Files, func(i, j int) bool { return aggregate.Files[i].Path < aggregate.Files[j].Path })
	for _, t := range tests {
		aggregate.Tests = append(aggregate.Tests, t)
	}
	sort.Slice(aggregate.Tests, func(i, j int) bool { return aggregate.Tests[i].ID < aggregate.Tests[j].ID })
	return aggregate
}

func (s *Store) Publish(ctx context.Context, run CoverageRun) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureDir(); err != nil {
		return err
	}
	// Serialize only the normalized model; raw report bytes are never accepted.
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	d := run.Digest
	if !validDigest(d) {
		d = digest(b)
		run.Digest = d
		b, err = json.Marshal(run)
		if err != nil {
			return err
		}
	}
	target := filepath.Join(s.Dir, d+".json")
	if _, err = os.Lstat(target); os.IsNotExist(err) {
		tmp, e := statepath.CreateTemp(s.Dir, ".run-*.tmp")
		if e != nil {
			return e
		}
		tmpName := tmp.Name()
		defer func() { _ = statepath.Remove(tmpName) }()
		if _, e = tmp.Write(b); e == nil {
			e = tmp.Chmod(0600)
		}
		if closeErr := tmp.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return e
		}

		if e = statepath.Rename(tmpName, target); e != nil {
			return e
		}
	} else if err != nil {
		return err
	}
	return s.updateManifest()
}
func (s *Store) updateManifest() error {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	segments := make([]coverageSegment, 0, len(entries))
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".json") || len(n) != 69 || !validDigest(strings.TrimSuffix(n, ".json")) {
			continue
		}
		path := filepath.Join(s.Dir, n)
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return errors.New("coverage segment is not a regular file")
		}
		if e = statepath.Chmod(path, 0600); e != nil {
			return e
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		segments = append(segments, coverageSegment{Digest: strings.TrimSuffix(n, ".json"), Checksum: digest(b)})
	}
	sort.Slice(segments, func(i, j int) bool { return segments[i].Digest < segments[j].Digest })
	payload, err := json.Marshal(struct {
		Schema   int               `json:"schema"`
		Segments []coverageSegment `json:"segments"`
	}{StoreSchema, segments})
	if err != nil {
		return err
	}
	m, err := json.Marshal(coverageManifest{Schema: StoreSchema, Segments: segments, Checksum: digest(payload)})
	if err != nil {
		return err
	}
	return safepath.AtomicWrite(statepath.Confine(s.Root), filepath.Join(s.Dir, "manifest.json"), m, 0600, 0700)
}

func (s *Store) Read(ctx context.Context) (CoverageSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return CoverageSnapshot{}, err
	}
	manifestPath := filepath.Join(s.Dir, "manifest.json")
	mst, err := os.Lstat(manifestPath)
	if err != nil {
		return CoverageSnapshot{}, err
	}
	if mst.Mode()&os.ModeSymlink != 0 || !mst.Mode().IsRegular() {
		return CoverageSnapshot{}, errors.New("coverage manifest is not a regular file")
	}
	mb, err := os.ReadFile(manifestPath)
	if err != nil {
		return CoverageSnapshot{}, err
	}
	var m coverageManifest
	if err = json.Unmarshal(mb, &m); err != nil {
		return CoverageSnapshot{}, fmt.Errorf("corrupt coverage manifest: %w", err)
	}
	payload, _ := json.Marshal(struct {
		Schema   int               `json:"schema"`
		Segments []coverageSegment `json:"segments"`
	}{m.Schema, m.Segments})
	if m.Schema != StoreSchema || digest(payload) != m.Checksum {
		return CoverageSnapshot{}, errors.New("coverage manifest checksum mismatch")
	}
	runs := make([]CoverageRun, 0, len(m.Segments))
	for _, seg := range m.Segments {
		if !validDigest(seg.Digest) || !validDigest(seg.Checksum) {
			return CoverageSnapshot{}, errors.New("coverage manifest contains invalid digest")
		}
		path := filepath.Join(s.Dir, seg.Digest+".json")
		st, e := os.Lstat(path)
		if e != nil {
			return CoverageSnapshot{}, e
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return CoverageSnapshot{}, errors.New("coverage segment is not a regular file")
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return CoverageSnapshot{}, e
		}
		if digest(b) != seg.Checksum {
			return CoverageSnapshot{}, fmt.Errorf("coverage checksum mismatch: %s", seg.Digest)
		}
		var run CoverageRun
		if e = json.Unmarshal(b, &run); e != nil {
			return CoverageSnapshot{}, fmt.Errorf("corrupt coverage run: %w", e)
		}
		if run.Digest != seg.Digest {
			return CoverageSnapshot{}, errors.New("coverage digest mismatch")
		}
		runs = append(runs, run)
	}
	return CoverageSnapshot{Schema: StoreSchema, Runs: runs, Aggregate: mergeRuns(runs)}, nil
}

// Load is an ergonomic alias for Read.
func (s *Store) Load(ctx context.Context) (CoverageSnapshot, error) { return s.Read(ctx) }

func (s *Store) Remove() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return statepath.RemoveAll(s.Dir)

}
func ImpactedWithInferred(r CoverageRun, c map[string][]LineRange, i []string) ([]string, []string) {
	m, _ := Impacted(r, c)
	measured := map[string]bool{}
	for _, x := range m {
		measured[x] = true
	}
	seen := map[string]bool{}
	for _, x := range i {
		if x != "" && !measured[x] && !seen[x] {
			seen[x] = true
		}
	}
	out := make([]string, 0, len(seen))
	for x := range seen {
		out = append(out, x)
	}
	sort.Strings(out)
	return m, out
}
func EvaluateImpact(r CoverageRun, c map[string][]LineRange, i []string) ImpactedTests {
	m, g := ImpactedWithInferred(r, c, i)
	return ImpactedTests{m, g}
}
func Merge(rs ...CoverageRun) []CoverageRun {
	m := map[string]CoverageRun{}
	for _, r := range rs {
		m[r.Digest] = r
	}
	out := make([]CoverageRun, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Digest < out[j].Digest })
	return out
}
