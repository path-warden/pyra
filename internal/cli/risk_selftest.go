package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/trusted"
)

// The files of a self-test fixture directory (design 3.13).
const (
	fixtureBundle = "repo.bundle"
	fixturePatch  = "change.patch"
	fixtureExpect = "expect.json"
)

var riskSelftestCmd = &cobra.Command{
	Use:   "selftest --fixtures DIR",
	Short: "Check that seeded changes fire, and do not fire, the change-risk directives they should",
	Long: `Run each fixture in DIR, one subdirectory per fixture holding repo.bundle (a
git bundle with a HEAD), change.patch, and expect.json ({"fire": [codes],
"absent": [codes]}). Pyra unpacks the bundle into a temporary repository,
applies the patch to the index and the working tree, assesses the staged
change as "pyra risk" does, and compares the directive codes that fired.

Exit status 0 means every fixture passed, and 1 that a "fire" code did not
fire or an "absent" code did. A code in neither list is reported but does not
fail a fixture. Status 2 means there is no report: a fixture is malformed,
its bundle cannot be unpacked, or its patch does not apply.`,
	Args:          noArgsExit2,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		err := runRiskSelftest(cmd)
		var exit *ExitError
		if err == nil || errors.As(err, &exit) && exit.Code == 1 {
			return err // the report says why
		}
		return requireUsageError(err)
	},
}

func init() {
	riskCmd.AddCommand(riskSelftestCmd)
	riskSelftestCmd.Flags().String("fixtures", "", "Directory with one subdirectory per fixture (required)")
	riskSelftestCmd.Flags().Bool("json", false, "Output the results as JSON")
	riskSelftestCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return requireUsageError(err) })
}

func runRiskSelftest(cmd *cobra.Command) error {
	dir, _ := cmd.Flags().GetString("fixtures")
	if dir == "" {
		return errors.New("--fixtures is required")
	}
	names, err := fixtureNames(dir)
	if err != nil {
		return fmt.Errorf("--fixtures: %w", err)
	}
	results := make([]changerisk.FixtureResult, 0, len(names))
	for _, name := range names {
		r, err := runFixture(name, filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("fixture %s: %w", name, err)
		}
		results = append(results, r)
	}
	rep := changerisk.NewSelftestReport(results)
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	} else {
		writeSelftestText(cmd.OutOrStdout(), rep)
	}
	if !rep.Pass {
		return &ExitError{Code: 1, Err: errors.New("a fixture failed")}
	}
	return nil
}

// fixtureNames lists the subdirectories of dir, sorted. Each must hold the
// three fixture files; other entries in dir are ignored.
func fixtureNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, f := range []string{fixtureBundle, fixturePatch, fixtureExpect} {
			if fi, err := os.Stat(filepath.Join(dir, e.Name(), f)); err != nil || !fi.Mode().IsRegular() {
				return nil, fmt.Errorf("fixture %s has no %s", e.Name(), f)
			}
		}
		names = append(names, e.Name())
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s holds no fixture directory", dir)
	}
	sort.Strings(names)
	return names, nil
}

// runFixture unpacks one fixture, applies its change, assesses it, and removes
// the temporary repository before it returns.
func runFixture(name, dir string) (changerisk.FixtureResult, error) {
	exp, err := changerisk.LoadExpectation(filepath.Join(dir, fixtureExpect))
	if err != nil {
		return changerisk.FixtureResult{}, err
	}
	tmp, err := statepath.MkdirTemp("", "pyra-selftest-")
	if err != nil {
		return changerisk.FixtureResult{}, err
	}
	defer func() { _ = statepath.RemoveAll(tmp) }()
	root, err := unpackFixture(tmp, dir)
	if err != nil {
		return changerisk.FixtureResult{}, err
	}
	rep, err := assessFixture(root)
	if err != nil {
		return changerisk.FixtureResult{}, err
	}
	return changerisk.Judge(name, exp, changerisk.FiredCodes(rep)), nil
}

