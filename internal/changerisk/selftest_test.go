package changerisk

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseExpectation(t *testing.T) {
	e, err := ParseExpectation([]byte(`{"fire": ["risk-will-break"], "absent": ["risk-missing-tests", "risk-governance"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e, Expectation{Fire: []string{CodeWillBreak}, Absent: []string{CodeMissingTests, CodeGovernanceRisk}}) {
		t.Errorf("expectation = %+v", e)
	}
	if _, err := ParseExpectation([]byte(`{"fire": [], "absent": ["risk-will-break"]}`)); err != nil {
		t.Errorf("an absent-only fixture was refused: %v", err)
	}
}

// TestParseExpectationRefusesInvalid (REQ-1402): a fixture cannot silently
// check nothing.
func TestParseExpectationRefusesInvalid(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"unknown field", `{"fire": [], "absent": [], "ignore": []}`, `unknown field "ignore"`},
		{"missing absent", `{"fire": ["risk-will-break"]}`, `missing field "absent"`},
		{"not a list", `{"fire": "risk-will-break", "absent": []}`, "expect.fire: want an array"},
		{"typo", `{"fire": ["risk-will-brake"], "absent": []}`, `fire: "risk-will-brake" is not a change-risk directive code`},
		{"not a directive", `{"fire": ["change-risk"], "absent": []}`, "not a change-risk directive code"},
		{"in both lists", `{"fire": ["risk-will-break"], "absent": ["risk-will-break"]}`, "absent: risk-will-break is already listed in fire"},
		{"listed twice", `{"fire": ["risk-will-break", "risk-will-break"], "absent": []}`, "already listed in fire"},
		{"empty", `{"fire": [], "absent": []}`, "checks nothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseExpectation([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one containing %q", err, c.want)
			}
		})
	}
	p := filepath.Join(t.TempDir(), "expect.json")
	if err := os.WriteFile(p, []byte(`{"fire": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadExpectation(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want one naming %s", err, p)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat(" ", maxExpectationBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadExpectation(p); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v, want the size bound", err)
	}
}

// TestJudge (REQ-1402): a fire code that did not fire and an absent code that
// did each fail the fixture; a code in neither list is reported only.
func TestJudge(t *testing.T) {
	e := Expectation{Fire: []string{CodeWillBreak, CodeMissingTests}, Absent: []string{CodeMissingCoChg, CodeGovernanceRisk}}
	pass := Judge("p", e, map[string]bool{CodeWillBreak: true, CodeMissingTests: true, CodeInsufficientHistory: true})
	if !pass.Pass || len(pass.Missing) != 0 || len(pass.Unexpected) != 0 || !reflect.DeepEqual(pass.Fired, []string{CodeInsufficientHistory, CodeMissingTests, CodeWillBreak}) {
		t.Errorf("passing fixture = %+v", pass)
	}
	fail := Judge("f", e, map[string]bool{CodeGovernanceRisk: true, CodeMissingCoChg: true})
	if fail.Pass || !reflect.DeepEqual(fail.Missing, []string{CodeMissingTests, CodeWillBreak}) || !reflect.DeepEqual(fail.Unexpected, []string{CodeGovernanceRisk, CodeMissingCoChg}) {
		t.Errorf("failing fixture = %+v", fail)
	}
	if r := Judge("m", e, map[string]bool{CodeWillBreak: true}); r.Pass || !reflect.DeepEqual(r.Missing, []string{CodeMissingTests}) {
		t.Errorf("one fire code missing = %+v", r)
	}
	if r := Judge("u", Expectation{Absent: []string{CodeWillBreak}}, map[string]bool{CodeWillBreak: true}); r.Pass || !reflect.DeepEqual(r.Unexpected, []string{CodeWillBreak}) {
		t.Errorf("one absent code fired = %+v", r)
	}
	if r := Judge("n", Expectation{Absent: []string{CodeWillBreak}}, map[string]bool{}); !r.Pass || r.Fired == nil || r.Missing == nil || r.Unexpected == nil {
		t.Errorf("nothing fired = %+v, want a pass with empty lists, not nil", r)
	}

	rep := NewSelftestReport([]FixtureResult{{Name: "b", Pass: true}, fail, {Name: "a", Pass: true}})
	var names []string
	for _, f := range rep.Fixtures {
		names = append(names, f.Name)
	}
	if rep.Pass || !reflect.DeepEqual(names, []string{"a", "b", "f"}) {
		t.Errorf("report pass %v, fixtures %v; want a fail sorted by name", rep.Pass, names)
	}
	if !NewSelftestReport([]FixtureResult{{Name: "a", Pass: true}}).Pass {
		t.Error("a report whose fixtures all passed did not pass")
	}
}
