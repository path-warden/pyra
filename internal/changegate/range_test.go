package changegate

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

func rangeRepo(t *testing.T) *testkit.GitRepo {
	t.Helper()
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("one", map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	r.Commit("two", map[string]string{"a.go": "package a // two\n"})
	r.Commit("three", map[string]string{"b.go": "package b // three\n", "c.go": "package c\n"})
	// Working-tree and index changes that a range must ignore.
	r.Stage(map[string]string{"staged.go": "package s\n"})
	r.Write(map[string]string{"a.go": "package a // unstaged\n"})
	return r
}

// TestRangeListsOnlyTheCommitsBetween (REQ-301).
func TestRangeListsOnlyTheCommitsBetween(t *testing.T) {
	r := rangeRepo(t)
	for arg, want := range map[string][]string{
		"HEAD~1..HEAD":   {"b.go", "c.go"},
		"HEAD~2..HEAD":   {"a.go", "b.go", "c.go"},
		"HEAD~2..HEAD~1": {"a.go"},
	} {
		base, head, err := ParseRange(arg)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ChangedFiles(r.Root, Source{Kind: SourceRange, Base: base, Head: head})
		if err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: changed = %v, want %v (the index and working tree must not count)", arg, got, want)
		}
	}
}

func TestParseRangeRefusesOtherForms(t *testing.T) {
	for _, arg := range []string{"HEAD", "..HEAD", "HEAD..", "a...b", ""} {
		if _, _, err := ParseRange(arg); err == nil {
			t.Errorf("ParseRange(%q) accepted it", arg)
		}
	}
}

func TestRangeRefusesBadRevisions(t *testing.T) {
	r := rangeRepo(t)
	for _, tc := range []struct{ base, head, says string }{
		{"-x", "HEAD", "start with '-'"},
		{"HEAD", "--output=/tmp/x", "start with '-'"},
		{"HEAD x", "HEAD", "whitespace"},
		{"HEAD", "no-such-ref", "does not name a commit"},
		{"HEAD^{tree}", "HEAD", "does not name a commit"},
		{"HEAD", "b..c", "single revision"},
	} {
		_, err := ChangedFiles(r.Root, Source{Kind: SourceRange, Base: tc.base, Head: tc.head})
		var re *RangeError
		if !errors.As(err, &re) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s..%s: err = %v, want a *RangeError saying %q", tc.base, tc.head, err, tc.says)
		}
	}
}

func TestRangeOutsideGitIsNoChangeSource(t *testing.T) {
	_, err := ChangedFiles(t.TempDir(), Source{Kind: SourceRange, Base: "HEAD~1", Head: "HEAD"})
	if !errors.Is(err, ErrNoChangeSource) {
		t.Fatalf("err = %v, want ErrNoChangeSource", err)
	}
}
