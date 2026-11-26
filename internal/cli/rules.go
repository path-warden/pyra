package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/rulecatalog"
)

var rulesCmd = &cobra.Command{
	Use:   "rules",
	Short: "List every rule code Pyra can emit",
	Long: `List every rule code a Pyra command can put on a finding, with its default
severity, the release that introduced it, the components that emit it, and
whether it is deterministic. A consumer that records codes can hold them to this
closed set, and compare the catalog version to notice codes it does not know.`,
	Args: cobra.NoArgs,
	RunE: runRules,
}

func init() {
	rootCmd.AddCommand(rulesCmd)
	rulesCmd.Flags().Bool("json", false, "Output the catalog as JSON")
}

func runRules(cmd *cobra.Command, _ []string) error {
	jsonOut, _ := cmd.Flags().GetBool("json")
	all := rulecatalog.All()
	if jsonOut {
		data, err := json.MarshalIndent(struct {
			Version string             `json:"version"`
			Rules   []rulecatalog.Rule `json:"rules"`
		}{rulecatalog.Version, all}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("pyra rules (catalog version %s, %d rules)\n", rulecatalog.Version, len(all))
	width := 0
	for _, r := range all {
		width = max(width, len(r.Code))
	}
	for _, r := range all {
		fmt.Printf("  %-*s  %-7s  since %-6s  %s\n", width, r.Code, r.DefaultSeverity, r.Since, strings.Join(r.Components, ", "))
	}
	return nil
}
