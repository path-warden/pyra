package codehealth

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Clone-detection constants (documented; not learned).
const (
	cloneWindow = 30            // token window size
	cloneBase   = 1099511628211 // FNV-style polynomial base
	cloneMod    = (1 << 61) - 1 // large prime modulus
)

// detectClones runs a deterministic Rabin-Karp pass over normalized token
// windows across all files and returns per-file clone findings. A window that
// hashes equal AND is byte-equal (after normalization) to a window in another
// file is a clone. Test-file clones map to duplicated_assertion_block; others to
// dry_violation.
func detectClones(in *Inputs, contexts []*FileContext) map[string][]Finding {
	if in.Root == "" {
		return nil
	}
	type site struct {
		file string
		toks []string
	}
	var sites []site
	for _, fc := range contexts {
		data, err := os.ReadFile(filepath.Join(in.Root, fc.Path))
		if err != nil {
			continue
		}
		sites = append(sites, site{file: fc.Path, toks: normalizeTokens(string(data))})
	}

	// hash of a window → list of (file, joined tokens) for verification.
	type occ struct {
		file string
		key  string
	}
	seen := map[uint64][]occ{}
	cloned := map[string]bool{} // files involved in a verified clone
	for _, s := range sites {
		if len(s.toks) < cloneWindow {
			continue
		}
		for i := 0; i+cloneWindow <= len(s.toks); i++ {
			win := s.toks[i : i+cloneWindow]
			key := strings.Join(win, " ")
			h := windowHash(win)
			for _, o := range seen[h] {
				if o.file != s.file && o.key == key {
					cloned[s.file] = true
					cloned[o.file] = true
				}
			}
			seen[h] = append(seen[h], occ{file: s.file, key: key})
		}
	}

	out := map[string][]Finding{}
	for _, f := range sortedStrings(cloned) {
		bm := "dry_violation"
		if isTestFile(f) {
			bm = "duplicated_assertion_block"
		}
		out[f] = append(out[f], Finding{Biomarker: bm, Severity: "medium", File: f,
			Details: "duplicated code block detected"})
	}
	return out
}

// normalizeTokens splits source into identifier/operator tokens, folding all
// identifiers/numbers to a single placeholder so structural clones (renamed
// variables) still match, and dropping whitespace.
func normalizeTokens(src string) []string {
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, "id")
			cur.Reset()
		}
	}
	for _, r := range src {
		switch {
		case r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			cur.WriteRune(r)
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			flush()
			toks = append(toks, string(r))
		}
	}
	flush()
	return toks
}

func windowHash(win []string) uint64 {
	var h uint64
	for _, t := range win {
		for _, b := range []byte(t) {
			h = (h*cloneBase + uint64(b)) % cloneMod
		}
		h = (h*cloneBase + 0x1f) % cloneMod
	}
	return h
}

func isTestFile(path string) bool {
	base := filepath.Base(path)
	return strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") ||
		strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasSuffix(base, "Test.java")
}

func sortedStrings(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CloneSpan is one occurrence of a duplicated block: 1-based inclusive lines.
type CloneSpan struct {
	File  string `json:"file"`
	Start int    `json:"start_line"`
	End   int    `json:"end_line"`
}

// ClonePair is a maximal pair of duplicated token runs, at least cloneWindow
// normalized tokens long. Exact reports byte-identical source lines.
type ClonePair struct {
	A, B   CloneSpan
	Tokens int
	Exact  bool
}

// maxOccurrencesPerWindow bounds pairing work on highly repetitive code.
const maxOccurrencesPerWindow = 8

// maxPairsPerFilePair bounds the pairs reported between two files (or
// within one), so periodic files such as tables cannot yield thousands.
const maxPairsPerFilePair = 16

// maxCloneTokens bounds how far one pair is extended.
const maxCloneTokens = 4000

// CloneOccurrences returns the clone pairs across files, including pairs in
// the same file, with line spans (OKF-GZQ0FA2VP32F REQ-202). It uses the same
// normalization and window as the dry_violation detector, which it does not
// change. Pairs are sorted by (A, B).
func CloneOccurrences(root string, files []string) []ClonePair {
	type site struct {
		file  string
		toks  []string
		lines []int
		src   []string
	}
	var sites []site
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue
		}
		toks, lines := positionedTokens(string(data))
		sites = append(sites, site{file: f, toks: toks, lines: lines, src: strings.Split(string(data), "\n")})
	}
	type pos struct{ s, i int }
	seen := map[uint64][]pos{}
	var pairs []ClonePair
	have := map[string]bool{}
	perFiles := map[[2]string]int{}
	for si, s := range sites {
		for i := 0; i+cloneWindow <= len(s.toks); i++ {
			win := s.toks[i : i+cloneWindow]
			h := windowHash(win)
			key := strings.Join(win, " ")
			for _, p := range seen[h] {
				o := sites[p.s]
				if perFiles[[2]string{o.file, s.file}] >= maxPairsPerFilePair {
					continue
				}
				if strings.Join(o.toks[p.i:p.i+cloneWindow], " ") != key {
					continue
				}
				if p.s == si && p.i+cloneWindow > i {
					continue // overlapping run in the same file
				}
				// Only start at the left edge of a maximal run.
				if p.i > 0 && i > 0 && o.toks[p.i-1] == s.toks[i-1] {
					continue
				}
				n := cloneWindow
				for n < maxCloneTokens && p.i+n < len(o.toks) && i+n < len(s.toks) && o.toks[p.i+n] == s.toks[i+n] && (p.s != si || p.i+n < i) {
					n++
				}
				a := CloneSpan{File: o.file, Start: o.lines[p.i], End: o.lines[p.i+n-1]}
				b := CloneSpan{File: s.file, Start: s.lines[i], End: s.lines[i+n-1]}
				id := fmt.Sprintf("%v|%v", a, b)
				if have[id] {
					continue
				}
				have[id] = true
				exact := a.End-a.Start == b.End-b.Start
				if exact {
					for k := 0; k <= a.End-a.Start; k++ {
						if o.src[a.Start-1+k] != s.src[b.Start-1+k] {
							exact = false
							break
						}
					}
				}
				pairs = append(pairs, ClonePair{A: a, B: b, Tokens: n, Exact: exact})
				perFiles[[2]string{o.file, s.file}]++
			}
			if len(seen[h]) < maxOccurrencesPerWindow {
				seen[h] = append(seen[h], pos{si, i})
			}
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		return fmt.Sprintf("%s:%09d:%s:%09d", pairs[i].A.File, pairs[i].A.Start, pairs[i].B.File, pairs[i].B.Start) <
			fmt.Sprintf("%s:%09d:%s:%09d", pairs[j].A.File, pairs[j].A.Start, pairs[j].B.File, pairs[j].B.Start)
	})
	return pairs
}

// positionedTokens is normalizeTokens with each token's 1-based line.
func positionedTokens(src string) ([]string, []int) {
	var toks []string
	var lines []int
	var cur strings.Builder
	line, curLine := 1, 1
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, "id")
			lines = append(lines, curLine)
			cur.Reset()
		}
	}
	for _, r := range src {
		switch {
		case r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			if cur.Len() == 0 {
				curLine = line
			}
			cur.WriteRune(r)
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			flush()
			toks = append(toks, string(r))
			lines = append(lines, line)
		}
		if r == '\n' {
			line++
		}
	}
	flush()
	return toks, lines
}

// SeverityDeduction is the kernel's base deduction for a severity.
func SeverityDeduction(severity string) float64 { return severityDeduction[severity] }
