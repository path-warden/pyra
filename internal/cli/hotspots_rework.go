package cli

import (
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/gitint"
)

// runReworkReport is `pyra hotspots --by module --author PATTERN
// --rework-days N` (OKF-GRGF6NN9NVWE REQ-1501, design 3.14, decision G). The
// three flags go together; any misuse exits with status 2.
func runReworkReport(cmd *cobra.Command, root string, window int, jsonOut bool) error {
	by, _ := cmd.Flags().GetString("by")
	author, _ := cmd.Flags().GetString("author")
	days, _ := cmd.Flags().GetInt("rework-days")
	switch {
	case !cmd.Flags().Changed("by"):
		return &ExitError{Code: 2, Err: errors.New("--author and --rework-days need --by module")}
	case by != "module":
		return &ExitError{Code: 2, Err: fmt.Errorf("--by must be \"module\", not %q", by)}
	case author == "":
		return &ExitError{Code: 2, Err: errors.New("--by module needs --author")}
	case days < 1:
		return &ExitError{Code: 2, Err: fmt.Errorf("--by module needs --rework-days of 1 or more, not %d", days)}
	}
	re, err := regexp.Compile(author)
	if err != nil {
		return &ExitError{Code: 2, Err: fmt.Errorf("--author: %w", err)}
	}
	rep, err := gitint.ReworkByModule(root, window, re, days)
	if err != nil {
		return gitUnavailable(jsonOut) // as pyra hotspots reports a directory without history
	}
	if jsonOut {
		printJSON(rep)
		return nil
	}
	writeReworkText(cmd.OutOrStdout(), rep)
	return nil
}

func writeReworkText(w io.Writer, rep gitint.ReworkReport) {
	_, _ = fmt.Fprintf(w, "pyra hotspots by module (author %q, rework within %d days)\n", rep.Author, rep.ReworkDays)
	if len(rep.Modules) == 0 {
		_, _ = fmt.Fprintln(w, "No commits by a matching author in the window.")
	} else {
		_, _ = fmt.Fprintf(w, "%-32s %8s %8s %8s\n", "module", "commits", "reverted", "reworked")
		for _, m := range rep.Modules {
			_, _ = fmt.Fprintf(w, "%-32s %8d %8d %8d\n", trunc(m.Module, 32), m.Commits, m.Reverted, m.Reworked)
		}
		_, _ = fmt.Fprintf(w, "%-32s %8d %8d %8d\n", "total (each commit once)", rep.Total.Commits, rep.Total.Reverted, rep.Total.Reworked)
	}
	if rep.Capped {
		_, _ = fmt.Fprintf(w, "History: the last %d commits (raise --window to read more)\n", rep.Window)
	}
}