// unpackFixture makes a repository under tmp from the fixture's bundle, checks
// out the bundle's HEAD, and applies the patch to the index and the working
// tree, so that the code graph, which reads the tree, sees the change. It
// uses `git bundle unbundle`, because hardened git refuses the file
// transport that `git clone` of a bundle needs.
func unpackFixture(tmp, dir string) (string, error) {
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}
	bundle, err := filepath.Abs(filepath.Join(dir, fixtureBundle))
	if err != nil {
		return "", err
	}
	patch, err := filepath.Abs(filepath.Join(dir, fixturePatch))
	if err != nil {
		return "", err
	}
	if _, err := (gitexec.Runner{Dir: tmp}).Output("init", "-q", "repo"); err != nil {
		return "", err
	}
	root := filepath.Join(tmp, "repo")
	git := gitexec.Runner{Dir: root}
	out, err := git.Output("bundle", "unbundle", bundle)
	if err != nil {
		return "", fmt.Errorf("%s: %w", fixtureBundle, err)
	}
	head, err := bundleHead(string(out))
	if err != nil {
		return "", fmt.Errorf("%s: %w", fixtureBundle, err)
	}
	for _, args := range [][]string{
		{"update-ref", "refs/heads/selftest", head},
		{"symbolic-ref", "HEAD", "refs/heads/selftest"},
		{"reset", "-q", "--hard"},
	} {
		if _, err := git.Output(args...); err != nil {
			return "", err
		}
	}
	if _, err := git.Output("apply", "--index", patch); err != nil {
		return "", fmt.Errorf("%s does not apply: %w", fixturePatch, err)
	}
	return root, nil
}

// bundleHead returns the commit the bundle's HEAD names, from the output of
// `git bundle unbundle`: one "<object> <ref>" line per ref.
func bundleHead(out string) (string, error) {
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, ref, ok := strings.Cut(line, " "); ok && ref == "HEAD" {
			return id, nil
		}
	}
	return "", errors.New("the bundle has no HEAD; create it with `git bundle create repo.bundle --all`")
}

// assessFixture assesses the staged change in root as `pyra risk` does, with
// the fixture repository's own configuration.
func assessFixture(root string) (changerisk.Report, error) {
	inputs, err := trusted.Resolve(root, trusted.Source{})
	if err != nil {
		return changerisk.Report{}, err
	}
	cfg := inputs.Config
	if bad := changerisk.ValidateTestMapping(cfg.ChangeRisk.TestMapping); len(bad) > 0 {
		return changerisk.Report{}, fmt.Errorf("%s: %s", changerisk.CodeInvalidTestMapping, bad[0].Message)
	}
	var st *store.Store
	if s, err := store.Load(root, cfg); err == nil {
		st = s
		defer func() { _ = st.Close() }()
	}
	ops := codeintel.NewOps(nil, root)
	return changerisk.Assess(root, root, changerisk.Change{Mode: changerisk.ModeStaged}, st, ops, changerisk.Options{TestMapping: cfg.ChangeRisk.TestMapping})
}

func writeSelftestText(w io.Writer, rep changerisk.SelftestReport) {
	_, _ = fmt.Fprintln(w, "pyra risk selftest")
	failed := 0
	for _, f := range rep.Fixtures {
		status := "ok  "
		if !f.Pass {
			status = "FAIL"
			failed++
		}
		fired := "none"
		if len(f.Fired) > 0 {
			fired = strings.Join(f.Fired, ", ")
		}
		_, _ = fmt.Fprintf(w, "%s %s: fired %s\n", status, f.Name, fired)
		if len(f.Missing) > 0 {
			_, _ = fmt.Fprintf(w, "     expected but did not fire: %s\n", strings.Join(f.Missing, ", "))
		}
		if len(f.Unexpected) > 0 {
			_, _ = fmt.Fprintf(w, "     fired but listed absent: %s\n", strings.Join(f.Unexpected, ", "))
		}
	}
	_, _ = fmt.Fprintf(w, "Fixtures: %d, failed: %d\n", len(rep.Fixtures), failed)
}
