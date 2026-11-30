package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

var updateSelftestFixtures = flag.Bool("update-selftest-fixtures", false, "rewrite testdata/selftest from the fixture sources")

const selftestFixtureDir = "testdata/selftest"

// selftestFixture is the source of one fixture in testdata/selftest: the
// commits of its repository, the change staged on top, and its expect.json
// (OKF-GRGF6NN9NVWE task 17.2).
type selftestFixture struct {
	name    string
	commits []map[string]string
	change  map[string]string
	expect  string
}

var selftestFixtures = []selftestFixture{
	{
		// store/a.go changes without store/a_test.go, which exists.
		name: "missing-test",
		commits: []map[string]string{{
			".gitignore":      ".pyra/\n",
			"store/a.go":      "package store\n\nfunc A() int { return 1 }\n",
			"store/a_test.go": "package store\n",
		}},
		change: map[string]string{"store/a.go": "package store\n\nfunc A() int { return 2 }\n"},
		expect: `{"fire": ["risk-missing-tests"], "absent": ["risk-missing-cochanges", "risk-will-break"]}` + "\n",
	},
	{
		// x.txt and y.txt changed together three times; the change edits x.txt alone.
		name: "missing-cochange",
		commits: []map[string]string{
			{".gitignore": ".pyra/\n", "x.txt": "0\n", "y.txt": "0\n"},
			{"x.txt": "1\n", "y.txt": "1\n"},
			{"x.txt": "2\n", "y.txt": "2\n"},
			{"x.txt": "3\n", "y.txt": "3\n"},
		},
		change: map[string]string{"x.txt": "4\n"},
		expect: `{"fire": ["risk-missing-cochanges"], "absent": ["risk-insufficient-history", "risk-missing-tests"]}` + "\n",
	},
	{
		// app/app.go calls lib.Helper; the change edits lib/lib.go alone.
		name: "broken-dependent",
		commits: []map[string]string{{
			".gitignore": ".pyra/\n",
			"go.mod":     "module example.com/m\n\ngo 1.22\n",
			"lib/lib.go": "package lib\n\nfunc Helper() int { return 1 }\n",
			"app/app.go": "package app\n\nimport \"example.com/m/lib\"\n\nfunc Run() int { return lib.Helper() }\n",
		}},
		change: map[string]string{"lib/lib.go": "package lib\n\nfunc Helper() int { return 2 }\n"},
		expect: `{"fire": ["risk-will-break"], "absent": ["risk-missing-cochanges"]}` + "\n",
	},
}

// buildSelftestFixture makes the fixture's repository and returns its HEAD,
// the staged change as a patch, and the path of a bundle of its history.
func buildSelftestFixture(t *testing.T, f selftestFixture) (head string, patch []byte, bundle string) {
	t.Helper()
	r := testkit.NewGitRepo(t)
	for i, files := range f.commits {
		head = r.Commit(f.name+" "+string(rune('a'+i)), files)
	}
	bundle = filepath.Join(t.TempDir(), "repo.bundle")
	r.Git("bundle", "create", bundle, "--all")
	r.Stage(f.change)
	patch = []byte(r.Git("diff", "--cached", "--binary", "--full-index", "--no-renames") + "\n")
	return head, patch, bundle
}

