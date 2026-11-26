package changerisk

import (
	"fmt"
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// CodeInsufficientHistory is the advisory finding for a change scored against
// a repository whose history is incomplete (OKF-GRGF6NN9NVWE REQ-501, REQ-502).
const CodeInsufficientHistory = "risk-insufficient-history"

// Reasons a history is insufficient.
const (
	HistoryShallow = "shallow"
	HistoryPartial = "partial"
)

// HistoryStatus describes the history a change was ranked against (REQ-505).
type HistoryStatus struct {
	Source  string // "store", or "history_repo" with --history-repo
	Shallow bool
	Partial bool
	Sampled int // baseline commits scored
}

// Insufficient reports whether the history cannot support a ranking.
func (h HistoryStatus) Insufficient() bool { return h.Shallow || h.Partial }

// Reason is HistoryShallow, HistoryPartial, or "" when the history is whole.
func (h HistoryStatus) Reason() string {
	switch {
	case h.Shallow:
		return HistoryShallow
	case h.Partial:
		return HistoryPartial
	}
	return ""
}

// probeHistory reports whether the repository at root is a shallow clone, or a
// partial clone that may lack the objects a history read needs. Git marks a
// partial clone with remote.<name>.promisor, and older clones with
// extensions.partialClone; either is enough. A read that fails for lack of
// objects marks it partial later, even when neither is set.
func probeHistory(root, source string) HistoryStatus {
	h := HistoryStatus{Source: source}
	git := gitexec.Runner{Dir: root}
	if out, err := git.Output("rev-parse", "--is-shallow-repository"); err == nil {
		h.Shallow = strings.TrimSpace(string(out)) == "true"
	}
	if out, err := git.Output("config", "-z", "--get-regexp", `^remote\..+\.promisor$`); err == nil {
		for _, rec := range strings.Split(string(out), "\x00") {
			if _, value, ok := strings.Cut(rec, "\n"); ok && strings.EqualFold(strings.TrimSpace(value), "true") {
				h.Partial = true
			}
		}
	}
	if out, err := git.Output("config", "--get", "extensions.partialClone"); err == nil && strings.TrimSpace(string(out)) != "" {
		h.Partial = true
	}
	return h
}

// HistoryRepoError reports a --history-repo that does not contain a commit the
// change needs (REQ-504).
type HistoryRepoError struct {
	Repo   string
	Commit string // full ID
	Role   string // what the commit is to the change, such as "base"
}

func (e *HistoryRepoError) Error() string {
	return fmt.Sprintf("--history-repo %s does not contain commit %s, the %s of the change; update it or point --history-repo at a clone that has it", e.Repo, e.Commit, e.Role)
}

// historyRevisions resolves, in the store, the commits that the change's
// history reads start from, and checks that each one exists in the history
// repository. A revision name such as HEAD~1 would mean a different commit in
// another clone, so only full IDs cross between the two.
func historyRevisions(store, hist string, ch Change) (resolved Change, anchor string, err error) {
	sg := gitexec.Runner{Dir: store}
	id := func(ref string) (string, error) {
		out, err := sg.Output("rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("%w: %q does not name a commit in the store", ErrUnreadableChange, ref)
		}
		return strings.TrimSpace(string(out)), nil
	}
	resolved = ch
	type need struct{ commit, role string }
	var needs []need
	switch ch.Mode {
	case ModeCommit:
		if resolved.SHA, err = id(ch.SHA); err != nil {
			return Change{}, "", err
		}
		anchor = resolved.SHA
		needs = append(needs, need{anchor, "commit"})
	case ModeRange:
		if resolved.Base, err = id(ch.Base); err != nil {
			return Change{}, "", err
		}
		if resolved.Head, err = id(ch.Head); err != nil {
			return Change{}, "", err
		}
		// The history repository is usually the target branch's clone, which
		// does not hold the change's own commits, so the history reads start at
		// the base: the change is ranked against the history it was made on.
		anchor = resolved.Base
		needs = append(needs, need{resolved.Base, "base"})
	case ModeSince:
		if resolved.Ref, err = id(ch.Ref); err != nil {
			return Change{}, "", err
		}
		anchor = resolved.Ref
		needs = append(needs, need{anchor, "base"})
	default: // staged and explicit files: the change sits on the store's HEAD
		if anchor, err = id("HEAD"); err != nil {
			return Change{}, "", err
		}
		needs = append(needs, need{anchor, "base"})
	}
	hg := gitexec.Runner{Dir: hist}
	for _, n := range needs {
		if _, err := hg.Output("cat-file", "-e", n.commit+"^{commit}"); err != nil {
			return Change{}, "", &HistoryRepoError{Repo: hist, Commit: n.commit, Role: n.role}
		}
	}
	return resolved, anchor, nil
}

// label is the change's display reference, as Extract names it.
func (c Change) label() string {
	switch c.Mode {
	case ModeCommit:
		return c.SHA
	case ModeRange:
		return c.Base + ".." + c.Head
	case ModeSince:
		return "since " + c.Ref
	case ModeFiles:
		return "files"
	}
	return "staged"
}

func insufficientFinding(h HistoryStatus) Finding {
	why := "a shallow clone"
	if h.Partial && !h.Shallow {
		why = "a partial clone that lacks the objects its history needs, which Pyra does not fetch"
	}
	return Finding{
		Code:   CodeInsufficientHistory,
		Reason: h.Reason(),
		Message: fmt.Sprintf("change-risk history is incomplete (%s): the repository is %s, so the repo-relative ranking, co-change partners, and author experience are unavailable; pass --history-repo with a full clone",
			h.Reason(), why),
	}
}
