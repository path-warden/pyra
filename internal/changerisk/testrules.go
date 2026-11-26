package changerisk

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/config"
)

// CodeInvalidTestMapping is the blocking finding for a change_risk.test_mapping
// rule Pyra cannot apply (OKF-GRGF6NN9NVWE REQ-603).
const CodeInvalidTestMapping = "config-invalid-test-mapping"

// testRule is a validated source-to-test convention. from and to end with "/".
type testRule struct {
	from, to string
	suffixes []string
	ext      string // lower case with a leading dot, or "" for the source's own
}

// builtinRules are the Gradle and Maven layouts (REQ-601): a source under
// src/main/java or src/main/kotlin, in any module, expects its test at the same
// package path under src/test.
var builtinRules = []testRule{
	{from: "src/main/java/", to: "src/test/java/", suffixes: []string{"Test", "Tests", "IT"}, ext: ".java"},
	{from: "src/main/kotlin/", to: "src/test/kotlin/", suffixes: []string{"Test", "Tests", "IT"}, ext: ".kt"},
}

// boundary returns the index of dir in p where it starts p or follows a "/",
// or -1.
func boundary(p, dir string) int {
	if strings.HasPrefix(p, dir) {
		return 0
	}
	if i := strings.Index(p, "/"+dir); i >= 0 {
		return i + 1
	}
	return -1
}

// candidates returns the tests r expects for p, and whether r applies to p.
func (r testRule) candidates(p string) ([]string, bool) {
	i := boundary(p, r.from)
	if i < 0 || (r.ext != "" && ext(p) != r.ext) {
		return nil, false
	}
	prefix, rest := p[:i], p[i+len(r.from):]
	e := r.ext
	if e == "" {
		e = path.Ext(rest)
	}
	dir, stem := path.Dir(rest), strings.TrimSuffix(path.Base(rest), path.Ext(rest))
	if dir == "." {
		dir = ""
	} else {
		dir += "/"
	}
	out := make([]string, 0, len(r.suffixes))
	for _, suffix := range r.suffixes {
		out = append(out, prefix+r.to+dir+stem+suffix+e)
	}
	return out, true
}

// isTest reports whether p is a test that r expects for some source.
func (r testRule) isTest(p string) bool {
	if boundary(p, r.to) < 0 || (r.ext != "" && ext(p) != r.ext) {
		return false
	}
	stem := strings.TrimSuffix(path.Base(p), path.Ext(p))
	for _, suffix := range r.suffixes {
		if suffix != "" && strings.HasSuffix(stem, suffix) {
			return true
		}
	}
	return false
}

// ValidateTestMapping returns a blocking finding for each change_risk.test_mapping
// rule Pyra cannot apply (REQ-603). A rule it cannot apply is skipped, never
// guessed at.
func ValidateTestMapping(rules []config.TestMapping) []model.Issue {
	_, issues := compileRules(rules)
	return issues
}

// compileRules returns the rules Pyra can apply, normalized, and a finding for
// each one it cannot.
func compileRules(rules []config.TestMapping) ([]testRule, []model.Issue) {
	var valid []testRule
	var issues []model.Issue
	for i, m := range rules {
		name := fmt.Sprintf("change_risk.test_mapping[%d]", i)
		var problems []string
		from, fromProblem := ruleDir(m.From)
		to, toProblem := ruleDir(m.To)
		if fromProblem != "" {
			problems = append(problems, "from "+fromProblem)
		}
		if toProblem != "" {
			problems = append(problems, "to "+toProblem)
		}
		if len(m.Suffixes) == 0 {
			problems = append(problems, "suffixes is empty")
		}
		for _, suffix := range m.Suffixes {
			if strings.ContainsAny(suffix, `/\`) {
				problems = append(problems, fmt.Sprintf("suffix %q contains a path separator", suffix))
			}
		}
		if m.Ext != "" && (!strings.HasPrefix(m.Ext, ".") || len(m.Ext) == 1 || strings.ContainsAny(m.Ext, `/\`)) {
			problems = append(problems, fmt.Sprintf("ext %q must be empty or start with a dot", m.Ext))
		}
		if len(problems) > 0 {
			issues = append(issues, model.Issue{
				Severity: model.SeverityError,
				Code:     CodeInvalidTestMapping,
				Message:  fmt.Sprintf("%s is not applied: %s", name, strings.Join(problems, "; ")),
				Facts:    &model.Facts{Reason: name},
			})
			continue
		}
		valid = append(valid, testRule{from: from, to: to, suffixes: append([]string(nil), m.Suffixes...), ext: strings.ToLower(m.Ext)})
	}
	return valid, issues
}

// ruleDir normalizes a rule's directory to a relative slash path ending in
// "/", or says what is wrong with it.
func ruleDir(d string) (string, string) {
	if strings.TrimSpace(d) == "" {
		return "", "is empty"
	}
	s := filepath.ToSlash(d)
	if strings.HasPrefix(s, "/") || filepath.IsAbs(d) || (len(s) > 1 && s[1] == ':') {
		return "", fmt.Sprintf("%q is absolute", d)
	}
	for _, seg := range strings.Split(strings.Trim(s, "/"), "/") {
		if seg == ".." {
			return "", fmt.Sprintf("%q has a .. segment", d)
		}
	}
	c := path.Clean(s)
	if c == "." {
		return "", "is empty"
	}
	return c + "/", ""
}
