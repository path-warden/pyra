package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/healthsession"
	"github.com/chasedputnam/pyra/internal/refactor"
	"github.com/chasedputnam/pyra/internal/triage"
)

var healthCmd = &cobra.Command{
	Use:   "health [store]",
	Short: "Score files for code health (deterministic, offline)",
	Long: `Score every source file across three signals — defect risk,
maintainability, and performance — from deterministic biomarkers over code
structure, git history, the dependency graph, and Canon governance, then rank the
lowest-scoring files and roll up repo KPIs. The scoring kernel is an auditable,
Pyra-owned deterministic heuristic. No LLM, no network.

Performance findings are loop-scoped: io_in_loop, query_in_loop,
regex_compile_in_loop, string_concat_in_loop, and sequential_await_in_loop, found
directly in a loop body or through a call chain of up to three code-graph hops.
Each is labelled actionable, expected, or investigate, and grows_with_data,
bounded, or unknown, and carries an advisory remediation. Expected findings
(repeated file-system or process calls with no batch form, or chunked loops) are
not scored and are hidden unless --all is given.

--refactoring-targets lists ranked, structured plans (Extract Class, Extract
Helper, Split File, Break Cycle, Move Method) with their blast radius and effort.
Every finding shows a fingerprint; record a disposition with
` + "`pyra health triage <fingerprint> --status <status> --reason <text>`" + `.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHealth,
}

var healthTriageCmd = &cobra.Command{
	Use:   "triage <fingerprint>",
	Short: "Record a finding as false_positive, acknowledged, or resolved",
	Long: `Record a disposition for a code-health finding, by the fingerprint shown in
` + "`pyra health --json`" + ` or ` + "`pyra health --file <path>`" + `. false_positive hides the finding and stops
it deducting; acknowledged keeps it, labelled; resolved hides it until the file's
content changes, when it is reported as open again. State lives in
.pyra/intelligence/triage.json, never in Canon, and pyra gate never reads it.`,
	Args:          cobra.ExactArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runHealthTriage,
}

func init() {
	rootCmd.AddCommand(healthCmd)
	healthCmd.Flags().Bool("json", false, "Output as JSON")
	healthCmd.Flags().String("file", "", "Show findings for one file")
	healthCmd.Flags().String("coverage", "", "Coverage report (LCOV or Cobertura) to ingest")
	healthCmd.Flags().Int("limit", 15, "Max lowest-scoring files (or plans) to list")
	healthCmd.Flags().Bool("all", false, "Also show performance findings labelled expected")
	healthCmd.Flags().Bool("include-triaged", false, "Also show findings hidden by triage (false_positive, resolved), with their status and reason")
	healthCmd.Flags().Bool("refactoring-targets", false, "List ranked refactoring plans instead of files")

	healthCmd.AddCommand(healthTriageCmd)
	healthTriageCmd.Flags().String("store", ".", "Store root")
	healthTriageCmd.Flags().String("status", "", "false_positive, acknowledged, or resolved")
	healthTriageCmd.Flags().String("reason", "", "Why (required)")
}

func runHealth(cmd *cobra.Command, args []string) error {
	storeRoot := "."
	if len(args) == 1 {
		storeRoot = args[0]
	}
	jsonOut, _ := cmd.Flags().GetBool("json")
	fileArg, _ := cmd.Flags().GetString("file")
	covPath, _ := cmd.Flags().GetString("coverage")
	limit, _ := cmd.Flags().GetInt("limit")
	showAll, _ := cmd.Flags().GetBool("all")
	includeTriaged, _ := cmd.Flags().GetBool("include-triaged")
	targets, _ := cmd.Flags().GetBool("refactoring-targets")

	h, err := healthsession.New(storeRoot, healthsession.Options{Coverage: covPath})
	if err != nil {
		return err
	}
	defer h.Close()
	h.In.ShowExpected, h.In.IncludeTriaged = showAll, includeTriaged
	if h.Warning != "" {
		fmt.Fprintln(os.Stderr, "warning: "+h.Warning)
	}

	rep, err := h.Analyze()
	if err != nil {
		return err
	}
	if targets {
		return renderPlans(refactor.Plans(rep, h.RefactorInputs()), limit, jsonOut)
	}
	if fileArg != "" {
		return renderHealthFile(rep, fileArg, jsonOut)
	}
	if jsonOut {
		printJSON(rep)
		return nil
	}
	printHealthText(rep, limit)
	return nil
}

func renderPlans(plans []refactor.Plan, limit int, jsonOut bool) error {
	listing := healthsession.Limit(plans, limit)
	if jsonOut {
		printJSON(listing)
		return nil
	}
	fmt.Printf("pyra health --refactoring-targets (%d of %d plans)\n", len(listing.Plans), listing.Total)
	if len(listing.Plans) == 0 {
		color.Green("  no refactoring targets")
		return nil
	}
	for _, p := range listing.Plans {
		patch := "plan only"
		if p.PatchAvailable {
			patch = "patch available"
		}
		fmt.Printf("  %s  %-14s %s  rank %.4f · effort %d lines · %s\n", p.ID, p.Type, p.File, p.Rank, p.EffortLines, patch)
		fmt.Printf("      %s\n", p.Summary)
		if n := len(p.Blast.ExternalCallers); n > 0 {
			fmt.Printf("      blast radius: %d external caller(s), %d co-change partner(s)\n", n, len(p.Blast.CoChange))
		}
	}
	fmt.Println("  Plans are advisory. generate_refactoring_code{plan_id} returns a verified diff only for mechanical plans.")
	return nil
}

func printHealthText(rep codehealth.Report, limit int) {
	fmt.Println("pyra health")
	fmt.Printf("Files: %d · average health: %.2f · hotspot health: %.2f\n",
		rep.FileCount, rep.AverageHealth, rep.HotspotHealth)
	if rep.Worst != nil {
		fmt.Printf("Worst: %s (%.1f)\n", rep.Worst.Path, rep.Worst.Defect)
	}
	for _, d := range rep.Contradictions {
		color.Yellow("  [contradictory_decision] %s", d)
	}
	fmt.Println("Lowest-scoring files:")
	fmt.Printf("  %-44s %6s %6s %6s  %s\n", "file", "defect", "maint", "perf", "top marker")
	shown := 0
	for _, f := range rep.Files {
		if f.Defect >= 10.0 && f.Performance >= 10.0 {
			continue
		}
		if limit > 0 && shown >= limit {
			break
		}
		shown++
		line := fmt.Sprintf("  %-44s %6.1f %6.1f %6.1f  %s", trunc(f.Path, 44), f.Defect, f.Maintainability, f.Performance, f.TopMarker)
		if f.Defect < 5.0 {
			color.Red(line)
		} else {
			color.Yellow(line)
		}
	}
	if shown == 0 {
		color.Green("  all files healthy")
	}
	if rep.ExpectedHidden > 0 {
		fmt.Printf("  (%d expected performance finding(s) hidden; --all shows them)\n", rep.ExpectedHidden)
	}
	if rep.TriagedHidden > 0 {
		fmt.Printf("  (%d triaged finding(s) hidden; --include-triaged shows them)\n", rep.TriagedHidden)
	}
}

func renderHealthFile(rep codehealth.Report, path string, jsonOut bool) error {
	for _, f := range rep.Files {
		if f.Path != path {
			continue
		}
		if jsonOut {
			printJSON(f)
			return nil
		}
		fmt.Printf("%s\n  defect %.1f · maintainability %.1f · performance %.1f\n",
			f.Path, f.Defect, f.Maintainability, f.Performance)
		if f.Suggestion != "" {
			fmt.Printf("  suggestion: %s (%s)\n", f.Suggestion, f.TopMarker)
		}
		fmt.Println("  findings:")
		for _, fi := range f.Findings {
			fmt.Printf("    [%s] %s (impact %.2f) %s\n", fi.Severity, fi.Biomarker, fi.Impact, fi.Details)
			if fi.Actionability != "" {
				fmt.Printf("      %s · %s · %s\n", fi.Actionability, fi.Magnitude, fi.Remediation)
			}
			if fi.Triage != "" {
				fmt.Printf("      triage: %s (%s)\n", fi.Triage, fi.TriageReason)
			}
			if fi.Fingerprint != "" {
				fmt.Printf("      fingerprint: %s\n", fi.Fingerprint)
			}
		}
		if f.ExpectedHidden > 0 {
			fmt.Printf("  (%d expected performance finding(s) hidden; --all shows them)\n", f.ExpectedHidden)
		}
		if f.TriagedHidden > 0 {
			fmt.Printf("  (%d triaged finding(s) hidden; --include-triaged shows them)\n", f.TriagedHidden)
		}
		return nil
	}
	fmt.Printf("%s: not found (or has no definitions)\n", path)
	return nil
}

func runHealthTriage(cmd *cobra.Command, args []string) error {
	storeRoot, _ := cmd.Flags().GetString("store")
	rawStatus, _ := cmd.Flags().GetString("status")
	reason, _ := cmd.Flags().GetString("reason")
	status, err := triage.ParseStatus(rawStatus)
	if err != nil {
		printStatus("Error: " + err.Error())
		return err
	}
	h, err := healthsession.New(storeRoot, healthsession.Options{})
	if err != nil {
		printStatus("Error: " + err.Error())
		return err
	}
	defer h.Close()
	if h.Warning != "" {
		err := fmt.Errorf("%s", strings.TrimSuffix(h.Warning, "; triage is ignored for this run"))
		printStatus("Error: " + err.Error())
		return err
	}
	h.In.ShowExpected, h.In.IncludeTriaged = true, true
	rep, err := h.Analyze()
	if err != nil {
		printStatus("Error: " + err.Error())
		return err
	}
	e, err := triage.Record(h.Triage, storeRoot, rep, strings.TrimSpace(args[0]), status, reason, time.Now())
	if err != nil {
		printStatus("Error: " + err.Error())
		return err
	}
	color.Green("Recorded %s for %s (%s in %s)", e.Status, args[0], e.Marker, e.File)
	fmt.Printf("  %s\n", h.Triage.Path())
	return nil
}
