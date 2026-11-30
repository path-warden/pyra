package cli

import (
	"fmt"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/trusted"
)

var riskCmd = &cobra.Command{
	Use:   "risk [commit | base..head]",
	Short: "Score a change for defect risk (deterministic, offline)",
	Long: `Score a change for defect risk from the shape of its diff (Kamei
just-in-time metrics), ranked against this repository's own recent commits, with
PR directives (missing tests, absent co-change partners, structural dependents,
and governed Canon). No argument scores the staged diff; a single sha scores that
commit; "base..head" scores the range as one change.

The headline is repo-relative (Below typical / Typical / Elevated + percentile);
the raw 0–10 score is a secondary, uncalibrated ordering number.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runRisk,
}

func init() {
	rootCmd.AddCommand(riskCmd)
	riskCmd.Flags().String("store", ".", "Store root (for governance directives)")
	riskCmd.Flags().Int("baseline", changerisk.DefaultBaseline, "Recent commits sampled for the repo-relative ranking")
	riskCmd.Flags().String("ext", "", "Restrict counted files to these comma-separated suffixes (e.g. .go,.py)")
	riskCmd.Flags().Bool("json", false, "Output the report as JSON")
	riskCmd.Flags().String("history-repo", "", "Read the baseline, co-change partners, and author experience from this full clone instead of the store")
	riskCmd.Flags().String("config", "", "Read the configuration from this file and ignore the store's .okf/config.yaml")
	riskCmd.Flags().String("analyzer-facts", "", "Merge the symbols and edges of this pyra.analyzer-facts/v1 document into the code graph that risk-will-break reads")
}

func runRisk(cmd *cobra.Command, args []string) error {
	storeRoot, _ := cmd.Flags().GetString("store")
	baseline, _ := cmd.Flags().GetInt("baseline")
	extStr, _ := cmd.Flags().GetString("ext")
	jsonOut, _ := cmd.Flags().GetBool("json")

	ch := changerisk.Change{Mode: changerisk.ModeStaged}
	if len(args) == 1 {
		if base, head, ok := strings.Cut(args[0], ".."); ok {
			ch = changerisk.Change{Mode: changerisk.ModeRange, Base: base, Head: head}
		} else {
			ch = changerisk.Change{Mode: changerisk.ModeCommit, SHA: args[0]}
		}
	}

	configFile, _ := cmd.Flags().GetString("config")
	inputs, err := trusted.Resolve(storeRoot, trusted.Source{ConfigFile: configFile})
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	cfg := inputs.Config
	if bad := changerisk.ValidateTestMapping(cfg.ChangeRisk.TestMapping); len(bad) > 0 {
		msgs := make([]string, len(bad))
		for i, iss := range bad {
			msgs[i] = iss.Message
		}
		return &ExitError{Code: 2, Err: fmt.Errorf("%s: %s", changerisk.CodeInvalidTestMapping, strings.Join(msgs, "; "))}
	}
	facts, err := loadAnalyzerFacts(cmd)
	if err != nil {
		return err
	}
	// Load the store best-effort: risk works without Canon (governance simply
	// yields nothing).
	var st *store.Store
	if s, err := store.Load(storeRoot, cfg); err == nil {
		st = s
		defer func() { _ = st.Close() }()
	}
	ops := codeintel.NewOps(nil, storeRoot)

	historyRepo, _ := cmd.Flags().GetString("history-repo")
	rep, err := changerisk.Assess(storeRoot, storeRoot, ch, st, ops, changerisk.Options{
		Baseline:    baseline,
		Exts:        splitList(extStr),
		HistoryRepo: historyRepo,
		TestMapping: cfg.ChangeRisk.TestMapping,
		Facts:       facts,
	})
	if cannotEvaluate(err) {
		return &ExitError{Code: 2, Err: err}
	}
	if err != nil {
		return err
	}

	if jsonOut {
		data, err := changerisk.MarshalReport(rep)
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	printRiskText(rep)
	return nil
}

func printRiskText(rep changerisk.Report) {
	fmt.Printf("pyra risk (%s)\n", rep.Ref)
	switch rep.Priority {
	case changerisk.PriorityElevated:
		color.Red("Review priority: %s", rep.HeadlineText())
	case changerisk.PriorityTypical:
		color.Yellow("Review priority: %s", rep.HeadlineText())
	default:
		fmt.Printf("Review priority: %s\n", rep.HeadlineText())
	}

	fmt.Println("Drivers:")
	for _, d := range rep.TopDriversText() {
		fmt.Printf("  %s\n", d)
	}

	if len(rep.Directives) == 0 {
		fmt.Println("Directives: none")
		return
	}
	fmt.Println("Directives:")
	for _, d := range rep.Directives {
		color.Yellow("  [%s] %s", d.Code, d.Message)
	}
}