// TestSelftestFixturesAreCurrent: testdata/selftest holds what the sources
// above produce. Bundle bytes can differ between git versions, so a bundle is
// compared by the commit its HEAD names; the patch and expect.json are
// compared byte for byte. Run with -update-selftest-fixtures to rewrite them.
func TestSelftestFixturesAreCurrent(t *testing.T) {
	testkit.HermeticGit(t)
	for _, f := range selftestFixtures {
		t.Run(f.name, func(t *testing.T) {
			head, patch, bundle := buildSelftestFixture(t, f)
			dir := filepath.Join(selftestFixtureDir, f.name)
			if *updateSelftestFixtures {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(bundle)
				if err != nil {
					t.Fatal(err)
				}
				for name, body := range map[string][]byte{"repo.bundle": data, "change.patch": patch, "expect.json": []byte(f.expect)} {
					if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			for name, want := range map[string][]byte{"change.patch": patch, "expect.json": []byte(f.expect)} {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s/%s is stale (%v); run go test -run TestSelftestFixturesAreCurrent -update-selftest-fixtures", f.name, name, err)
				}
			}
			r := testkit.NewGitRepo(t)
			heads := r.Git("bundle", "list-heads", filepath.Join(mustAbs(t, dir), "repo.bundle"))
			if !strings.Contains(heads, head+" HEAD") {
				t.Errorf("%s/repo.bundle HEAD is not %s:\n%s", f.name, head, heads)
			}
		})
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// TestRiskSelftestThroughTheCLI (OKF-GRGF6NN9NVWE REQ-1402, REQ-1403): the
// shipped fixtures pass, the same inputs print the same bytes, a fixture whose
// expectation is wrong exits 1, a malformed fixture exits 2 with no report,
// and the run writes nothing outside its temporary directories, read-only
// mode included.
func TestRiskSelftestThroughTheCLI(t *testing.T) {
	testkit.HermeticGit(t)
	env := append(os.Environ(), "PYRA_STATE_DIR="+t.TempDir(), "PYRA_READ_ONLY=1")
	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(testBinaryPath, args...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stdout.String(), stderr.String()
	}
	before := treeDigest(t, selftestFixtureDir)

	code, text, errOut := run("risk", "selftest", "--fixtures", selftestFixtureDir)
	if code != 0 || errOut != "" || !strings.Contains(text, "Fixtures: 3, failed: 0") {
		t.Fatalf("shipped fixtures: exit %d, stderr %q\n%s", code, errOut, text)
	}
	for _, f := range selftestFixtures {
		if !strings.Contains(text, "ok   "+f.name+": fired ") {
			t.Errorf("fixture %s did not pass:\n%s", f.name, text)
		}
	}
	_, first, _ := run("risk", "selftest", "--fixtures", selftestFixtureDir, "--json")
	if _, second, _ := run("risk", "selftest", "--fixtures", selftestFixtureDir, "--json"); first != second || !strings.Contains(first, `"pass": true`) {
		t.Errorf("two runs differ, or did not pass (REQ-1403):\n%s\n%s", first, second)
	}
	if after := treeDigest(t, selftestFixtureDir); after != before {
		t.Error("selftest changed the fixtures")
	}

	// fixture copies missing-test's bundle and patch into parent/name, with
	// expect as its expect.json, then applies overrides: an empty body
	// removes the file.
	dir := t.TempDir()
	fixture := func(parent, name, expect string, overrides map[string]string) string {
		t.Helper()
		d := filepath.Join(dir, parent, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(selftestFixtureDir, "missing-test")
		files := map[string]string{"expect.json": expect}
		for _, f := range []string{"repo.bundle", "change.patch"} {
			data, err := os.ReadFile(filepath.Join(src, f))
			if err != nil {
				t.Fatal(err)
			}
			files[f] = string(data)
		}
		for f, body := range overrides {
			files[f] = body
		}
		for f, body := range files {
			if body == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(d, f), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(dir, parent)
	}

	wrong := fixture("wrong", "expects-break", `{"fire": ["risk-will-break"], "absent": ["risk-missing-tests"]}`, nil)
	fixture("wrong", "fine", `{"fire": ["risk-missing-tests"], "absent": []}`, nil)
	code, text, _ = run("risk", "selftest", "--fixtures", wrong)
	if code != 1 || !strings.Contains(text, "FAIL expects-break: fired risk-missing-tests") ||
		!strings.Contains(text, "expected but did not fire: risk-will-break") ||
		!strings.Contains(text, "fired but listed absent: risk-missing-tests") ||
		!strings.Contains(text, "ok   fine: fired risk-missing-tests") || !strings.Contains(text, "Fixtures: 2, failed: 1") {
		t.Errorf("a wrong fixture: exit %d\n%s", code, text)
	}

	const fine = `{"fire": ["risk-missing-tests"], "absent": []}`
	for _, c := range []struct {
		name, expect string
		overrides    map[string]string
		want         string
	}{
		{"bad-code", `{"fire": ["risk-will-brake"], "absent": []}`, nil, "not a change-risk directive code"},
		{"no-patch", fine, map[string]string{"change.patch": ""}, "has no change.patch"},
		{"bad-patch", fine, map[string]string{"change.patch": "diff --git a/nope.go b/nope.go\n--- a/nope.go\n+++ b/nope.go\n@@ -1 +1 @@\n-x\n+y\n"}, "change.patch does not apply"},
		{"bad-bundle", fine, map[string]string{"repo.bundle": "not a bundle\n"}, "repo.bundle"},
	} {
		d := fixture("broken-"+c.name, c.name, c.expect, c.overrides)
		code, out, errOut := run("risk", "selftest", "--fixtures", d)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2, no report, and %q", c.name, code, out, errOut, c.want)
		}
		if strings.Contains(errOut, "not removed") {
			t.Errorf("%s: the run left temporary paths:\n%s", c.name, errOut)
		}
	}
	empty := t.TempDir()
	for _, args := range [][]string{{"risk", "selftest"}, {"risk", "selftest", "--fixtures", empty}, {"risk", "selftest", "--fixtures", selftestFixtureDir, "extra"}, {"risk", "selftest", "--nope"}} {
		if code, out, _ := run(args...); code != 2 || out != "" {
			t.Errorf("%v: exit %d, stdout %q; want 2 and nothing", args, code, out)
		}
	}

	// The fixture repository's own configuration applies: its test mapping
	// pairs sail/src/x.sail with sail/test/x_test.sail.
	mapped := selftestFixture{
		name: "mapped",
		commits: []map[string]string{{
			".gitignore":            ".pyra/\n",
			".okf/config.yaml":      "change_risk:\n  test_mapping:\n    - {from: \"sail/src/\", to: \"sail/test/\", suffixes: [\"_test\"], ext: \".sail\"}\n",
			"sail/src/x.sail":       "x\n",
			"sail/test/x_test.sail": "t\n",
		}},
		change: map[string]string{"sail/src/x.sail": "y\n"},
		expect: `{"fire": ["risk-missing-tests"], "absent": []}`,
	}
	_, patch, bundle := buildSelftestFixture(t, mapped)
	data, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	d := fixture("configured", "mapped", mapped.expect, map[string]string{"repo.bundle": string(data), "change.patch": string(patch)})
	if code, out, errOut := run("risk", "selftest", "--fixtures", d); code != 0 || !strings.Contains(out, "ok   mapped: fired risk-missing-tests") {
		t.Errorf("a fixture with a test mapping: exit %d, stderr %q\n%s", code, errOut, out)
	}
}
