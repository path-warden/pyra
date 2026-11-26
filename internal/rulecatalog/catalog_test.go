package rulecatalog

import (
	"slices"
	"sort"
	"testing"
)

// TestCatalogMatchesEmittedCodes (REQ-402): every code the linked packages can
// emit is listed, with the components that emit it, and nothing else is.
func TestCatalogMatchesEmittedCodes(t *testing.T) {
	emitted := emittedCodes(t)
	for code, comps := range emitted {
		r, ok := Lookup(code)
		if !ok {
			t.Errorf("%s is emitted by %v but missing from the catalog", code, keys(comps))
			continue
		}
		if got, want := r.Components, keys(comps); !slices.Equal(got, want) {
			t.Errorf("%s: catalog components %v, emitted by %v", code, got, want)
		}
	}
	for _, r := range All() {
		if _, ok := emitted[r.Code]; !ok {
			t.Errorf("%s is in the catalog, but no linked package emits it", r.Code)
		}
	}
}

func TestCatalogShape(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range All() {
		if seen[r.Code] {
			t.Errorf("%s is listed twice", r.Code)
		}
		seen[r.Code] = true
		if r.DefaultSeverity != "error" && r.DefaultSeverity != "warning" {
			t.Errorf("%s: default severity %q", r.Code, r.DefaultSeverity)
		}
		if r.Since == "" || len(r.Components) == 0 || !slices.IsSorted(r.Components) {
			t.Errorf("%s: since %q, components %v", r.Code, r.Since, r.Components)
		}
	}
	all := All()
	if !sort.SliceIsSorted(all, func(i, j int) bool { return all[i].Code < all[j].Code }) {
		t.Error("All must be sorted by code")
	}
	all[0].Code = "mutated"
	if All()[0].Code == "mutated" {
		t.Error("All must return a copy")
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
