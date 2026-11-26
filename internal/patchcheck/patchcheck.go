// Package patchcheck builds unified diffs and verifies that they apply to the
// working tree without modifying it (OKF-GZQ0FA2VP32F REQ-302, REQ-303).
package patchcheck

import (
	"bytes"
	stdcontext "context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/statepath"
)

const context = 3

// maxLCS bounds the quadratic line diff; larger changed regions are emitted
// as one replacement, which is still a correct diff.
const maxLCS = 4_000_000

type op struct {
	kind byte // ' ', '-', '+'
	line string
}

// UnifiedDiff returns a git-style unified diff of path from old to new with
// three lines of context, or "" when they are equal.
func UnifiedDiff(path, old, new string) string {
	if old == new {
		return ""
	}
	a, b := splitLines(old), splitLines(new)
	ops := diffLines(a, b)
	var out strings.Builder
	fmt.Fprintf(&out, "--- a/%s\n+++ b/%s\n", path, path)
	// Group changes into hunks with context, merging hunks whose context
	// would overlap.
	var changes []int
	for i, o := range ops {
		if o.kind != ' ' {
			changes = append(changes, i)
		}
	}
	for k := 0; k < len(changes); {
		first := changes[k]
		last := first
		for k+1 < len(changes) && changes[k+1]-last <= 2*context+1 {
			k++
			last = changes[k]
		}
		k++
		start, end := max(0, first-context), min(len(ops), last+context+1)
		oldStart, newStart := 1, 1
		for _, o := range ops[:start] {
			if o.kind != '+' {
				oldStart++
			}
			if o.kind != '-' {
				newStart++
			}
		}
		oldN, newN := 0, 0
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				oldN++
			}
			if o.kind != '-' {
				newN++
			}
		}
		if oldN == 0 {
			oldStart--
		}
		if newN == 0 {
			newStart--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldN, newStart, newN)
		for _, o := range ops[start:end] {
			out.WriteByte(o.kind)
			out.WriteString(o.line)
			if !strings.HasSuffix(o.line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func diffLines(a, b []string) []op {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var ops []op
	for _, l := range a[:pre] {
		ops = append(ops, op{' ', l})
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(ma)*len(mb) > maxLCS {
		for _, l := range ma {
			ops = append(ops, op{'-', l})
		}
		for _, l := range mb {
			ops = append(ops, op{'+', l})
		}
	} else {
		ops = append(ops, lcsOps(ma, mb)...)
	}
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, op{' ', l})
	}
	return ops
}

func lcsOps(a, b []string) []op {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	var ops []op
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, op{'-', a[i]})
			i++
		default:
			ops = append(ops, op{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, op{'-', a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, op{'+', b[j]})
	}
	return ops
}

// ErrGitUnavailable reports that git is not installed.
var ErrGitUnavailable = errors.New("git is not available to verify the patch")

// Verify checks that diff applies cleanly to the files under root with
// `git apply --check`. It reads the diff from a temporary file outside the
// repository and points GIT_INDEX_FILE at a temporary path, so neither the
// working tree nor the index can change.
func Verify(root, diff string) error {
	if strings.TrimSpace(diff) == "" {
		return errors.New("empty patch")
	}
	if !gitexec.Available() {
		return ErrGitUnavailable
	}
	dir, err := statepath.MkdirTemp("", "pyra-patch-*")
	if err != nil {
		return err
	}
	defer func() { _ = statepath.RemoveAll(dir) }()
	patchFile := filepath.Join(dir, "change.diff")
	if err := statepath.WriteFile(patchFile, []byte(diff), 0o600); err != nil {
		return err
	}
	git := gitexec.Runner{Dir: root, Env: []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}}
	cmd, err := git.Command(stdcontext.Background(), "apply", "--check", patchFile)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("patch does not apply cleanly: %s", msg)
	}
	return nil
}

