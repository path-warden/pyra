package changegate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/store"
)

// Plan-scope rule codes (OKF-GRGF6NN9NVWE Requirement 8). All three are
// blocking by default, because a caller asks for them explicitly with --plan.
const (
	CodeChangeOutsidePlan  = "change-outside-plan"
	CodePlanUnavailable    = "plan-unavailable"
	CodePlanDigestMismatch = "plan-digest-mismatch"
)

// PlanCheck is a --plan request: the artifact ID of an approved plan and,
// optionally, the SHA-256 of the plan's bytes as approved.
type PlanCheck struct {
	ID     string
	SHA256 string
}

// dirMention matches a directory a plan names: a slash path ending in "/",
// after the start of a line, whitespace, or an opening quote or bracket, and
// before whitespace, punctuation, or a closing quote or bracket. A path after a
// ":" or "/", as in a URL, is not a mention.
var dirMention = regexp.MustCompile("(?m)(?:^|[\\s`'\"(\\[])((?:[A-Za-z0-9_.-]+/)+)(?:[\\s`'\")\\],.;:]|$)")

// EvaluatePlan checks a change against an approved plan in s (REQ-801 to
// REQ-804): plan-unavailable when the plan is missing or not in a governing
// status, plan-digest-mismatch when its bytes are not the approved ones, and
// change-outside-plan for each changed file the plan does not name by path,
// symbol ID, or directory prefix. The plan comes from s, so under --canon-ref it
// is read from the trusted commit like all other Canon.
func EvaluatePlan(s *store.Store, check PlanCheck, files []string) []model.Issue {
	issue := func(code, file, reason, msg string) model.Issue {
		return model.Issue{
			Severity: model.SeverityError,
			Code:     code,
			Message:  msg,
			Path:     file,
			Facts:    &model.Facts{File: file, Artifact: check.ID, Reason: reason},
		}
	}
	var plan *store.Item
	if s != nil {
		plan = s.ByID(check.ID)
	}
	if plan == nil || plan.Tier != store.TierCanon {
		return []model.Issue{issue(CodePlanUnavailable, "", "missing",
			fmt.Sprintf("plan %s is not a Canon artifact in this store, so the change cannot be checked against it", check.ID))}
	}
	if !isGoverning(plan.Status) {
		return []model.Issue{issue(CodePlanUnavailable, "", "status",
			fmt.Sprintf("plan %s is %s, not accepted, so the change cannot be checked against it", check.ID, plan.Status))}
	}
	var out []model.Issue
	if check.SHA256 != "" {
		data, err := os.ReadFile(filepath.Join(s.Root, plan.Path))
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); err != nil || got != strings.ToLower(strings.TrimSpace(check.SHA256)) {
			out = append(out, issue(CodePlanDigestMismatch, "", "sha256",
				fmt.Sprintf("plan %s is not the approved version: its SHA-256 is %s, the approval names %s", check.ID, got, check.SHA256)))
		}
	}
	dirs := planDirs(plan.Body)
	for _, f := range files {
		if len(governedFiles(plan, map[string]bool{f: true})) > 0 || endsSentence(plan.Body, f) || underAny(f, dirs) {
			continue
		}
		out = append(out, issue(CodeChangeOutsidePlan, f, "",
			fmt.Sprintf("%s is changed, but plan %s does not name it, its symbols, or a directory holding it", f, check.ID)))
	}
	return out
}

// planDirs returns the directories a plan body names, each ending in "/".
func planDirs(body string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range dirMention.FindAllStringSubmatch(body, -1) {
		d := m[1]
		if strings.HasPrefix(d, "./") {
			d = strings.TrimPrefix(d, "./")
		}
		if d == "" || strings.HasPrefix(d, "../") || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// underAny reports whether f lies under one of dirs. Each dir ends in "/", so
// "src/a/" never matches "src/ab/x".
func underAny(f string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(f, d) {
			return true
		}
	}
	return false
}

// endsSentence reports whether body names f at the end of a sentence: f on a
// left path boundary, then a period, then whitespace, the end, or a closing
// quote or bracket. A plan is prose, and "Change store/a.go." names the file.
// The governance matcher refuses the period, so that a.go does not match
// a.go.bak, and keeps doing so because its output must not change.
func endsSentence(body, f string) bool {
	for idx := 0; ; {
		i := strings.Index(body[idx:], f)
		if i < 0 {
			return false
		}
		start, end := idx+i, idx+i+len(f)
		if boundedLeft(body, start) && end < len(body) && body[end] == '.' &&
			(end+1 == len(body) || strings.ContainsRune(" \t\n\r`'\")]", rune(body[end+1]))) {
			return true
		}
		idx = start + 1
	}
}
