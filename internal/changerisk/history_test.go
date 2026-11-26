package changerisk

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// historySource builds a repository with 25 commits, where a.go and b.go always
// change together, so a full history ranks a change and reports b.go as a
// missing co-change partner of a.go.
func historySource(t *testing.T) *testkit.GitRepo {
	t.Helper()
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	for i := 1; i <= 25; i++ {
		v := strconv.Itoa(i)
		if i%3 == 0 {
			r.Commit("pair "+v, map[string]string{"a.go": "package a // " + v + "\n", "b.go": "package a // b " + v + "\n"})
		} else {
			r.Commit("other "+v, map[string]string{"c.go": "package a // c " + v + "\n"})
		}
	}
	return r
}

func stageA(r *testkit.GitRepo) {
	r.Stage(map[string]string{"a.go": "package a // staged change\n"})
}

func assess(t *testing.T, root string, ch Change, opts Options) (Report, error) {
	t.Helper()
	return Assess(root, root, ch, nil, codeintel.NewOps(nil, root), opts)
}

func codes(rep Report) []string {
	var out []string
	for _, d := range rep.Directives {
		out = append(out, d.Code)
	}
	return out
}

func TestFullHistoryIsSufficient(t *testing.T) {
	clone := historySource(t).Clone(t)
	stageA(clone)
	rep, err := assess(t, clone.Root, Change{Mode: ModeStaged}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.RankKnown || rep.History.Insufficient() || rep.History.Source != "store" || rep.History.Sampled < MinBaseline {
		t.Fatalf("control: a full clone must rank the change: rank=%v history=%+v", rep.RankKnown, rep.History)
	}
	if !slices.Contains(codes(rep), CodeMissingCoChg) || slices.Contains(codes(rep), CodeInsufficientHistory) {
		t.Fatalf("control: directives = %v, want a co-change finding and no history finding", codes(rep))
	}
}

// TestShallowCloneReportsInsufficientHistory (REQ-501).
func TestShallowCloneReportsInsufficientHistory(t *testing.T) {
	for _, depth := range []string{"--depth=1", "--depth=10"} {
		t.Run(depth, func(t *testing.T) {
			clone := historySource(t).Clone(t, depth)
			stageA(clone)
			rep, err := assess(t, clone.Root, Change{Mode: ModeStaged}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if rep.RankKnown || !rep.History.Shallow || rep.History.Reason() != HistoryShallow {
				t.Fatalf("rank=%v history=%+v, want an unranked shallow history", rep.RankKnown, rep.History)
			}
			if got := codes(rep); !slices.Contains(got, CodeInsufficientHistory) || slices.Contains(got, CodeMissingCoChg) {
				t.Fatalf("directives = %v, want %s and no co-change finding", got, CodeInsufficientHistory)
			}
			for _, iss := range rep.Issues() {
				if iss.Code == CodeInsufficientHistory && (iss.Facts == nil || iss.Facts.Reason != HistoryShallow) {
					t.Errorf("facts = %+v, want reason %q", iss.Facts, HistoryShallow)
				}
			}
			if !strings.Contains(rep.HeadlineText(), "incomplete history: shallow") {
				t.Errorf("headline %q must say why the ranking is missing", rep.HeadlineText())
			}
			commit, err := assess(t, clone.Root, Change{Mode: ModeCommit, SHA: "HEAD"}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if commit.Features.Exp != nil {
				t.Errorf("author experience from a truncated history must be unknown, got %d", *commit.Features.Exp)
			}
		})
	}
}

// TestPartialCloneReportsInsufficientHistoryWithoutFetching (REQ-502).
func TestPartialCloneReportsInsufficientHistoryWithoutFetching(t *testing.T) {
	src := historySource(t)
	for _, marker := range []string{"kept", "removed"} {
		t.Run("promisor marker "+marker, func(t *testing.T) {
			clone := src.Clone(t, "--filter=blob:none")
			if marker == "removed" {
				// Without the marker, only a failed read can reveal the gap.
				clone.Git("config", "--unset", "remote.origin.promisor")
				clone.Git("config", "--unset", "remote.origin.partialclonefilter")
			}
			stageA(clone)
			before := clone.ObjectCount()
			rep, err := assess(t, clone.Root, Change{Mode: ModeStaged}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if rep.RankKnown || !rep.History.Partial || rep.History.Reason() != HistoryPartial {
				t.Fatalf("rank=%v history=%+v, want an unranked partial history", rep.RankKnown, rep.History)
			}
			if !slices.Contains(codes(rep), CodeInsufficientHistory) {
				t.Fatalf("directives = %v, want %s", codes(rep), CodeInsufficientHistory)
			}
			if after := clone.ObjectCount(); after != before {
				t.Fatalf("objects went from %d to %d: Pyra fetched from the promisor remote", before, after)
			}
		})
	}
}

// TestUnreadableChangeIsAnErrorNotAnEmptyScore: in a blobless clone the
// parent's blobs are missing, so a commit's own diff cannot be measured.
// Before this change Pyra scored it as an empty change.
func TestUnreadableChangeIsAnErrorNotAnEmptyScore(t *testing.T) {
	clone := historySource(t).Clone(t, "--filter=blob:none")
	before := clone.ObjectCount()
	_, err := assess(t, clone.Root, Change{Mode: ModeCommit, SHA: "HEAD"}, Options{})
	if !errors.Is(err, ErrUnreadableChange) {
		t.Fatalf("err = %v, want ErrUnreadableChange", err)
	}
	// The promisor remote is reachable, so this read would fill the gap if git
	// were allowed to fetch (REQ-203, REQ-502).
	if after := clone.ObjectCount(); after != before {
		t.Fatalf("objects went from %d to %d: Pyra fetched from the promisor remote", before, after)
	}
}

// TestHistoryRepoRanksAShallowStore (REQ-503).
func TestHistoryRepoRanksAShallowStore(t *testing.T) {
	src := historySource(t)
	full := src.Clone(t)
	for _, depth := range []string{"--depth=1", "--filter=blob:none"} {
		t.Run(depth, func(t *testing.T) {
			store := src.Clone(t, depth)
			stageA(store)
			rep, err := assess(t, store.Root, Change{Mode: ModeStaged}, Options{HistoryRepo: full.Root})
			if err != nil {
				t.Fatal(err)
			}
			if !rep.RankKnown || rep.History.Insufficient() || rep.History.Source != "history_repo" {
				t.Fatalf("rank=%v history=%+v, want a ranking from the history repository", rep.RankKnown, rep.History)
			}
			if got := codes(rep); !slices.Contains(got, CodeMissingCoChg) || slices.Contains(got, CodeInsufficientHistory) {
				t.Fatalf("directives = %v, want co-change partners from the history repository", got)
			}
			if rep.Features.LA != 1 || rep.Features.NF != 1 {
				t.Fatalf("features = %+v, want the store's staged change", rep.Features)
			}
		})
	}
}

// TestHistoryRepoRangeUsesCommitIDs: a range named relative to HEAD resolves in
// the store, so a history repository whose HEAD is elsewhere still reads the
// same commits. The history repository needs only the base: the change's own
// commits are usually not in it.
func TestHistoryRepoRangeUsesCommitIDs(t *testing.T) {
	src := historySource(t)
	hist := src.Clone(t)
	hist.Commit("history moved on", map[string]string{"c.go": "package a // later\n"})
	store := src.Clone(t)
	store.Commit("the change, which the history repository lacks", map[string]string{"a.go": "package a // change\n"})
	rep, err := assess(t, store.Root, Change{Mode: ModeRange, Base: "HEAD~1", Head: "HEAD"}, Options{HistoryRepo: hist.Root})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Ref != "HEAD~1..HEAD" {
		t.Errorf("ref = %q, want the range as the caller named it", rep.Ref)
	}
	if !rep.RankKnown {
		t.Errorf("history = %+v, want a ranking", rep.History)
	}
}

// TestHistoryRepoWithoutTheBaseIsRefused (REQ-504).
func TestHistoryRepoWithoutTheBaseIsRefused(t *testing.T) {
	store := historySource(t).Clone(t, "--depth=1")
	stageA(store)
	other := testkit.NewGitRepo(t)
	other.Commit("unrelated", map[string]string{"x": "x\n"})
	_, err := assess(t, store.Root, Change{Mode: ModeStaged}, Options{HistoryRepo: other.Root})
	var he *HistoryRepoError
	if !errors.As(err, &he) {
		t.Fatalf("err = %v, want a *HistoryRepoError", err)
	}
	if head := store.Git("rev-parse", "HEAD"); he.Commit != head || !strings.Contains(err.Error(), head) {
		t.Fatalf("error %q must name the missing commit %s", err, head)
	}
}
