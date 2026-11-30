package changerisk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/strictjson"
)

// Recorded outcomes of a commit, in the order replay reports them. Clean is
// the negative class; the others are what a directive should predict
// (OKF-GRGF6NN9NVWE REQ-1401, design 3.13).
const (
	OutcomeReverted   = "reverted"
	OutcomeFixedLater = "fixed_later"
	OutcomeRejected   = "rejected"
	OutcomeClean      = "clean"
)

// ReplayOutcomes lists the outcomes in report order.
var ReplayOutcomes = []string{OutcomeReverted, OutcomeFixedLater, OutcomeRejected, OutcomeClean}

// ReplayCodes are the directive codes replay tabulates, sorted: every code
// Assess emits as a directive. change-risk, which every report carries, is
// not one.
var ReplayCodes = []string{CodeGovernanceRisk, CodeInsufficientHistory, CodeMissingCoChg, CodeMissingTests, CodeWillBreak}

// maxOutcomesBytes bounds an outcomes file. A test lowers it.
var maxOutcomesBytes int64 = 16 << 20

// Outcomes is a validated outcomes file.
type Outcomes struct {
	Commits []OutcomeCommit `json:"commits"`
}

// OutcomeCommit is one commit and what became of it.
type OutcomeCommit struct {
	SHA     string `json:"sha"`
	Outcome string `json:"outcome"`
}

var outcomesShape = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
	"commits": {Kind: strictjson.Array, Elem: &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
		"sha":     {Kind: strictjson.String},
		"outcome": {Kind: strictjson.String},
	}, Required: []string{"sha", "outcome"}}},
}, Required: []string{"commits"}}

// fullCommitID is a full SHA-1 or SHA-256 object ID. A short ID or a branch
// could name another commit later, and replay must read the same commits
// every time (REQ-1403).
var fullCommitID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// ParseOutcomes validates an outcomes file strictly: exact keys, full commit
// IDs, each commit once, and outcomes from ReplayOutcomes.
func ParseOutcomes(data []byte) (Outcomes, error) {
	var o Outcomes
	if err := strictjson.Decode(data, outcomesShape, "outcomes", &o); err != nil {
		return Outcomes{}, err
	}
	seen := map[string]bool{}
	for i, c := range o.Commits {
		at := fmt.Sprintf("commits[%d]", i)
		if !fullCommitID.MatchString(c.SHA) {
			return Outcomes{}, fmt.Errorf("%s.sha %q is not a full commit ID (40 or 64 lowercase hex digits)", at, c.SHA)
		}
		if seen[c.SHA] {
			return Outcomes{}, fmt.Errorf("%s.sha %s is listed twice", at, c.SHA)
		}
		seen[c.SHA] = true
		if !knownOutcome(c.Outcome) {
			return Outcomes{}, fmt.Errorf("%s.outcome %q is not one of %s", at, c.Outcome, strings.Join(ReplayOutcomes, ", "))
		}
	}
	return o, nil
}

func knownOutcome(o string) bool {
	for _, k := range ReplayOutcomes {
		if o == k {
			return true
		}
	}
	return false
}

// LoadOutcomes reads and validates the outcomes file at file.
func LoadOutcomes(file string) (Outcomes, error) {
	fh, err := os.Open(file)
	if err != nil {
		return Outcomes{}, err
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxOutcomesBytes+1))
	if err != nil {
		return Outcomes{}, err
	}
	if int64(len(data)) > maxOutcomesBytes {
		return Outcomes{}, fmt.Errorf("%s: larger than %d bytes", file, maxOutcomesBytes)
	}
	o, err := ParseOutcomes(data)
	if err != nil {
		return Outcomes{}, fmt.Errorf("%s: %w", file, err)
	}
	return o, nil
}

// ErrReplayCommit reports a listed commit that replay cannot assess.
var ErrReplayCommit = errors.New("cannot replay commit")

// CheckReplayCommit refuses a sha that repo does not have as a commit, and a
// merge commit: git show reports no line counts for one, so it would score as
// an empty change. A root commit is accepted.
func CheckReplayCommit(repo, sha string) error {
	git := gitexec.Runner{Dir: repo}
	out, err := git.Output("rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil || strings.TrimSpace(string(out)) != sha {
		return fmt.Errorf("%w %s: not a commit in this repository", ErrReplayCommit, sha)
	}
	out, err = git.Output("rev-list", "--parents", "-n", "1", sha)
	if err != nil {
		return fmt.Errorf("%w %s: %v", ErrReplayCommit, sha, err)
	}
	if parents := len(strings.Fields(string(out))) - 1; parents > 1 {
		return fmt.Errorf("%w %s: it is a merge commit; list the commit that carried the change, such as the squash commit", ErrReplayCommit, sha)
	}
	return nil
}