// DeleteLines returns content without lines start..end (1-based, inclusive),
// also dropping one adjacent blank line so no double blank line remains.
func DeleteLines(content string, start, end int) (string, error) {
	lines := splitLines(content)
	if start < 1 || end < start || end > len(lines) {
		return "", fmt.Errorf("line range %d-%d is outside the file (%d lines)", start, end, len(lines))
	}
	s, e := start-1, end
	blank := func(i int) bool { return i >= 0 && i < len(lines) && strings.TrimSpace(lines[i]) == "" }
	if blank(e) && (s == 0 || blank(s-1)) {
		e++
	} else if blank(s-1) && (e == len(lines) || blank(e)) {
		s--
	}
	return strings.Join(append(append([]string(nil), lines[:s]...), lines[e:]...), ""), nil
}

// topLevelParents are the node kinds whose function children are free
// (top-level) functions.
var topLevelParents = map[string]bool{"source_file": true, "module": true, "program": true, "translation_unit": true}

// DeletableFunction locates a definition that is safe to delete mechanically:
// a free (top-level) function named name whose name is on line. Methods,
// receivers, class members, runtime protocol (dunder) methods, and decorated
// or exported definitions are refused, because runtimes, interfaces,
// overrides, and decorators call them without a name reference a code graph
// can see. It returns the 1-based inclusive line span, or the reason the
// definition cannot be deleted (OKF-GZQ0FA2VP32F REQ-301, REQ-304).
func DeletableFunction(ops *codeintel.Ops, file, name string, line int) (start, end int, reason string) {
	pf, err := ops.Parse(file)
	if err != nil {
		return 0, 0, err.Error()
	}
	return DeletableIn(pf, name, line)
}

// DeletableIn is DeletableFunction over an already parsed file.
func DeletableIn(pf *codeintel.ParsedFile, name string, line int) (start, end int, reason string) {
	if strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") {
		return 0, 0, name + " is a runtime protocol method"
	}
	funcKinds := map[string]bool{}
	for _, k := range pf.Profile().FunctionKinds {
		funcKinds[k] = true
	}
	reason = "the definition could not be located"
	done := false
	var visit func(c codeintel.Node)
	visit = func(c codeintel.Node) {
		if done || c.IsZero() {
			return
		}
		if nm := c.Field("name"); !nm.IsZero() && !c.Same(nm) && nm.Text() == name && nm.Line() == line {
			done = true
			switch parent := c.Parent(); {
			case !funcKinds[c.Type()]:
				reason = name + " is not a function"
			case !c.Field("receiver").IsZero():
				reason = name + " is a method; interfaces and runtimes may call it without a visible reference"
			case parent.IsZero():
				reason = "the definition has no parent node"
			case parent.Type() == "decorated_definition":
				reason = name + " is decorated; the decorator may register it"
			case parent.Type() == "export_statement":
				reason = name + " is exported"
			case !topLevelParents[parent.Type()]:
				reason = name + " is a member of an enclosing type or scope"
			default:
				start, end, reason = leadingCommentStart(pf, c.Line()), nodeEndLine(pf, c), ""
			}
			return
		}
		for _, k := range c.AllChildren() {
			visit(k)
		}
	}
	visit(pf.Root())
	return start, end, reason
}

func nodeEndLine(pf *codeintel.ParsedFile, n codeintel.Node) int {
	end := n.EndByte()
	src := pf.Source()
	if end > 0 && end <= len(src) && src[end-1] == '\n' {
		end--
	}
	return strings.Count(string(src[:end]), "\n") + 1
}

// leadingCommentStart extends a definition's first line upward over the
// comment block directly above it (no blank line in between), so deleting
// the definition does not orphan its doc comment.
func leadingCommentStart(pf *codeintel.ParsedFile, start int) int {
	lines := strings.Split(string(pf.Source()), "\n")
	isComment := func(l string) bool {
		t := strings.TrimSpace(l)
		if pf.Lang() == "python" {
			return strings.HasPrefix(t, "#")
		}
		return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
	}
	for start > 1 && start-2 < len(lines) && isComment(lines[start-2]) {
		start--
	}
	return start
}
