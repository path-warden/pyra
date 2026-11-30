package changerisk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"

	"github.com/chasedputnam/pyra/internal/strictjson"
)

// Expectation is a self-test fixture's expect.json: the directive codes the
// fixture's change must fire, and those it must not (OKF-GRGF6NN9NVWE
// REQ-1402, design 3.13). A code in neither list is reported but does not
// fail the fixture.
type Expectation struct {
	Fire   []string `json:"fire"`
	Absent []string `json:"absent"`
}

var expectationShape = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
	"fire":   {Kind: strictjson.Array, Elem: &strictjson.Shape{Kind: strictjson.String}},
	"absent": {Kind: strictjson.Array, Elem: &strictjson.Shape{Kind: strictjson.String}},
}, Required: []string{"fire", "absent"}}

// maxExpectationBytes bounds an expect.json.
const maxExpectationBytes = 64 << 10

// ParseExpectation validates an expect.json strictly. Each code must be a
// directive code that Assess can emit, listed once, in one list only, so a
// typo cannot make a fixture check nothing; and at least one code must be
// listed.
func ParseExpectation(data []byte) (Expectation, error) {
	var e Expectation
	if err := strictjson.Decode(data, expectationShape, "expect", &e); err != nil {
		return Expectation{}, err
	}
	seen := map[string]string{}
	for _, l := range []struct {
		name  string
		codes []string
	}{{"fire", e.Fire}, {"absent", e.Absent}} {
		for _, c := range l.codes {
			if !slices.Contains(ReplayCodes, c) {
				return Expectation{}, fmt.Errorf("%s: %q is not a change-risk directive code (want one of %v)", l.name, c, ReplayCodes)
			}
			if prev, ok := seen[c]; ok {
				return Expectation{}, fmt.Errorf("%s: %s is already listed in %s", l.name, c, prev)
			}
			seen[c] = l.name
		}
	}
	if len(seen) == 0 {
		return Expectation{}, errors.New("fire and absent are both empty, so the fixture checks nothing")
	}
	return e, nil
}

// LoadExpectation reads and validates the expect.json at file.
func LoadExpectation(file string) (Expectation, error) {
	fh, err := os.Open(file)
	if err != nil {
		return Expectation{}, err
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxExpectationBytes+1))
	if err != nil {
		return Expectation{}, err
	}
	if len(data) > maxExpectationBytes {
		return Expectation{}, fmt.Errorf("%s: larger than %d bytes", file, maxExpectationBytes)
	}
	e, err := ParseExpectation(data)
	if err != nil {
		return Expectation{}, fmt.Errorf("%s: %w", file, err)
	}
	return e, nil
}

// FixtureResult is one fixture's outcome. Missing are the fire codes that did
// not fire, Unexpected the absent codes that did; Fired lists every code that
// fired, sorted.
type FixtureResult struct {
	Name       string   `json:"name"`
	Pass       bool     `json:"pass"`
	Fired      []string `json:"fired"`
	Missing    []string `json:"missing"`
	Unexpected []string `json:"unexpected"`
}

// Judge compares the codes that fired with the expectation.
func Judge(name string, e Expectation, fired map[string]bool) FixtureResult {
	r := FixtureResult{Name: name, Fired: []string{}, Missing: []string{}, Unexpected: []string{}}
	for c := range fired {
		r.Fired = append(r.Fired, c)
	}
	sort.Strings(r.Fired)
	for _, c := range e.Fire {
		if !fired[c] {
			r.Missing = append(r.Missing, c)
		}
	}
	for _, c := range e.Absent {
		if fired[c] {
			r.Unexpected = append(r.Unexpected, c)
		}
	}
	sort.Strings(r.Missing)
	sort.Strings(r.Unexpected)
	r.Pass = len(r.Missing) == 0 && len(r.Unexpected) == 0
	return r
}

// SelftestReport is every fixture's result, sorted by name.
type SelftestReport struct {
	Pass     bool            `json:"pass"`
	Fixtures []FixtureResult `json:"fixtures"`
}

// NewSelftestReport sorts results by name and passes only when every fixture
// passed.
func NewSelftestReport(results []FixtureResult) SelftestReport {
	rep := SelftestReport{Pass: true, Fixtures: append([]FixtureResult{}, results...)}
	sort.Slice(rep.Fixtures, func(i, j int) bool { return rep.Fixtures[i].Name < rep.Fixtures[j].Name })
	for _, r := range rep.Fixtures {
		if !r.Pass {
			rep.Pass = false
		}
	}
	return rep
}
