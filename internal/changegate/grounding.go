package changegate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/store"
)

// CodeRequirementUngrounded is the advisory finding for a requirement that no
// line ties to code that exists (OKF-GRGF6NN9NVWE Requirement 9).
const CodeRequirementUngrounded = "requirement-ungrounded"

// Grounding modes.
const (
	GroundingPlan = "plan" // the requirement IDs the --plan artifact references
	GroundingAll  = "all"  // every requirement of every Accepted requirement artifact
)

var (
	reqIDToken = regexp.MustCompile(`\bREQ-\d+\b`)
	// pathTokens are the forms a file path takes in prose: a slash path, with
	// or without an extension (store/a.go, scripts/run); a name with an
	// extension (README.md); or anything in backticks (`Makefile`). A bare word
	// is not a path, so ordinary words cannot match files at the root.
	pathTokens = []*regexp.Regexp{
		regexp.MustCompile(`[A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)+`),
		regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_.\-]*\.[A-Za-z0-9]+`),
		regexp.MustCompile("`([^`\\s]+)`"),
	}
)

// EvaluateGrounding reports each requirement in scope that no line grounds
// (REQ-901 to REQ-903). Requirement IDs are only unique within one
// requirement artifact, so a requirement of artifact A is grounded only by a
// line in A itself or in a governing artifact that relates to A through
// Related Requirements, such as its design or a plan. A line grounds it when
// the line holds the ID as a whole token and a symbol ID that resolves in the
// working tree, or the path of a file that exists in it.
//
// In plan mode the scope is the IDs the plan mentions, in the requirement
// artifacts the plan relates to, or in the plan itself when it relates to none.
// In all mode it is every requirement of every Accepted requirement artifact.
func EvaluateGrounding(s *store.Store, ops *codeintel.Ops, codeRoot, mode, planID string) []model.Issue {
	if s == nil {
		return nil
	}
	type scope struct {
		artifact *store.Item
		ids      []string
	}
	var scopes []scope
	switch mode {
	case GroundingAll:
		for i := range s.Canon {
			it := &s.Canon[i]
			if it.Type == "requirement" && isGoverning(it.Status) {
				scopes = append(scopes, scope{it, definedIDs(it)})
			}
		}
	case GroundingPlan:
		plan := s.ByID(planID)
		if plan == nil || !isGoverning(plan.Status) {
			return nil // plan-unavailable already reports it
		}
		mentioned := map[string]bool{}
		for _, id := range reqIDToken.FindAllString(plan.Body, -1) {
			mentioned[id] = true
		}
		targets := relatedRequirements(s, plan)
		if len(targets) == 0 {
			targets = []*store.Item{plan}
		}
		for _, a := range targets {
			var ids []string
			for _, id := range definedIDs(a) {
				if mentioned[id] {
					ids = append(ids, id)
				}
			}
			if a == plan {
				ids = sortedKeys(mentioned)
			}
			scopes = append(scopes, scope{a, ids})
		}
	default:
		return nil
	}

	resolves := func(line string) bool {
		for _, sid := range symbolIDRe.FindAllString(line, -1) {
			if ops != nil {
				if _, err := ops.Source(sid, ""); err == nil {
					return true
				}
			}
		}
		// A symbol ID's own path is part of the symbol, not a separate
		// mention: a symbol that no longer resolves must not ground the line
		// through the file it used to be in.
		rest := symbolIDRe.ReplaceAllString(line, " ")
		for _, re := range pathTokens {
			for _, m := range re.FindAllStringSubmatch(rest, -1) {
				p := m[len(m)-1] // the backticked form captures inside the quotes
				// Try the token as written and without trailing sentence
				// punctuation, so "in store/a.go." names store/a.go.
				for _, cand := range []string{p, strings.TrimRight(p, ".,;:")} {
					target := filepath.Join(codeRoot, filepath.FromSlash(strings.TrimPrefix(cand, "./")))
					if cand == "" || safepath.Check(codeRoot, target) != nil {
						continue
					}
					if fi, err := os.Stat(target); err == nil && fi.Mode().IsRegular() {
						return true
					}
				}
			}
		}
		return false
	}

	var out []model.Issue
	for _, sc := range scopes {
		family := append([]*store.Item{sc.artifact}, relatedTo(s, sc.artifact)...)
		for _, id := range sc.ids {
			token := regexp.MustCompile(`\b` + regexp.QuoteMeta(id) + `\b`)
			grounded := false
			for _, a := range family {
				for _, line := range artifactLines(s, a) {
					if token.MatchString(line) && resolves(line) {
						grounded = true
						break
					}
				}
				if grounded {
					break
				}
			}
			if grounded {
				continue
			}
			out = append(out, model.Issue{
				Severity: model.SeverityWarning,
				Code:     CodeRequirementUngrounded,
				Message:  fmt.Sprintf("%s of %s is not grounded: no line in it or in an artifact that relates to it names %s with code that exists", id, sc.artifact.ID, id),
				Path:     filepath.ToSlash(sc.artifact.Path),
				Facts:    &model.Facts{File: filepath.ToSlash(sc.artifact.Path), Artifact: sc.artifact.ID, Requirement: id},
			})
		}
	}
	return out
}

// artifactLines returns the lines of an artifact's file, read from the store
// root, which is the trusted commit's copy under --canon-ref. REQ-902 counts
// "a line in A", and the parsed Body leaves out text between the title and the
// first section. If the file cannot be read, the Body stands in.
func artifactLines(s *store.Store, a *store.Item) []string {
	data, err := os.ReadFile(filepath.Join(s.Root, a.Path))
	if err != nil {
		return strings.Split(a.Body, "\n")
	}
	return strings.Split(string(data), "\n")
}

// definedIDs returns the requirement IDs an artifact defines, in order.
func definedIDs(it *store.Item) []string {
	if it.Product == nil {
		return nil
	}
	var out []string
	for _, r := range it.Product.Requirements {
		out = append(out, r.ID)
	}
	return out
}

// relatedRequirements returns the governing requirement artifacts that it
// names under Related Requirements, sorted by ID.
func relatedRequirements(s *store.Store, it *store.Item) []*store.Item {
	var out []*store.Item
	for _, e := range it.Edges {
		if e.Kind != "related_requirements" {
			continue
		}
		if t := s.ByID(e.To); t != nil && isGoverning(t.Status) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// relatedTo returns the governing artifacts that name it under Related
// Requirements, sorted by ID.
func relatedTo(s *store.Store, it *store.Item) []*store.Item {
	if s.Graph == nil {
		return nil
	}
	var out []*store.Item
	for _, e := range s.Graph.Inbound[it.ID] {
		if e.Kind != "related_requirements" {
			continue
		}
		if f := s.ByID(e.From); f != nil && isGoverning(f.Status) {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
