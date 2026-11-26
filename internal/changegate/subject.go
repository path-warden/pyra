package changegate

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// Subject names the change a gate run judged (OKF-GRGF6NN9NVWE REQ-304).
type Subject struct {
	Kind string // "staged", "range", "since", "files", or "none"
	Base string // full commit ID: HEAD for staged, REF for since, BASE for a range
	Head string // full commit ID of a range's HEAD
	// DiffSHA256 is the SHA-256 of the canonical diff (CanonicalDiffArgs), or
	// "" for an explicit file list or no change source.
	DiffSHA256 string
}

// canonicalDiffOptions pin every diff setting that configuration could
// otherwise change, so that a consumer running the same command on the same
// repository gets the same bytes: binary content, full object names, no rename
// detection, no color, no external diff or textconv, the Myers algorithm with
// the indent heuristic, three lines of context, no merged hunks, fixed
// prefixes, and paths relative to the repository root.
var canonicalDiffOptions = []string{
	"--binary", "--full-index", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv",
	"--diff-algorithm=myers", "--indent-heuristic", "-U3", "--inter-hunk-context=0",
	"--src-prefix=a/", "--dst-prefix=b/", "--no-relative",
}

// canonicalDiffConfig is passed as -c, because quoting of unusual paths has no
// command-line option.
var canonicalDiffConfig = []string{"core.quotePath=true"}

// CanonicalDiffArgs returns the git command whose output's SHA-256 is a
// Subject's DiffSHA256, from `git` on: run it in the repository with system and
// global configuration disabled (GIT_CONFIG_NOSYSTEM=1, GIT_CONFIG_GLOBAL set
// to the null device). revs are BASE and HEAD for a range, REF for since, and
// none for staged.
func CanonicalDiffArgs(kind string, revs ...string) []string {
	args := []string{}
	for _, kv := range canonicalDiffConfig {
		args = append(args, "-c", kv)
	}
	args = append(args, "diff")
	if kind == "staged" {
		args = append(args, "--cached")
	}
	args = append(args, canonicalDiffOptions...)
	args = append(args, revs...)
	return append(args, "--")
}

// DescribeSubject resolves src to the commits it names and the digest of its
// canonical diff. It reports a source it cannot resolve as an error.
func DescribeSubject(storeRoot string, src Source, on bool) (Subject, error) {
	if !on {
		return Subject{Kind: "none"}, nil
	}
	git := gitexec.Runner{Dir: storeRoot}
	commit := func(ref string) string {
		out, err := git.Output("rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	var s Subject
	var revs []string
	switch src.Kind {
	case SourceExplicit:
		return Subject{Kind: "files"}, nil
	case SourceStaged:
		s = Subject{Kind: "staged", Base: commit("HEAD")}
	case SourceSince:
		s = Subject{Kind: "since", Base: commit(src.Ref)}
		revs = []string{s.Base}
	case SourceRange:
		base, head, err := verifyRange(storeRoot, src.Base, src.Head)
		if err != nil {
			return Subject{}, err
		}
		s = Subject{Kind: "range", Base: base, Head: head}
		revs = []string{base, head}
	default:
		return Subject{Kind: "none"}, nil
	}
	if s.Kind == "since" && s.Base == "" {
		return Subject{}, &RangeError{Value: src.Ref, Reason: "does not name a commit in this repository"}
	}
	args := CanonicalDiffArgs(s.Kind, revs...)
	out, err := gitexec.Runner{Dir: storeRoot, Config: canonicalDiffConfig}.Output(args[2*len(canonicalDiffConfig):]...) // the -c pairs travel in Config
	if err != nil {
		return Subject{}, err
	}
	sum := sha256.Sum256(out)
	s.DiffSHA256 = hex.EncodeToString(sum[:])
	return s, nil
}
