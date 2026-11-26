// Package cli implements the pyra command-line interface.
package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/statepath"
)

var version = "dev"

// SetVersion sets the version string for the CLI.
func SetVersion(v string) {
	version = v
}

var rootCmd = &cobra.Command{
	Use:   "pyra",
	Short: "Turn docs into agent memory with Open Knowledge Format and MCP",
	Long: `pyra converts documentation websites and local Markdown folders into
Open Knowledge Format (OKF) bundles. These bundles can be served via MCP
to AI agents like Claude, Codex, or Cursor.`,
}

func init() {
	rootCmd.Version = version
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	rootCmd.PersistentFlags().Bool("read-only", false,
		"Write no file except the outputs this command names, and temporary files it removes before it exits (also PYRA_READ_ONLY=1)")
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		on, _ := cmd.Flags().GetBool("read-only")
		statepath.SetReadOnly(on)
		return nil
	}
}

// ExitError carries the exit status that main should use for an error.
// A write refused in read-only mode exits with status 2: the command could not
// do what it was asked, which is distinct from status 1, a command that ran
// and reported a failure (OKF-GRGF6NN9NVWE REQ-703).
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }

func (e *ExitError) Unwrap() error { return e.Err }

// Execute runs the root command. In read-only mode it also fails a command
// that left a temporary file or directory behind (REQ-705).
func Execute() error {
	err := rootCmd.Execute()
	if statepath.ReadOnly() {
		if left := statepath.Leftovers(); len(left) > 0 {
			leak := fmt.Errorf("%w: temporary paths were not removed: %s", statepath.ErrReadOnly, strings.Join(left, ", "))
			fmt.Fprintln(os.Stderr, "Error:", leak)
			err = errors.Join(err, leak)
		}
	}
	if errors.Is(err, statepath.ErrReadOnly) {
		return &ExitError{Code: 2, Err: err}
	}
	return err
}
