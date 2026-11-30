package changerisk

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/store"
)

// Defaults for assessment.
const (
	DefaultBaseline = 200 // recent commits sampled for the repo-relative rank
	DefaultWindow   = 500 // git-history window for churn / co-change
)

// Options tunes an assessment. Zero values fall back to the defaults.
type Options struct {
	Baseline int      // recent commits for ranking
	Window   int      // history window for the gitint substrate
	Exts     []string // restrict counted files to these suffixes
	// HistoryRepo, when set, is a clone whose history the baseline, the
	// co-change partners, and author experience are read from, while the
	// change itself is still read from the store (OKF-GRGF6NN9NVWE REQ-503).
	HistoryRepo string
	// TestMapping holds the configured source-to-test conventions
	// (change_risk.test_mapping). A rule that fails validation is not applied.
	TestMapping []config.TestMapping
	// Facts, from --analyzer-facts, adds an external analyzer's symbols and
	// edges to the code graph that risk-will-break and the co-change
	// suppression read (OKF-GRGF6NN9NVWE REQ-1202). Nil adds nothing.
	Facts *AnalyzerFacts
	// CoChangeFrom, when set, is the revision the co-change walk starts at
	// instead of HEAD, so that `pyra risk replay` judges a past commit
	// without the history after it (OKF-GRGF6NN9NVWE REQ-1401). It is
	// ignored with HistoryRepo, whose walk starts at the change's own
	// revision.
	CoChangeFrom string
}

func (o Options) withDefaults() Options {
	if o.Baseline <= 0 {
		o.Baseline = DefaultBaseline
	}
	if o.Window <= 0 {
		o.Window = DefaultWindow
	}
	return o
}

// Report is the assembled change-risk result.
type Report struct {
	Score       float64        `json:"score"`       // raw 0–10 (secondary, corpus-anchored)
	Probability float64        `json:"probability"` //
	Priority    string         `json:"priority"`    // repo-relative tercile; "" when unavailable
	Percentile  float64        `json:"percentile"`  // repo-relative percentile
	RankKnown   bool           `json:"rank_known"`  // false when too few commits to rank
	Drivers     []RiskDriver   `json:"drivers"`
	Directives  []Finding      `json:"directives"`
	Features    ChangeFeatures `json:"features"`
	Ref         string         `json:"ref"`
	// History describes the history the change was ranked against. It is not
	// in `pyra risk --json`, whose output must not change; the evidence
	// document reports it (REQ-505).
	History HistoryStatus `json:"-"`
}

// Assess scores a change and assembles its report. It is deterministic and
// offline. When repo is not a git repository it degrades to diff-only metrics
// (no ranking, no co-change), rather than failing.
//
// When the history is incomplete, a shallow clone or a partial clone that lacks
// the objects history reads need, it skips the ranking and the co-change
// partners, scores author experience as unknown for a shallow clone, and
// reports risk-insufficient-history. When the change itself cannot be read, it
// returns ErrUnreadableChange instead of scoring an empty change. With
// Options.HistoryRepo, a commit the history repository lacks is a
// *HistoryRepoError.
func Assess(repo, storeRoot string, ch Change, st *store.Store, ops *codeintel.Ops, cfg Options) (Report, error) {
	opts := cfg.withDefaults()

	hist, source, histCh, walkFrom := repo, "store", ch, opts.CoChangeFrom
	anchor, exclude := ch.Anchor()
	if opts.HistoryRepo != "" {
		resolved, from, err := historyRevisions(repo, opts.HistoryRepo, ch)
		if err != nil {
			return Report{}, err
		}
		hist, source, histCh, anchor, walkFrom = opts.HistoryRepo, "history_repo", resolved, from, from
		if ch.Mode == ModeCommit {
			exclude = resolved.SHA
		}
	}
	features, changed, err := histCh.extract(repo, hist, opts.Exts, true)
	if err != nil {
		return Report{}, err
	}
	features.Ref = ch.label()
	status := probeHistory(hist, source)
	if status.Shallow {
		features.Exp = nil // a truncated history undercounts the author's commits
	}
	raw := ScoreChange(features)

	rep := Report{
		Score:       raw.Score,
		Probability: raw.Probability,
		Drivers:     raw.Drivers,
		Features:    features,
		Ref:         features.Ref,
	}

	// Repo-relative ranking, using exp-unknown scores on both sides (like-with-
	// like). Skipped entirely when there is no git history to sample.
	var baseline []float64
	if !status.Insufficient() {
		var berr error
		baseline, berr = baselineScores(hist, anchor, opts.Baseline, opts.Exts, exclude)
		if gitexec.IsMissingObjects(berr) {
			status.Partial = true
		}
		status.Sampled = len(baseline)
	}
	if len(baseline) > 0 {
		norm := NewNormalizer(baseline)
		rankless := features
		rankless.Exp = nil // rank without author tenure, matching the baseline
		rankScore := ScoreChange(rankless).Score
		rep.Percentile = norm.Percentile(rankScore)
		rep.RankKnown = norm.Available()
		if rep.RankKnown {
			rep.Priority = norm.Priority(rankScore)
		}
	}

	// Directives over the change set.
	changeSet := make(map[string]bool, len(changed))
	for _, f := range changed {
		changeSet[f] = true
	}
	var directives []Finding
	rules, _ := compileRules(opts.TestMapping)
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(repo, filepath.FromSlash(rel)))
		return err == nil
	}
	directives = append(directives, missingTestsDirectives(changed, changeSet, rules, exists)...)

	graph := buildCodeGraph(ops, storeRoot).withFacts(opts.Facts)
	directives = append(directives, willBreakDirectives(graph, changed, changeSet)...)

	if !status.Insufficient() {
		h, herr := gitint.NewAt(hist, opts.Window, walkFrom)
		switch {
		case herr == nil:
			directives = append(directives, missingCoChangeDirectives(h, graph, changed, changeSet)...)
		case gitexec.IsMissingObjects(herr):
			status.Partial = true
		}
	}
	directives = append(directives, governanceDirectives(st, ops, changed)...)
	if status.Insufficient() {
		rep.Percentile, rep.RankKnown, rep.Priority = 0, false, ""
		directives = append(directives, insufficientFinding(status))
	}
	rep.History = status

	sortFindings(directives)
	rep.Directives = directives
	return rep, nil
}

