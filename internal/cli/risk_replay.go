package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/trusted"
)

var riskReplayCmd = &cobra.Command{
	Use:   "replay --outcomes FILE",
	Short: "Measure each change-risk directive against recorded commit outcomes",
	Long: `Assess each commit an outcomes file lists, as "pyra risk <sha>" would with the
co-change history ending at the commit's parent, and print for each directive
code how often it fired and did not fire on each outcome (reverted,
fixed_later, rejected, clean), with precision and recall. clean is the
negative class.

The code graph, the expected test files, and Canon come from the current
working tree, not from each commit's tree.

Exit status 2 means there is no report: the file is invalid, or a listed
commit is missing from the repository or is a merge commit.`,
	Args:          noArgsExit2,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := runRiskReplay(cmd); err != nil {
			return requireUsageError(err) // no report: exit 2, with the reason on stderr
		}
		return nil
	},
}

func init() {
	riskCmd.AddCommand(riskReplayCmd)
	riskReplayCmd.Flags().String("outcomes", "", `The outcomes file: {"commits": [{"sha": "<full commit ID>", "outcome": "reverted|fixed_later|rejected|clean"}]} (required)`)
	riskReplayCmd.Flags().String("store", ".", "Repository and store root")
	riskReplayCmd.Flags().Bool("json", false, "Output the tables as JSON")
	riskReplayCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return requireUsageError(err) })
}

func runRiskReplay(cmd *cobra.Command) error {
	file, _ := cmd.Flags().GetString("outcomes")
	if file == "" {
		return errors.New("--outcomes is required")
	}
	outcomes, err := changerisk.LoadOutcomes(file)
	if err != nil {
		return fmt.Errorf("--outcomes: %w", err)
	}
	storeRoot, _ := cmd.Flags().GetString("store")
	inputs, err := trusted.Resolve(storeRoot, trusted.Source{})
	if err != nil {
		return err
	}
	cfg := inputs.Config
	if bad := changerisk.ValidateTestMapping(cfg.ChangeRisk.TestMapping); len(bad) > 0 {
		msgs := make([]string, len(bad))
		for i, iss := range bad {
			msgs[i] = iss.Message
		}
		return fmt.Errorf("%s: %s", changerisk.CodeInvalidTestMapping, strings.Join(msgs, "; "))
	}
	var st *store.Store
	if s, err := store.Load(storeRoot, cfg); err == nil { // best-effort, as pyra risk
		st = s
		defer func() { _ = st.Close() }()
	}
	ops := codeintel.NewOps(nil, storeRoot)
	opts := changerisk.Options{TestMapping: cfg.ChangeRisk.TestMapping}
	rep, err := changerisk.Replay(storeRoot, outcomes, func(sha string) (changerisk.Report, error) {
		ch := changerisk.Change{Mode: changerisk.ModeCommit, SHA: sha}
		return changerisk.Assess(storeRoot, storeRoot, ch, st, ops, changerisk.ReplayOptions(opts, sha))
	})
	if err != nil {
		return err
	}
	if json, _ := cmd.Flags().GetBool("json"); json {
		return writeReplayJSON(cmd.OutOrStdout(), rep)
	}
	writeReplayText(cmd.OutOrStdout(), rep)
	return nil
}

func writeReplayJSON(w io.Writer, rep changerisk.ReplayReport) error {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func writeReplayText(w io.Writer, rep changerisk.ReplayReport) {
	totals := make([]string, len(rep.Outcomes))
	for i, o := range rep.Outcomes {
		totals[i] = fmt.Sprintf("%s %d", o.Outcome, o.Commits)
	}
	_, _ = fmt.Fprintln(w, "pyra risk replay")
	_, _ = fmt.Fprintf(w, "Commits: %d (%s)\n", rep.Commits, strings.Join(totals, ", "))
	for _, c := range rep.Codes {
		_, _ = fmt.Fprintf(w, "\n%s\n", c.Code)
		_, _ = fmt.Fprintf(w, "  %-12s %6s %10s\n", "outcome", "fired", "not fired")
		for _, o := range c.Outcomes {
			_, _ = fmt.Fprintf(w, "  %-12s %6d %10d\n", o.Outcome, o.Fired, o.NotFired)
		}
		_, _ = fmt.Fprintf(w, "  precision %s, recall %s\n", ratioText(c.Precision), ratioText(c.Recall))
	}
}

func ratioText(r *float64) string {
	if r == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.2f", *r)
}
