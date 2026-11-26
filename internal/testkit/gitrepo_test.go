package testkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitRepoCommitIDsAreDeterministic(t *testing.T) {
	HermeticGit(t)
	build := func() string {
		r := NewGitRepo(t)
		r.Commit("first", map[string]string{"a.txt": "a\n"})
		return r.Commit("second", map[string]string{"b.txt": "b\n"})
	}
	if first, second := build(), build(); first != second {
		t.Fatalf("same commit sequence gave different IDs: %s and %s", first, second)
	}
}

func TestGitRepoIgnoresGlobalConfig(t *testing.T) {
	// A global config that would sign every commit must not reach the fixture.
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[commit]\n\tgpgsign = true\n[user]\n\tname = Someone Else\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	r := NewGitRepo(t)
	r.Commit("first", map[string]string{"a.txt": "a\n"})
	if author := r.Git("log", "-1", "--format=%an <%ae>"); author != "Pyra Fixture <fixture@pyra.invalid>" {
		t.Fatalf("author = %q, want the fixed fixture identity", author)
	}
}

func TestCompatFixturesHaveTheShapeTheGoldensNeed(t *testing.T) {
	HermeticGit(t)
	for name, build := range map[string]func(testing.TB) string{
		"go":          CompatGoRepo,
		"java-gradle": CompatJavaGradleRepo,
	} {
		t.Run(name, func(t *testing.T) {
			root := build(t)
			r := &GitRepo{t: t, Root: root}
			if n := r.Git("rev-list", "--count", "HEAD"); n != "23" {
				t.Errorf("commit count = %s, want 23 (the baseline needs at least 20)", n)
			}
			staged := strings.Fields(r.Git("diff", "--cached", "--name-only"))
			if len(staged) != 1 || !strings.Contains(staged[0], "store") {
				t.Errorf("staged = %v, want only the governed store file", staged)
			}
			if again := build(t); r.Git("rev-parse", "HEAD") != (&GitRepo{t: t, Root: again}).Git("rev-parse", "HEAD") {
				t.Error("two builds of the fixture have different HEAD commits")
			}
		})
	}
}

func TestRoundLongFloats(t *testing.T) {
	in := `{"p": 0.11411581089222733, "short": 2.5, "neg": -0.17328679513998632, "int": 23, "pct": 30.434782608695652}`
	want := `{"p": 0.114115811, "short": 2.5, "neg": -0.173286795, "int": 23, "pct": 30.434782609}`
	if got := string(RoundLongFloats([]byte(in))); got != want {
		t.Fatalf("RoundLongFloats:\n got %s\nwant %s", got, want)
	}
}
