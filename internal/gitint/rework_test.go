package gitint

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestParseReworkLog: a message of several lines, with blank lines and the
// field separator's neighbours, parses into one record with its files.
func TestParseReworkLog(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	raw := recSep + a + fieldSep + "Ann <ann@x>" + fieldSep + "100" + fieldSep + "Revert \"thing\"" + fieldSep +
		"Revert \"thing\"\n\nThis reverts commit " + b + ".\n\nMore text.\n" + bodyEnd + "\n\n1\t2\tsrc/a.go\n-\t-\timg/b.png\n" +
		recSep + b + fieldSep + "Bob <bob@x>" + fieldSep + "50" + fieldSep + "thing" + fieldSep + "thing\n" + bodyEnd + "\n\n3\t0\tsrc/a.go\n"
	got := parseReworkLog(raw)
	want := []reworkCommit{
		{SHA: a, Author: "Ann <ann@x>", AuthorTS: 100, Subject: "Revert \"thing\"", Body: "Revert \"thing\"\n\nThis reverts commit " + b + ".\n\nMore text.\n", Files: []string{"src/a.go", "img/b.png"}},
		{SHA: b, Author: "Bob <bob@x>", AuthorTS: 50, Subject: "thing", Body: "thing\n", Files: []string{"src/a.go"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed\n%+v\nwant\n%+v", got, want)
	}
	if got := parseReworkLog(recSep + "no end marker"); len(got) != 0 {
		t.Errorf("a record without its end marker = %+v", got)
	}
}

func sha(n int) string { return strings.Repeat(strconv.Itoa(n%10), 40) }

// TestReworkFrom (REQ-1501 to REQ-1503, decisions C to F).
func TestReworkFrom(t *testing.T) {
	ann := "Ann <ann@corp>"
	other := "Bob <bob@corp>"
	commits := []reworkCommit{
		// 1: Ann, two modules; reverted by 2, and a fix (3) touches a/x within 3 days.
		{SHA: sha(1), Author: ann, AuthorTS: 0, Subject: "add x and y", Files: []string{"a/x", "b/y"}},
		{SHA: sha(2), Author: other, AuthorTS: 1 * day, Subject: "Revert \"add x and y\"", Body: "This reverts commit " + sha(1) + ".\n", Files: []string{"a/x", "b/y"}},
		{SHA: sha(3), Author: other, AuthorTS: 3 * day, Subject: "fix x", Files: []string{"a/x"}},
		// 4: Ann; its only later fix is its own revert (5), which is not rework (D).
		{SHA: sha(4), Author: ann, AuthorTS: 10 * day, Subject: "add z", Files: []string{"a/z"}},
		{SHA: sha(5), Author: ann, AuthorTS: 11 * day, Subject: "Revert \"add z\"", Body: "This reverts commit " + sha(4) + ".\n", Files: []string{"a/z"}},
		// 6: Ann; a revert-like subject without the trailer is not a revert of it,
		// but it is a fix, within the window.
		{SHA: sha(6), Author: ann, AuthorTS: 20 * day, Subject: "add w", Files: []string{"c/w"}},
		{SHA: sha(7), Author: other, AuthorTS: 20*day + 5*day, Subject: "Revert w for now", Files: []string{"c/w"}},
		// 8: Ann; the fix lands one second after the window, and an abbreviated
		// trailer does not revert it.
		{SHA: sha(8), Author: ann, AuthorTS: 40 * day, Subject: "add v", Files: []string{"d/v"}},
		{SHA: sha(9), Author: other, AuthorTS: 45*day + 1, Subject: "fix v", Body: "This reverts commit " + sha(8)[:12] + ".\n", Files: []string{"d/v"}},
		// 0: Bob's commit, which the author pattern excludes.
		{SHA: sha(10), Author: other, AuthorTS: 50 * day, Subject: "bob", Files: []string{"a/x"}},
	}
	rep := reworkFrom(commits, regexp.MustCompile(`<ann@corp>`), 5)
	want := []ModuleRework{
		{Module: "a", Commits: 3, Reverted: 2, Reworked: 1}, // 1 (reverted, reworked by 3), 4 (reverted, not reworked), 5 (Ann's revert itself)
		{Module: "b", Commits: 1, Reverted: 1, Reworked: 0}, // 1: reverted everywhere it touched; the fix touched only a/x
		{Module: "c", Commits: 1, Reverted: 0, Reworked: 1}, // 6: reworked by a revert-like fix exactly 5 days later
		{Module: "d", Commits: 1, Reverted: 0, Reworked: 0}, // 8: fix one second late, abbreviated trailer
	}
	if !reflect.DeepEqual(rep.Modules, want) {
		t.Errorf("modules\n%+v\nwant\n%+v", rep.Modules, want)
	}
	if rep.Total != (ReworkTotals{Commits: 5, Reverted: 2, Reworked: 2}) {
		t.Errorf("total = %+v, want each commit once", rep.Total)
	}
	if rep.Author != `<ann@corp>` || rep.ReworkDays != 5 {
		t.Errorf("header = %q, %d", rep.Author, rep.ReworkDays)
	}

	// Equal, earlier, and own-commit fixes do not rework; a non-fix does not either.
	edge := []reworkCommit{
		{SHA: sha(1), Author: ann, AuthorTS: 10 * day, Subject: "fix a typo", Files: []string{"m/f"}},
		{SHA: sha(2), Author: other, AuthorTS: 10 * day, Subject: "fix same second", Files: []string{"m/f"}},
		{SHA: sha(3), Author: other, AuthorTS: 9 * day, Subject: "fix earlier", Files: []string{"m/f"}},
		{SHA: sha(4), Author: other, AuthorTS: 11 * day, Subject: "prefix the debug output", Files: []string{"m/f"}},
		{SHA: sha(5), Author: other, AuthorTS: 11 * day, Subject: "fix another file", Files: []string{"m/g"}},
	}
	if got := reworkFrom(edge, regexp.MustCompile(`ann`), 30); got.Total.Reworked != 0 || got.Modules[0].Reworked != 0 {
		t.Errorf("edge cases = %+v, want nothing reworked", got)
	}
	// A root-level file is its own module, as in pyra ownership.
	if got := reworkFrom([]reworkCommit{{SHA: sha(1), Author: ann, Files: []string{"README.md"}}}, regexp.MustCompile(`ann`), 1); len(got.Modules) != 1 || got.Modules[0].Module != "README.md" {
		t.Errorf("root file = %+v", got.Modules)
	}
	if got := reworkFrom(commits, regexp.MustCompile(`nobody`), 5); got.Modules == nil || len(got.Modules) != 0 || got.Total != (ReworkTotals{}) {
		t.Errorf("no matching author = %+v, want an empty list", got)
	}
	// SHA-256 IDs count too.
	long := strings.Repeat("e", 64)
	if ids := revertedIDs(reworkCommit{Body: "This reverts commit " + long + "."}); !reflect.DeepEqual(ids, []string{long}) {
		t.Errorf("SHA-256 trailer = %v", ids)
	}
}

// TestReworkByModuleReadsGit: the walk reads the author's email, the author
// date rather than the committer date, and the message body.
func TestReworkByModuleReadsGit(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	commitAs := func(author string, ts int, msg string, files map[string]string) string {
		r.Write(files)
		r.Git("add", "-A")
		r.Git("commit", "-q", "--no-verify", "--author="+author, "--date=@"+strconv.Itoa(ts)+" +0000", "-m", msg)
		return r.Git("rev-parse", "HEAD")
	}
	base := 1_700_000_000
	added := commitAs("Ann <ann@corp>", base, "add x", map[string]string{"src/x.go": "1\n"})
	commitAs("Bob <bob@corp>", base+int(day), "Revert \"add x\"\n\nThis reverts commit "+added+".", map[string]string{"src/x.go": "0\n"})
	commitAs("Bob <bob@corp>", base+2*int(day), "fix x", map[string]string{"src/x.go": "2\n"})
	// A merge by Ann is not walked, so it is not one of her commits.
	r.Git("checkout", "-q", "-b", "side")
	commitAs("Bob <bob@corp>", base+3*int(day), "side", map[string]string{"lib/s.go": "s\n"})
	r.Git("checkout", "-q", "main")
	commitAs("Bob <bob@corp>", base+3*int(day), "main", map[string]string{"src/m.go": "m\n"})
	r.Git("merge", "-q", "--no-ff", "--no-edit", "side")
	r.Git("commit", "-q", "--amend", "--no-edit", "--author=Ann <ann@corp>", "--date=@"+strconv.Itoa(base+4*int(day))+" +0000")

	rep, err := ReworkByModule(r.Root, 0, regexp.MustCompile(`@corp>$`), 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []ModuleRework{{Module: "lib", Commits: 1}, {Module: "src", Commits: 4, Reverted: 1, Reworked: 2}}; !reflect.DeepEqual(rep.Modules, want) {
		t.Errorf("modules = %+v, want %+v", rep.Modules, want)
	}
	if ann, _ := ReworkByModule(r.Root, 0, regexp.MustCompile(`ann`), 3); ann.Total.Commits != 1 {
		t.Errorf("Ann's commits = %+v, want only the non-merge one", ann.Total)
	}
	if rep.Window != DefaultWindow || rep.Capped {
		t.Errorf("window %d capped %v", rep.Window, rep.Capped)
	}
	if rep, err := ReworkByModule(r.Root, 2, regexp.MustCompile(`ann`), 3); err != nil || !rep.Capped || rep.Total.Commits != 0 {
		t.Errorf("a two-commit window: %+v, %v; want capped, without Ann's oldest commit", rep, err)
	}
	if _, err := ReworkByModule(t.TempDir(), 0, regexp.MustCompile(`.`), 1); err == nil {
		t.Error("a directory that is not a repository gave a report")
	}
}