// ReplayReport holds, for each directive code, how often it fired and did not
// fire on each outcome.
type ReplayReport struct {
	Commits  int            `json:"commits"`
	Outcomes []OutcomeTotal `json:"outcomes"`
	Codes    []CodeReplay   `json:"codes"`
}

// OutcomeTotal is the number of listed commits with one outcome.
type OutcomeTotal struct {
	Outcome string `json:"outcome"`
	Commits int    `json:"commits"`
}

// CodeReplay is one code's table. A positive is any outcome but clean.
// Precision and recall are nil when nothing fired, or when no commit was
// positive, respectively.
type CodeReplay struct {
	Code           string         `json:"code"`
	Outcomes       []OutcomeCount `json:"outcomes"`
	TruePositives  int            `json:"true_positives"`
	FalsePositives int            `json:"false_positives"`
	FalseNegatives int            `json:"false_negatives"`
	TrueNegatives  int            `json:"true_negatives"`
	Precision      *float64       `json:"precision"`
	Recall         *float64       `json:"recall"`
}

// OutcomeCount is how often a code fired and did not fire on one outcome.
type OutcomeCount struct {
	Outcome  string `json:"outcome"`
	Fired    int    `json:"fired"`
	NotFired int    `json:"not_fired"`
}

// ReplayEntry is one assessed commit: its outcome and the codes that fired.
type ReplayEntry struct {
	Outcome string
	Fired   map[string]bool
}

// FiredCodes returns the set of directive codes in rep.
func FiredCodes(rep Report) map[string]bool {
	fired := map[string]bool{}
	for _, d := range rep.Directives {
		fired[d.Code] = true
	}
	return fired
}

// Tabulate builds the replay tables for entries. The result depends only on
// the entries, not their order (REQ-1403).
func Tabulate(entries []ReplayEntry) ReplayReport {
	rep := ReplayReport{Commits: len(entries), Outcomes: []OutcomeTotal{}, Codes: []CodeReplay{}}
	for _, o := range ReplayOutcomes {
		n := 0
		for _, e := range entries {
			if e.Outcome == o {
				n++
			}
		}
		rep.Outcomes = append(rep.Outcomes, OutcomeTotal{Outcome: o, Commits: n})
	}
	for _, code := range ReplayCodes {
		c := CodeReplay{Code: code, Outcomes: []OutcomeCount{}}
		for _, o := range ReplayOutcomes {
			oc := OutcomeCount{Outcome: o}
			for _, e := range entries {
				if e.Outcome != o {
					continue
				}
				if e.Fired[code] {
					oc.Fired++
				} else {
					oc.NotFired++
				}
			}
			if o == OutcomeClean {
				c.FalsePositives += oc.Fired
				c.TrueNegatives += oc.NotFired
			} else {
				c.TruePositives += oc.Fired
				c.FalseNegatives += oc.NotFired
			}
			c.Outcomes = append(c.Outcomes, oc)
		}
		c.Precision = ratio(c.TruePositives, c.TruePositives+c.FalsePositives)
		c.Recall = ratio(c.TruePositives, c.TruePositives+c.FalseNegatives)
		rep.Codes = append(rep.Codes, c)
	}
	return rep
}

func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	r := float64(n) / float64(d)
	return &r
}

// Replay checks every listed commit, then assesses each with assess and
// tabulates the result. The first error ends the replay, so a report always
// covers every listed commit.
func Replay(repo string, o Outcomes, assess func(sha string) (Report, error)) (ReplayReport, error) {
	for _, c := range o.Commits {
		if err := CheckReplayCommit(repo, c.SHA); err != nil {
			return ReplayReport{}, err
		}
	}
	entries := make([]ReplayEntry, 0, len(o.Commits))
	for _, c := range o.Commits {
		rep, err := assess(c.SHA)
		if err != nil {
			return ReplayReport{}, fmt.Errorf("%s: %w", c.SHA, err)
		}
		entries = append(entries, ReplayEntry{Outcome: c.Outcome, Fired: FiredCodes(rep)})
	}
	return Tabulate(entries), nil
}

// ReplayOptions are the options replay assesses sha with: opts, with the
// co-change walk starting at sha's parent, so that history after the commit
// does not count. For a root commit the parent does not resolve, the walk
// fails, and no co-change partners are reported, as there is no earlier
// history.
func ReplayOptions(opts Options, sha string) Options {
	opts.CoChangeFrom = sha + "^"
	return opts
}
