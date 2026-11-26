package changegate

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// SourceKind selects how the change set is obtained.
type SourceKind int

const (
	// SourceStaged reads the git staged index (what a commit would include).
	SourceStaged SourceKind = iota
	// SourceSince reads the diff between a git ref and the working state.
	SourceSince
	// SourceExplicit uses a caller-provided file list and never invokes git.
	SourceExplicit
	// SourceRange reads the files that differ between two commits, Base and
	// Head, ignoring the working tree and the index (OKF-GRGF6NN9NVWE REQ-301).
	SourceRange
)

// Source describes how to obtain the set of changed files.
type Source struct {
	Kind  SourceKind
	Ref   string   // for SourceSince
	Files []string // for SourceExplicit
	Base  string   // for SourceRange
	Head  string   // for SourceRange
}

// RangeError reports a SourceRange that names something other than two
// commits. A caller treats it as "could not evaluate", not as a failed check.
type RangeError struct {
	Value  string
	Reason string
}

func (e *RangeError) Error() string { return fmt.Sprintf("range %s: %s", e.Value, e.Reason) }

// ParseRange splits BASE..HEAD into its two revisions. It refuses anything
// else, including the three-dot form, whose meaning differs.
func ParseRange(arg string) (base, head string, err error) {
	base, head, ok := strings.Cut(arg, "..")
	if !ok || base == "" || head == "" || strings.HasPrefix(head, ".") {
		return "", "", &RangeError{Value: arg, Reason: "must be BASE..HEAD"}
	}
	return base, head, nil
}

// verifyRange checks that base and head are single revisions that name
// commits in the repository at storeRoot, and returns their full IDs.
func verifyRange(storeRoot, base, head string) (string, string, error) {
	value := base + ".." + head
	ids := make([]string, 2)
	for i, ref := range []string{base, head} {
		if err := gitexec.CheckRevision(ref); err != nil {
			return "", "", &RangeError{Value: value, Reason: err.Error()}
		}
		out, err := gitexec.Runner{Dir: storeRoot}.Output("rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return "", "", &RangeError{Value: value, Reason: fmt.Sprintf("%q does not name a commit in this repository", ref)}
		}
		ids[i] = strings.TrimSpace(string(out))
	}
	return ids[0], ids[1], nil
}

// ErrNoChangeSource is returned when a git-backed source is requested but the
// store is not inside a git repository (and no explicit file list was given), so
// the caller reports the change source is unavailable rather than falsely
// reporting zero governed changes.
var ErrNoChangeSource = errors.New("change source unavailable: not a git repository and no explicit file list provided")

// ChangedFiles resolves a Source to store-root-relative, slash-form file paths,
// sorted and de-duplicated. Paths that resolve outside the store root are
// dropped. It is deterministic given repository state.
func ChangedFiles(storeRoot string, src Source) ([]string, error) {
	switch src.Kind {
	case SourceExplicit:
		absStore, err := realAbs(storeRoot)
		if err != nil {
			return nil, err
		}
		// Explicit paths are interpreted relative to the store root.
		return normalize(absStore, absStore, src.Files), nil
	case SourceStaged:
		return gitDiff(storeRoot, []string{"diff", "--cached", "--name-only"})
	case SourceSince:
		if strings.TrimSpace(src.Ref) == "" {
			return nil, fmt.Errorf("--since requires a git ref")
		}
		return gitDiff(storeRoot, []string{"diff", "--name-only", src.Ref})
	case SourceRange:
		if _, err := gitTopLevel(storeRoot); err != nil {
			return nil, ErrNoChangeSource
		}
		base, head, err := verifyRange(storeRoot, src.Base, src.Head)
		if err != nil {
			return nil, err
		}
		return gitDiff(storeRoot, []string{"diff", "--name-only", base, head})
	default:
		return nil, ErrNoChangeSource
	}
}

// gitDiff runs a git diff variant rooted at storeRoot and normalizes its
// repo-root-relative output to store-root-relative paths.
func gitDiff(storeRoot string, args []string) ([]string, error) {
	gitRoot, err := gitTopLevel(storeRoot)
	if err != nil {
		return nil, ErrNoChangeSource
	}
	out, err := gitexec.Runner{Dir: storeRoot}.Output(args...)
	if err != nil {
		return nil, err // a *gitexec.Error, which names the command
	}
	absStore, err := realAbs(storeRoot)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	// git prints paths relative to the repository root.
	return normalize(absStore, gitRoot, paths), nil
}

func gitTopLevel(storeRoot string) (string, error) {
	out, err := gitexec.Runner{Dir: storeRoot}.Output("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// realAbs returns the absolute, symlink-resolved form of path. git's
// --show-toplevel reports a symlink-resolved path (e.g. /private/var/... on
// macOS), so the store root must be resolved the same way or filepath.Rel would
// treat every changed file as outside the store.
func realAbs(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

// normalize converts paths (each relative to base, or absolute) into
// store-root-relative slash paths, dropping any that escape the store root, then
// sorts and de-duplicates.
func normalize(absStore, base string, paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(base, p)
		}
		rel, err := filepath.Rel(absStore, abs)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if rel == ".." || strings.HasPrefix(rel, "../") {
			continue // outside the store root
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
	}
	sort.Strings(out)
	return out
}
