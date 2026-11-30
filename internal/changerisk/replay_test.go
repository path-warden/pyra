package changerisk

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

var (
	replayA = strings.Repeat("a", 40)
	replayB = strings.Repeat("b", 64)
)

func TestParseOutcomes(t *testing.T) {
	o, err := ParseOutcomes([]byte(`{"commits": [{"sha": "` + replayA + `", "outcome": "reverted"}, {"sha": "` + replayB + `", "outcome": "clean"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []OutcomeCommit{{replayA, OutcomeReverted}, {replayB, OutcomeClean}}; !reflect.DeepEqual(o.Commits, want) {
		t.Errorf("commits = %+v", o.Commits)
	}
	if o, err := ParseOutcomes([]byte(`{"commits": []}`)); err != nil || len(o.Commits) != 0 {
		t.Errorf("an empty list: %+v, %v", o, err)
	}
}

// TestParseOutcomesRefusesInvalid (REQ-1403): only full commit IDs, each once,
// with a known outcome, in an exact shape.
func TestParseOutcomesRefusesInvalid(t *testing.T) {
	one := func(sha, outcome string) string {
		return `{"commits": [{"sha": "` + sha + `", "outcome": "` + outcome + `"}]}`
	}
	for _, c := range []struct{ name, doc, want string }{
		{"unknown field", `{"commits": [], "schema": "x"}`, `unknown field "schema"`},
		{"unknown commit field", `{"commits": [{"sha": "` + replayA + `", "outcome": "clean", "note": "x"}]}`, `outcomes.commits[0]: unknown field "note"`},
		{"missing commits", `{}`, `missing field "commits"`},
		{"missing outcome", `{"commits": [{"sha": "` + replayA + `"}]}`, `missing field "outcome"`},
		{"repeated key", `{"commits": [], "commits": []}`, `appears twice`},
		{"short sha", one(replayA[:12], "clean"), "not a full commit ID"},
		{"branch", one("main", "clean"), "not a full commit ID"},
		{"uppercase sha", one(strings.ToUpper(replayA), "clean"), "not a full commit ID"},
		{"unknown outcome", one(replayA, "broken"), `outcome "broken" is not one of reverted, fixed_later, rejected, clean`},
		{"listed twice", `{"commits": [{"sha": "` + replayA + `", "outcome": "clean"}, {"sha": "` + replayA + `", "outcome": "reverted"}]}`, "listed twice"},
		{"trailing data", `{"commits": []} []`, "data after the document"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseOutcomes([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one containing %q", err, c.want)
			}
		})
	}
}

func TestLoadOutcomes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "outcomes.json")
	if err := os.WriteFile(p, []byte(`{"commits": [{"sha": "x", "outcome": "clean"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOutcomes(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want one naming %s", err, p)
	}
	old := maxOutcomesBytes
	t.Cleanup(func() { maxOutcomesBytes = old })
	maxOutcomesBytes = 8
	if _, err := LoadOutcomes(p); err == nil || !strings.Contains(err.Error(), "larger than 8 bytes") {
		t.Errorf("err = %v, want the size bound", err)
	}
}

// TestTabulate (REQ-1401): fired and not fired per outcome, with clean as the
// negative class; precision and recall; nil when undefined; and every code
// listed, fired or not.
func TestTabulate(t *testing.T) {
	fired := func(codes ...string) map[string]bool {
		m := map[string]bool{}
		for _, c := range codes {
			m[c] = true
		}
		return m
	}
	entries := []ReplayEntry{
		{OutcomeReverted, fired(CodeMissingTests, CodeWillBreak)},
		{OutcomeFixedLater, fired(CodeMissingTests)},
		{OutcomeRejected, fired()},
		{OutcomeClean, fired(CodeMissingTests)},
		{OutcomeClean, fired()},
		{OutcomeClean, fired()},
	}
	rep := Tabulate(entries)
	if rep.Commits != 6 || !reflect.DeepEqual(rep.Outcomes, []OutcomeTotal{{OutcomeReverted, 1}, {OutcomeFixedLater, 1}, {OutcomeRejected, 1}, {OutcomeClean, 3}}) {
		t.Errorf("totals = %d, %+v", rep.Commits, rep.Outcomes)
	}
	var codes []string
	byCode := map[string]CodeReplay{}
	for _, c := range rep.Codes {
		codes = append(codes, c.Code)
		byCode[c.Code] = c
	}
	if !reflect.DeepEqual(codes, ReplayCodes) {
		t.Errorf("codes = %v, want every directive code %v", codes, ReplayCodes)
	}

	mt := byCode[CodeMissingTests]
	if want := []OutcomeCount{{OutcomeReverted, 1, 0}, {OutcomeFixedLater, 1, 0}, {OutcomeRejected, 0, 1}, {OutcomeClean, 1, 2}}; !reflect.DeepEqual(mt.Outcomes, want) {
		t.Errorf("missing-tests table = %+v", mt.Outcomes)
	}
	if mt.TruePositives != 2 || mt.FalsePositives != 1 || mt.FalseNegatives != 1 || mt.TrueNegatives != 2 {
		t.Errorf("missing-tests confusion = %+v", mt)
	}
	if mt.Precision == nil || *mt.Precision != 2.0/3 || mt.Recall == nil || *mt.Recall != 2.0/3 {
		t.Errorf("missing-tests precision %v recall %v, want 2/3 and 2/3", mt.Precision, mt.Recall)
	}
	wb := byCode[CodeWillBreak]
	if wb.Precision == nil || *wb.Precision != 1 || wb.Recall == nil || *wb.Recall != 1.0/3 {
		t.Errorf("will-break precision %v recall %v, want 1 and 1/3", wb.Precision, wb.Recall)
	}
	if g := byCode[CodeGovernanceRisk]; g.Precision != nil || g.Recall == nil || *g.Recall != 0 {
		t.Errorf("a code that never fired: precision %v (want nil), recall %v (want 0)", g.Precision, g.Recall)
	}

	clean := Tabulate([]ReplayEntry{{OutcomeClean, fired(CodeMissingTests)}})
	for _, c := range clean.Codes {
		if c.Code == CodeMissingTests && (c.Recall != nil || c.Precision == nil || *c.Precision != 0) {
			t.Errorf("only clean commits: precision %v (want 0), recall %v (want nil)", c.Precision, c.Recall)
		}
	}

	// The order of the commits does not change the tables (REQ-1403).
	reversed := append([]ReplayEntry(nil), entries...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	if !reflect.DeepEqual(Tabulate(reversed), rep) {
		t.Error("the tables depend on the order of the commits")
	}
}

// TestCheckReplayCommit: a commit replay cannot assess is refused before any
// assessment; a root commit is accepted.
func TestCheckReplayCommit(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	root := r.Commit("root", map[string]string{"a.go": "package a\n"})
	main := r.Commit("main", map[string]string{"a.go": "package a // 1\n"})
	r.Git("checkout", "-q", "-b", "side", root)
	r.Commit("side", map[string]string{"b.go": "package a\n"})
	r.Git("checkout", "-q", "main")
	r.Git("merge", "-q", "--no-edit", "--no-ff", "side")
	merge := r.Git("rev-parse", "HEAD")

	for _, sha := range []string{root, main} {
		if err := CheckReplayCommit(r.Root, sha); err != nil {
			t.Errorf("%s: %v", sha, err)
		}
	}
	for _, c := range []struct{ sha, want string }{
		{merge, "merge commit"},
		{strings.Repeat("d", 40), "not a commit in this repository"},
		{r.Git("rev-parse", "HEAD^{tree}"), "not a commit"},
	} {
		if err := CheckReplayCommit(r.Root, c.sha); !errors.Is(err, ErrReplayCommit) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want ErrReplayCommit with %q", c.sha, err, c.want)
		}
	}

	assessed := 0
	o := Outcomes{Commits: []OutcomeCommit{{main, OutcomeClean}, {merge, OutcomeClean}}}
	if _, err := Replay(r.Root, o, func(string) (Report, error) { assessed++; return Report{}, nil }); err == nil || assessed != 0 {
		t.Errorf("a merge commit in the list: err = %v after %d assessments, want an error before any", err, assessed)
	}
	boom := errors.New("boom")
	if _, err := Replay(r.Root, Outcomes{Commits: []OutcomeCommit{{main, OutcomeClean}}}, func(string) (Report, error) { return Report{}, boom }); !errors.Is(err, boom) || !strings.Contains(err.Error(), main) {
		t.Errorf("an assessment error: %v, want it with the commit", err)
	}
}

// TestReplayDoesNotSeeLaterHistory (design 3.13, decision A1): a commit is
// judged with the co-change history before it. Here a.go and b.go change
// together only after the replayed commit, so replay reports no missing
// partner, while `pyra risk <sha>`, which walks from HEAD, does.
func TestReplayDoesNotSeeLaterHistory(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"a.txt": "1\n", "b.txt": "1\n"})
	replayed := r.Commit("a alone", map[string]string{"a.txt": "2\n"})
	for i := 3; i < 6; i++ {
		n := string(rune('0' + i))
		r.Commit("a and b", map[string]string{"a.txt": n + "\n", "b.txt": n + "\n"})
	}
	ops := codeintel.NewOps(nil, r.Root)
	ch := Change{Mode: ModeCommit, SHA: replayed}
	fires := func(opts Options) bool {
		t.Helper()
		rep, err := Assess(r.Root, r.Root, ch, nil, ops, opts)
		if err != nil {
			t.Fatal(err)
		}
		return FiredCodes(rep)[CodeMissingCoChg]
	}
	if !fires(Options{}) {
		t.Fatal("control: walking from HEAD should find b.txt as a partner of a.txt")
	}
	if fires(ReplayOptions(Options{}, replayed)) {
		t.Error("replay counted co-changes made after the commit")
	}
	if got := ReplayOptions(Options{Baseline: 7}, replayed); got.CoChangeFrom != replayed+"^" || got.Baseline != 7 {
		t.Errorf("ReplayOptions = %+v", got)
	}
}
