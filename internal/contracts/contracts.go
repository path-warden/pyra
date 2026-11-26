// Package contracts extracts cross-repository contracts from workspace members
// and links them (OKF-9S2QKMXCJ897): HTTP providers from OpenAPI documents and
// framework routes, HTTP consumers from client calls with static URLs, and
// package-manifest dependencies.
//
// Everything here is literal-only and deterministic. A link is labelled
// `exact` or `candidate`, and a consumer whose URL or method cannot be read
// from literals is recorded as unmatched with a reason — nothing is guessed.
// The package reads source through internal/codeintel, performs no network
// access, and invokes no LLM. The authority path (internal/canon/...) may not
// import it; the intelligence architecture boundary test enforces that.
package contracts

import (
	"sort"
	"strings"
)

// Contract roles.
const (
	RoleProvider = "provider"
	RoleConsumer = "consumer"
)

// Unmatched reasons (REQ-204).
const (
	UnmatchedDynamicURL     = "dynamic_url"
	UnmatchedUnknownBase    = "unknown_base"
	UnmatchedComputedMethod = "computed_method"
)

// Link labels (REQ-301, REQ-302).
const (
	MatchExact     = "exact"
	MatchCandidate = "candidate"
)

// MethodAny is the method of a route that accepts every method.
const MethodAny = "ANY"

// Contract is one provider or consumer end of an HTTP interaction. The ID
// scheme reserves `grpc::` and `topic::` for later contract kinds.
type Contract struct {
	ID            string `json:"id"`   // http::GET::/users/{}
	Role          string `json:"role"` // provider|consumer
	Repo          string `json:"repo"`
	File          string `json:"file"`
	Line          int    `json:"line"`
	Framework     string `json:"framework"`
	Method        string `json:"method"`
	Path          string `json:"path"`
	PrefixUnknown bool   `json:"prefix_unknown,omitempty"`
	Unmatched     string `json:"unmatched,omitempty"` // dynamic_url|unknown_base|computed_method
	Detail        string `json:"detail,omitempty"`
}

// Link joins a consumer to the provider it calls.
type Link struct {
	Provider Contract `json:"provider"`
	Consumer Contract `json:"consumer"`
	Match    string   `json:"match"` // exact|candidate
}

// ID returns the contract ID for a method and path.
func ID(method, path string) string {
	return "http::" + normalizeMethod(method) + "::" + NormalizePath(path)
}

func normalizeMethod(method string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" || m == "*" || m == "ALL" {
		return MethodAny
	}
	return m
}

// Normalize returns the normalized "METHOD path" of a route or call (REQ-106).
func Normalize(method, path string) string {
	return normalizeMethod(method) + " " + NormalizePath(path)
}

// NormalizePath lower-cases literal segments, maps `{id}`, `:id`, `<int:id>`,
// and `(?P<id>…)` parameters to `{}`, collapses duplicate slashes, and strips
// the trailing slash.
func NormalizePath(path string) string {
	p := strings.TrimSpace(path)
	for i := 0; i < len(p); i++ {
		// A query or fragment ends the path; "(?" opens a regex group.
		if (p[i] == '?' || p[i] == '#') && (i == 0 || p[i-1] != '(') {
			p = p[:i]
			break
		}
	}
	var segs []string
	for _, s := range strings.Split(p, "/") {
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"),
			strings.HasPrefix(s, ":") && len(s) > 1,
			strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">"),
			strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"):
			s = "{}"
		default:
			s = strings.ToLower(s)
		}
		segs = append(segs, s)
	}
	return "/" + strings.Join(segs, "/")
}

// joinPath joins route prefixes and a path.
func joinPath(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		p = strings.Trim(p, "/")
		if p == "" {
			continue
		}
		b.WriteString("/")
		b.WriteString(p)
	}
	if b.Len() == 0 {
		return "/"
	}
	return b.String()
}

// NewProvider builds a provider contract (for callers that synthesize one,
// such as the breaking-change guard linking a removed operation).
func NewProvider(repo, file string, line int, framework, method, path string) Contract {
	return newContract(RoleProvider, repo, file, line, framework, method, path)
}

// newContract builds a contract with its ID.
func newContract(role, repo, file string, line int, framework, method, path string) Contract {
	m := normalizeMethod(method)
	p := NormalizePath(path)
	return Contract{ID: "http::" + m + "::" + p, Role: role, Repo: repo, File: file, Line: line, Framework: framework, Method: m, Path: p}
}

// SortContracts orders contracts by (role, id, repo, file, line, framework).
func SortContracts(cs []Contract) {
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i], cs[j]
		for _, cmp := range [][2]string{{a.Role, b.Role}, {a.ID, b.ID}, {a.Repo, b.Repo}, {a.File, b.File}} {
			if cmp[0] != cmp[1] {
				return cmp[0] < cmp[1]
			}
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Framework != b.Framework {
			return a.Framework < b.Framework
		}
		return a.Unmatched < b.Unmatched
	})
}

// dedupe removes identical contracts (same role, id, repo, file, line).
func dedupe(cs []Contract) []Contract {
	SortContracts(cs)
	out := cs[:0]
	for i, c := range cs {
		if i > 0 {
			p := out[len(out)-1]
			if p.Role == c.Role && p.ID == c.ID && p.Repo == c.Repo && p.File == c.File && p.Line == c.Line && p.Unmatched == c.Unmatched {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