// MarshalReport renders a report exactly as `pyra risk --json` prints it. Every
// face that returns a change-risk report uses it so their outputs cannot diverge.
func MarshalReport(r Report) ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// HeadlineText renders the repo-relative headline (priority + percentile) with
// the raw score kept as a clearly-secondary number.
func (r Report) HeadlineText() string {
	if r.RankKnown {
		return fmt.Sprintf("%s (%.0fth pct of this repo) — raw %.1f/10 (uncalibrated)",
			r.Priority, r.Percentile, r.Score)
	}
	if r.History.Insufficient() {
		return fmt.Sprintf("ranking unavailable (incomplete history: %s) — raw %.1f/10 (uncalibrated)", r.History.Reason(), r.Score)
	}
	return fmt.Sprintf("ranking unavailable (too few commits) — raw %.1f/10 (uncalibrated)", r.Score)
}

// TopDriversText renders the drivers sorted by absolute contribution (strongest
// first) as human-readable lines, with the signed push and the standing label.
func (r Report) TopDriversText() []string {
	ds := append([]RiskDriver(nil), r.Drivers...)
	sort.SliceStable(ds, func(i, j int) bool {
		return math.Abs(ds[i].Contribution) > math.Abs(ds[j].Contribution)
	})
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		if !d.Known {
			out = append(out, fmt.Sprintf("%s: unknown (no push)", d.Feature))
			continue
		}
		out = append(out, fmt.Sprintf("%s (%+.2f) — %s", d.Feature, d.Contribution, d.Label))
	}
	return out
}

// Issues maps the report to gate findings: one repo-level `change-risk` headline
// plus one finding per directive (Path = changed file), all severity warning.
// Deterministic order.
func (r Report) Issues() []model.Issue {
	out := make([]model.Issue, 0, len(r.Directives)+1)
	out = append(out, model.Issue{
		Severity: model.SeverityWarning,
		Code:     CodeRisk,
		Message:  r.HeadlineText(),
	})
	for _, d := range r.Directives {
		out = append(out, model.Issue{
			Severity: model.SeverityWarning,
			Code:     d.Code,
			Message:  d.Message,
			Path:     d.File,
			Facts: &model.Facts{
				File: d.File, ExpectedTest: d.ExpectedTest, Reason: d.Reason, Artifact: d.Artifact,
				Partners: d.Partners, Dependents: d.Dependents, Count: d.Count,
			},
		})
	}
	return out
}

func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].File != fs[j].File {
			return fs[i].File < fs[j].File
		}
		if fs[i].Code != fs[j].Code {
			return fs[i].Code < fs[j].Code
		}
		return fs[i].Message < fs[j].Message
	})
}
