package contracts

import (
	"sort"
	"strings"
)

// LinkAll links consumers to providers (REQ-301–REQ-303):
//
//   - exact: the consumer's method and normalized path equal a provider's
//     whose mount prefix is known;
//   - candidate: they match only after ignoring the provider's unknown mount
//     prefix, or after stripping one of the provider repository's configured
//     service bases (serviceBases[providerRepo]) from the consumer path.
//
// A route that accepts every method (ANY) matches any consumer method. When a
// consumer has an exact link, its candidate matches are not reported.
// Unmatched consumers are never linked. Output is sorted by (provider ID,
// consumer repo, consumer file, consumer line, provider repo, provider file,
// provider line).
func LinkAll(providers, consumers []Contract, serviceBases map[string][]string) []Link {
	var links []Link
	for _, c := range consumers {
		if c.Role != RoleConsumer || c.Unmatched != "" {
			continue
		}
		var exact, cand []Link
		for _, p := range providers {
			if p.Role != RoleProvider || !methodMatches(p.Method, c.Method) {
				continue
			}
			switch {
			case !p.PrefixUnknown && p.Path == c.Path:
				exact = append(exact, Link{Provider: p, Consumer: c, Match: MatchExact})
			case p.PrefixUnknown && pathEndsWith(c.Path, p.Path):
				cand = append(cand, Link{Provider: p, Consumer: c, Match: MatchCandidate})
			case matchesAfterBase(c.Path, p, serviceBases[p.Repo]):
				cand = append(cand, Link{Provider: p, Consumer: c, Match: MatchCandidate})
			}
		}
		if len(exact) > 0 {
			links = append(links, exact...)
		} else {
			links = append(links, cand...)
		}
	}
	SortLinks(links)
	if links == nil {
		links = []Link{}
	}
	return links
}

// SortLinks orders links deterministically.
func SortLinks(links []Link) {
	sort.SliceStable(links, func(i, j int) bool {
		a, b := links[i], links[j]
		for _, cmp := range [][2]string{{a.Provider.ID, b.Provider.ID}, {a.Consumer.Repo, b.Consumer.Repo}, {a.Consumer.File, b.Consumer.File}} {
			if cmp[0] != cmp[1] {
				return cmp[0] < cmp[1]
			}
		}
		if a.Consumer.Line != b.Consumer.Line {
			return a.Consumer.Line < b.Consumer.Line
		}
		for _, cmp := range [][2]string{{a.Provider.Repo, b.Provider.Repo}, {a.Provider.File, b.Provider.File}} {
			if cmp[0] != cmp[1] {
				return cmp[0] < cmp[1]
			}
		}
		return a.Provider.Line < b.Provider.Line
	})
}

func methodMatches(provider, consumer string) bool {
	return provider == consumer || provider == MethodAny || consumer == MethodAny
}

// pathEndsWith reports that full ends with the segments of suffix. Both are
// normalized paths starting with "/", so a suffix match is segment-aligned.
func pathEndsWith(full, suffix string) bool {
	if suffix == "/" {
		return false // a bare "/" under an unknown prefix matches nothing reliably
	}
	return strings.HasSuffix(full, suffix)
}

// matchesAfterBase strips a configured service base from the consumer path.
func matchesAfterBase(consumerPath string, p Contract, bases []string) bool {
	for _, b := range bases {
		base := NormalizePath(b)
		if base == "/" || !strings.HasPrefix(consumerPath, base+"/") {
			continue
		}
		rest := consumerPath[len(base):]
		if rest == p.Path || p.PrefixUnknown && pathEndsWith(rest, p.Path) {
			return true
		}
	}
	return false
}
