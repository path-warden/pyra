package cli

import (
	"flag"
	"path/filepath"
	"testing"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// updateCompatGolden rewrites the compatibility goldens. Run it only when a
// task changes command output on purpose, and say why in the commit:
//
//	go test ./internal/cli -run TestCompatGolden -update-compat-golden
var updateCompatGolden = flag.Bool("update-compat-golden", false, "rewrite internal/cli/testdata/compat-golden")

// compatFixtures are the repositories with full history from internal/testkit.
var compatFixtures = []struct {
	name  string
	build func(testing.TB) string
}{
	{"go", testkit.CompatGoRepo},
	{"java-gradle", testkit.CompatJavaGradleRepo},
}

// compatCommands are the command lines whose standard output is pinned. ROOT is
// replaced with the fixture's root.
var compatCommands = []struct {
	golden string
	args   []string
}{
	{"gate.txt", []string{"gate", "ROOT"}},
	{"gate.json", []string{"gate", "ROOT", "--json"}},
	{"gate.sarif", []string{"gate", "ROOT", "--sarif"}},
	{"gate-diff-risk.json", []string{"gate", "ROOT", "--diff", "--risk", "--json"}},
	{"risk-staged.json", []string{"risk", "--store", "ROOT", "--json"}},
	{"risk-head.json", []string{"risk", "HEAD", "--store", "ROOT", "--json"}},
}

// TestCompatGolden pins the output of `pyra gate` and `pyra risk` on
// repositories with full history, byte for byte, so that the Sidekick
// integration work cannot change it unless a flag asks for new behavior
// (OKF-GRGF6NN9NVWE REQ-1601). Each command runs twice in one process, and both
// outputs must match: Go randomizes map iteration order on every run, so the
// second run checks that output does not depend on it (REQ-1604).
func TestCompatGolden(t *testing.T) {
	testkit.HermeticGit(t)
	noColor := color.NoColor
	color.NoColor = true // goldens hold plain text even when stdout is a terminal
	t.Cleanup(func() { color.NoColor = noColor })

	for _, fx := range compatFixtures {
		t.Run(fx.name, func(t *testing.T) {
			root := fx.build(t)
			requireNoBlocking(t, root)
			for _, c := range compatCommands {
				t.Run(c.golden, func(t *testing.T) {
					args := withRoot(c.args, root)
					first := runCompat(t, args)
					if second := runCompat(t, args); second != first {
						t.Fatalf("pyra %v is not deterministic:\n--- first\n%s\n--- second\n%s", args, first, second)
					}
					path := filepath.Join("testdata", "compat-golden", fx.name, c.golden)
					compareCompatGolden(t, path, testkit.RoundLongFloats(normalizeGateRoot(root, []byte(first))))
				})
			}
		})
	}
}

// requireNoBlocking stops the test before a command would call os.Exit(1),
// which `pyra gate` does on a blocking finding and which would end the whole
// test binary.
func requireNoBlocking(t *testing.T, root string) {
	t.Helper()
	res, _, err := computeGate(root, config.Default(), changegate.Source{Kind: changegate.SourceStaged}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed() {
		t.Fatalf("fixture %s has %d blocking findings; the compatibility fixtures must pass the gate: %+v", root, res.Blocking, res.Issues)
	}
}

func withRoot(args []string, root string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "ROOT" {
			a = root
		}
		out[i] = a
	}
	return out
}

// runCompat runs one command line in process and returns its standard output.
// Cobra keeps flag values between executions, so every flag of the commands
// under test is reset to its default, and marked unchanged, first.
func runCompat(t *testing.T, args []string) string {
	t.Helper()
	for _, cmd := range []*cobra.Command{gateCmd, riskCmd, rulesCmd} {
		resetFlags(t, cmd)
	}
	resetFlags(t, rootCmd) // persistent flags such as --read-only
	rootCmd.SetArgs(args)
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	if err != nil {
		t.Fatalf("pyra %v: %v\n%s", args, err, out)
	}
	return out
}

func resetFlags(t *testing.T, cmd *cobra.Command) {
	t.Helper()
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if err := f.Value.Set(f.DefValue); err != nil {
			t.Fatalf("reset --%s: %v", f.Name, err)
		}
		f.Changed = false
	})
}

func compareCompatGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	compareGoldenFile(t, path, got, *updateCompatGolden, "-update-compat-golden")
}
