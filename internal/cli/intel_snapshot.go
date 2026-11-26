package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// snapshotResult is what `pyra intel snapshot export` and `import` report.
// Out is the directory written to, or read from.
type snapshotResult struct {
	Operation  string `json:"operation"`
	Out        string `json:"out"`
	Revision   string `json:"revision"`
	Repository string `json:"repository"`
	Segment    string `json:"segment"`
	Checksum   string `json:"checksum"`
}

var snapshotRoot = &cobra.Command{Use: "snapshot", Short: "Export and import commit-addressed index snapshots"}

// snapshotExportRun writes the index snapshot to --out (OKF-GRGF6NN9NVWE
// REQ-1001). Every refusal exits 2: nothing was exported. --out is an output
// the caller names, so the command runs under --read-only.
func snapshotExportRun(cmd *cobra.Command, _ []string) error {
	out, _ := cmd.Flags().GetString("out")
	if out == "" {
		return &ExitError{Code: 2, Err: errors.New("--out is required")}
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	r, err := openRepo(cmd)
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	statepath.AllowOutput(abs)
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	m, err := r.ExportSnapshot(ctx, abs)
	if err != nil {
		return &ExitError{Code: 2, Err: fmt.Errorf("snapshot export: %w", err)}
	}
	res := snapshotResult{Operation: "snapshot_export", Out: abs, Revision: m.Revision, Repository: m.Repository, Segment: m.Segments[0].Name, Checksum: m.Checksum}
	if jsonFlag(cmd) {
		emit(res, true)
	} else {
		_, _ = fmt.Fprintf(os.Stdout, "exported revision=%s out=%s\n", res.Revision, res.Out)
	}
	return nil
}

// snapshotImportRun verifies the snapshot in DIR and makes it this
// repository's index (OKF-GRGF6NN9NVWE REQ-1002, REQ-1003). Every refusal exits
// 2 with the state directory unchanged.
func snapshotImportRun(cmd *cobra.Command, args []string) error {
	abs, err := filepath.Abs(args[0])
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	r, err := openRepo(cmd)
	if err != nil {
		return &ExitError{Code: 2, Err: err}
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	m, err := r.ImportSnapshot(ctx, abs)
	if err != nil {
		return &ExitError{Code: 2, Err: fmt.Errorf("snapshot import: %w", err)}
	}
	res := snapshotResult{Operation: "snapshot_import", Out: abs, Revision: m.Revision, Repository: m.Repository, Segment: m.Segments[0].Name, Checksum: m.Checksum}
	if jsonFlag(cmd) {
		emit(res, true)
	} else {
		_, _ = fmt.Fprintf(os.Stdout, "imported revision=%s from=%s\n", res.Revision, res.Out)
	}
	return nil
}

func init() {
	imp := intelCommand("import DIR", "Verify a snapshot directory and make it this repository's index", snapshotImportRun)
	imp.Args = cobra.ExactArgs(1)
	snapshotRoot.AddCommand(imp)
	export := intelCommand("export", "Write the index snapshot and its manifest to an empty directory", snapshotExportRun)
	export.Flags().String("out", "", "Directory to write: absent or empty")
	snapshotRoot.AddCommand(export)
	intelligenceRoot.AddCommand(snapshotRoot)
}
