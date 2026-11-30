package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/canon/gate"
	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/sarif"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/trusted"
)

var gateCmd = &cobra.Command{
	Use:   "gate [store]",
	Short: "Run the Canon authority gate (validate + relationships + policy)",
	Long: `Run the unified Canon gate over a store: validate every artifact, check
relationship integrity, and classify findings as blocking or advisory per the
store's enforcement policy. Exits non-zero if any blocking finding exists.

Change-aware mode (--diff / --changed / --since) additionally reports which
Accepted Canon artifacts govern each changed file, so a change that touches
governed code is surfaced (and, per enforcement policy, can block). These
findings are advisory by default; set them blocking via the enforcement policy
rule codes "canon-governed-change" and "governed-symbol-unresolved".

--risk additionally scores the change for defect risk (repo-relative ranking +
directives: missing_tests, missing_cochanges, will_break, governance_risk) and
merges those findings into the same result and exit code. Rule codes:
"change-risk", "risk-missing-tests", "risk-missing-cochanges", "risk-will-break",
"risk-governance". See "pyra risk" for the standalone report.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runGate,
}

func init() {
	rootCmd.AddCommand(gateCmd)
	gateCmd.Flags().Bool("json", false, "Output result as JSON")
	gateCmd.Flags().Bool("sarif", false, "Output result as SARIF 2.1.0")
	gateCmd.Flags().Bool("diff", false, "Change-aware: evaluate the git staged diff against Canon")
	gateCmd.Flags().String("changed", "", "Change-aware: evaluate this comma-separated file list (bypasses git)")
	gateCmd.Flags().String("since", "", "Change-aware: evaluate files changed since this git ref")
	gateCmd.Flags().String("range", "", "Change-aware: evaluate the change between two commits, BASE..HEAD, ignoring the working tree and the index")
	gateCmd.Flags().Bool("risk", false, "Also score the change for defect risk (implies change-aware; staged by default)")
	gateCmd.Flags().Bool("recursive", false, "Also gate nested sub-module stores (directories with their own .okf/config.yaml)")
	gateCmd.Flags().String("config", "", "Read the configuration from this file and ignore the store's .okf/config.yaml")
	gateCmd.Flags().String("plan", "", "Change-aware: report each changed file that this approved plan artifact does not name (implies the staged diff when no change source is given)")
	gateCmd.Flags().String("grounding", "", "Report requirements no line ties to code that exists: \"plan\" for the --plan artifact's requirements (the default with --plan), \"all\" for every Accepted requirement")
	gateCmd.Flags().String("plan-sha256", "", "With --plan, require the plan's bytes to have this SHA-256, the version that was approved")
	gateCmd.Flags().String("evidence", "", "Also write a pyra.evidence/v1 document to this file: the inputs, the subject, and the result with typed facts")
	gateCmd.Flags().String("evaluation-time", "", "With --evidence, record this RFC 3339 time verbatim instead of omitting the evaluation time")
	gateCmd.Flags().String("history-repo", "", "With --risk, read the baseline, co-change partners, and author experience from this full clone instead of the store")
	gateCmd.Flags().String("canon-ref", "", "Read Canon, and the configuration unless --config is given, from the git objects of this commit instead of the working tree")
	gateCmd.Flags().String("analyzer-facts", "", analyzerFactsUsage)
}

const analyzerFactsUsage = "Merge the symbols and edges of this pyra.analyzer-facts/v1 document into the code graph that risk-will-break reads (with --risk), and leave the files it describes out of the evidence's coverage.unparsed (with --evidence)"

// loadAnalyzerFacts reads --analyzer-facts. A document that does not validate
// is refused with exit status 2, before anything is computed, so none of it
// is merged (OKF-GRGF6NN9NVWE REQ-1203).
func loadAnalyzerFacts(cmd *cobra.Command) (*changerisk.AnalyzerFacts, error) {
	file, _ := cmd.Flags().GetString("analyzer-facts")
	if file == "" {
		return nil, nil
	}
	facts, err := changerisk.LoadAnalyzerFacts(file)
	if err != nil {
		return nil, &ExitError{Code: 2, Err: fmt.Errorf("--analyzer-facts: %w", err)}
	}
	return facts, nil
}

// changeSource builds a changegate.Source from the flags, and reports whether
// change-aware mode is enabled at all. An explicit list wins over --since, which
// wins over --diff (staged). --range names exactly one change, so it cannot be
// combined with any of them.
func changeSource(cmd *cobra.Command) (changegate.Source, bool, error) {
	diff, _ := cmd.Flags().GetBool("diff")
	changed, _ := cmd.Flags().GetString("changed")
	since, _ := cmd.Flags().GetString("since")
	if cmd.Flags().Changed("range") {
		if diff || since != "" || cmd.Flags().Changed("changed") {
			return changegate.Source{}, false, errors.New("--range cannot be combined with --diff, --since, or --changed")
		}
		arg, _ := cmd.Flags().GetString("range")
		base, head, err := changegate.ParseRange(arg)
		if err != nil {
			return changegate.Source{}, false, err
		}
		return changegate.Source{Kind: changegate.SourceRange, Base: base, Head: head}, true, nil
	}
	src, on := legacyChangeSource(cmd, diff, changed, since)
	return src, on, nil
}

func legacyChangeSource(cmd *cobra.Command, diff bool, changed, since string) (changegate.Source, bool) {
	switch {
	case cmd.Flags().Changed("changed"):
		return changegate.Source{Kind: changegate.SourceExplicit, Files: splitList(changed)}, true
	case since != "":
		return changegate.Source{Kind: changegate.SourceSince, Ref: since}, true
	case diff:
		return changegate.Source{Kind: changegate.SourceStaged}, true
	default:
		return changegate.Source{}, false
	}
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func runGate(cmd *cobra.Command, args []string) error {
	storeRoot := "."
	if len(args) == 1 {
		storeRoot = args[0]
	}
	jsonOut, _ := cmd.Flags().GetBool("json")
	sarifOut, _ := cmd.Flags().GetBool("sarif")
	recursive, _ := cmd.Flags().GetBool("recursive")
	configFile, _ := cmd.Flags().GetString("config")
	canonRef, _ := cmd.Flags().GetString("canon-ref")

	if recursive && (configFile != "" || canonRef != "") {
		// A sub-store's configuration is read from the working tree, which the
		// trusted inputs exist to avoid (OKF-GRGF6NN9NVWE REQ-106).
		return &ExitError{Code: 2, Err: errors.New("--recursive cannot be combined with --config or --canon-ref")}
	}
	if f, _ := cmd.Flags().GetString("analyzer-facts"); f != "" {
		// Sub-stores are gated without the facts, so refuse rather than apply
		// them to part of the run.
		if recursive {
			return &ExitError{Code: 2, Err: errors.New("--analyzer-facts cannot be combined with --recursive")}
		}
		if r, _ := cmd.Flags().GetBool("risk"); !r {
			if ev, _ := cmd.Flags().GetString("evidence"); ev == "" {
				return &ExitError{Code: 2, Err: errors.New("--analyzer-facts needs --risk or --evidence")}
			}
		}
	}
	facts, err := loadAnalyzerFacts(cmd)
	if err != nil {
		return err
	}
	evidencePath, _ := cmd.Flags().GetString("evidence")
	evalTime, _ := cmd.Flags().GetString("evaluation-time")
	if err := checkEvidenceFlags(evidencePath, evalTime, recursive); err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	inputs, err := trusted.Resolve(storeRoot, trusted.Source{ConfigFile: configFile, CanonRef: canonRef})
	if err != nil {
		return &ExitError{Code: 2, Err: err} // never fall back to the working tree (REQ-105)
	}
	defer func() { _ = inputs.Cleanup() }()

	src, on, err := changeSource(cmd)
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	risk, _ := cmd.Flags().GetBool("risk")
	if risk && !on {
		// --risk with no explicit source defaults to the staged diff.
		src, on = changegate.Source{Kind: changegate.SourceStaged}, true
	}
	historyRepo, _ := cmd.Flags().GetString("history-repo")
	plan := changegate.PlanCheck{}
	plan.ID, _ = cmd.Flags().GetString("plan")
	plan.SHA256, _ = cmd.Flags().GetString("plan-sha256")
	if plan.SHA256 != "" && plan.ID == "" {
		return &ExitError{Code: 2, Err: errors.New("--plan-sha256 needs --plan")}
	}
	if plan.ID != "" && !on {
		// Plan scope judges a change; with no source, judge the staged one.
		src, on = changegate.Source{Kind: changegate.SourceStaged}, true
	}
	grounding, _ := cmd.Flags().GetString("grounding")
	switch {
	case grounding == "" && plan.ID != "":
		grounding = changegate.GroundingPlan // --plan checks the plan's requirements (REQ-901)
	case grounding == changegate.GroundingPlan && plan.ID == "":
		return &ExitError{Code: 2, Err: errors.New("--grounding plan needs --plan")}
	case grounding != "" && grounding != changegate.GroundingPlan && grounding != changegate.GroundingAll:
		return &ExitError{Code: 2, Err: fmt.Errorf("--grounding must be %q or %q, not %q", changegate.GroundingPlan, changegate.GroundingAll, grounding)}
	}
	run, err := computeGateRun(storeRoot, inputs, src, on, risk, changerisk.Options{HistoryRepo: historyRepo, Facts: facts}, gateChecks{Plan: plan, Grounding: grounding})
	if cannotEvaluate(err) {
		return &ExitError{Code: 2, Err: err} // could not evaluate, not a failed check
	}
	if err != nil {
		return err
	}
	res, changedCount := run.Result, run.Changed
	if evidencePath != "" {
		// Before rendering and before os.Exit, and while a materialized Canon
		// still exists for its digest.
		if err := writeEvidence(evidencePath, evalTime, storeRoot, inputs, src, on, risk, gateChecks{Plan: plan, Grounding: grounding}, run, facts); err != nil {
			return &ExitError{Code: 2, Err: fmt.Errorf("--evidence: %w", err)}
		}
	}

	if recursive {
		for _, sub := range discoverSubStores(storeRoot) {
			subCfg, err := config.Load(sub)
			if err != nil {
				return fmt.Errorf("sub-store %s: %w", sub, err)
			}
			subRes, _, err := computeGate(sub, subCfg, src, on, risk)
			if err != nil {
				return fmt.Errorf("sub-store %s: %w", sub, err)
			}
			res = res.Merge(subRes)
		}
	}

	switch {
	case sarifOut:
		doc := sarif.FromIssues("pyra", version, res.Issues)
		data, _ := json.MarshalIndent(doc, "", "  ")
		fmt.Println(string(data))
	case jsonOut:
		data, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(data))
	default:
		printGateText(res, changedCount)
	}

	if !res.Passed() {
		// os.Exit skips deferred calls, so remove the materialized Canon first.
		_ = inputs.Cleanup()
		os.Exit(1)
	}
	return nil
}

// computeGate runs the corpus gate and, when change-aware mode is on, folds the
// governance findings into a single merged result. changedCount is the number of
// changed files (-1 when the mode is off). This is the testable core of runGate,
// separated from rendering and os.Exit.
func computeGate(storeRoot string, cfg config.Config, src changegate.Source, on, risk bool) (gate.Result, int, error) {
	return computeGateWith(storeRoot, trusted.Resolved{Config: cfg, CanonRoot: storeRoot, CanonFrom: "worktree"}, src, on, risk, changerisk.Options{})
}

// cannotEvaluate reports an error that means Pyra could not evaluate the change
// as asked, which exits with status 2: a range that names no commits, a change
// the repository cannot read, or a history repository without its commits.
func cannotEvaluate(err error) bool {
	var rangeErr *changegate.RangeError
	var histErr *changerisk.HistoryRepoError
	return errors.As(err, &rangeErr) || errors.As(err, &histErr) || errors.Is(err, changerisk.ErrUnreadableChange)
}

// computeGateWith is computeGate with resolved inputs. Canon and the corpus
// checks come from inputs.CanonRoot, which is a temporary directory holding a
// trusted commit's Canon under --canon-ref. The change, its code, and the
// symbols Canon cites are read from storeRoot, so drift is measured against
// the change (OKF-GRGF6NN9NVWE REQ-107).
func computeGateWith(storeRoot string, inputs trusted.Resolved, src changegate.Source, on, risk bool, riskOpts changerisk.Options) (gate.Result, int, error) {
	run, err := computeGateRun(storeRoot, inputs, src, on, risk, riskOpts, gateChecks{})
	return run.Result, run.Changed, err
}

// gateRun is one gate evaluation: the result, the number of changed files (-1
// with no change source), and the change-risk report when --risk ran.
type gateRun struct {
	Result  gate.Result
	Changed int
	Files   []string // the changed files, store-relative; nil when no change source is given
	Risk    *changerisk.Report
}

// gateChecks are the requested checks beyond governance and change risk.
type gateChecks struct {
	Plan      changegate.PlanCheck
	Grounding string // "", changegate.GroundingPlan, or changegate.GroundingAll
}

func computeGateRun(storeRoot string, inputs trusted.Resolved, src changegate.Source, on, risk bool, riskOpts changerisk.Options, checks gateChecks) (gateRun, error) {
	none := gateRun{Changed: -1}
	cfg := inputs.Config
	res, err := gate.Run(inputs.CanonRoot, cfg)
	if err != nil {
		return none, err
	}
	if len(inputs.Unsafe) > 0 { // merging nothing would turn "issues": null into [] (REQ-1601)
		res = res.Merge(gate.ApplyPolicy(cfg, inputs.Unsafe))
	}
	// A malformed change_risk.test_mapping rule blocks the gate whether or not
	// --risk is given, because the configuration is wrong either way (REQ-603).
	if bad := changerisk.ValidateTestMapping(cfg.ChangeRisk.TestMapping); len(bad) > 0 {
		res = res.Merge(gate.ApplyPolicy(cfg, bad))
	}
	riskOpts.TestMapping = cfg.ChangeRisk.TestMapping
	if !on && checks.Grounding == "" {
		return gateRun{Result: res, Changed: -1}, nil
	}
	load := store.Load
	if inputs.Isolated {
		load = store.LoadIsolated
	}
	st, err := load(inputs.CanonRoot, cfg)
	if err != nil {
		return none, err
	}
	defer func() { _ = st.Close() }()
	ops := codeintel.NewOps(nil, storeRoot)

	run := gateRun{Changed: -1}
	if on {
		files, err := changegate.ChangedFiles(storeRoot, src)
		if err != nil {
			return none, err
		}
		run.Changed = len(files)
		run.Files = files
		res = res.Merge(gate.ApplyPolicy(cfg, changegate.Evaluate(st, ops, files)))
		if checks.Plan.ID != "" {
			res = res.Merge(gate.ApplyPolicy(cfg, changegate.EvaluatePlan(st, checks.Plan, files)))
		}
		if risk {
			rep, err := changerisk.Assess(storeRoot, storeRoot, riskChange(src), st, ops, riskOpts)
			if err != nil {
				return none, err
			}
			res = res.Merge(gate.ApplyPolicy(cfg, rep.Issues()))
			run.Risk = &rep
		}
	}
	if checks.Grounding != "" {
		if ungrounded := changegate.EvaluateGrounding(st, ops, storeRoot, checks.Grounding, checks.Plan.ID); len(ungrounded) > 0 {
			res = res.Merge(gate.ApplyPolicy(cfg, ungrounded))
		}
	}
	run.Result = res
	return run, nil
}

// riskChange maps the gate's change source to a changerisk.Change.
func riskChange(src changegate.Source) changerisk.Change {
	switch src.Kind {
	case changegate.SourceSince:
		return changerisk.Change{Mode: changerisk.ModeSince, Ref: src.Ref}
	case changegate.SourceExplicit:
		return changerisk.Change{Mode: changerisk.ModeFiles, Files: src.Files}
	case changegate.SourceRange:
		return changerisk.Change{Mode: changerisk.ModeRange, Base: src.Base, Head: src.Head}
	default:
		return changerisk.Change{Mode: changerisk.ModeStaged}
	}
}

func printGateText(res gate.Result, changedCount int) {
	fmt.Println("pyra gate")
	fmt.Printf("Artifacts: %d\n", res.ArtifactCount)
	if changedCount >= 0 {
		fmt.Printf("Changed files: %d\n", changedCount)
	}
	if res.Blocking > 0 {
		color.Red("Blocking: %d", res.Blocking)
	} else {
		fmt.Println("Blocking: 0")
	}
	if res.Advisory > 0 {
		color.Yellow("Advisory: %d", res.Advisory)
	} else {
		fmt.Println("Advisory: 0")
	}
	for _, iss := range res.Issues {
		loc := iss.Path
		if iss.Line > 0 {
			loc = fmt.Sprintf("%s:%d", iss.Path, iss.Line)
		}
		// Repo-level findings (e.g. the change-risk headline) carry no path.
		prefix := fmt.Sprintf("  [%s] %s: ", iss.Code, loc)
		if loc == "" {
			prefix = fmt.Sprintf("  [%s] ", iss.Code)
		}
		if iss.Severity == model.SeverityError {
			color.Red("%s%s", prefix, iss.Message)
		} else {
			color.Yellow("%s%s", prefix, iss.Message)
		}
	}
	if res.Passed() {
		color.Green("\nGate passed.")
	} else {
		color.Red("\nGate failed.")
	}
}

// discoverSubStores walks storeRoot for nested directories containing
// .okf/config.yaml (sub-module stores). The root itself is excluded.
func discoverSubStores(root string) []string {
	var subs []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable
		}
		if !d.IsDir() {
			return nil
		}
		// Skip hidden directories (e.g. .git, .kiro) to avoid false matches.
		if d.Name() != "." && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if path == root {
			return nil
		}
		if _, err := os.Stat(config.Path(path)); err == nil {
			subs = append(subs, path)
			return filepath.SkipDir // don't descend further into this sub-store
		}
		return nil
	})
	return subs
}
