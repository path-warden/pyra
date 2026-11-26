package cli

import (
	"testing"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestGateRangeJudgesTheCommits: with a range, governance and change risk both
// judge the commits between base and head, and a governed change that is only
// staged is not part of it (OKF-GRGF6NN9NVWE REQ-301).
func TestGateRangeJudgesTheCommits(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{
		"canon/store.md": governedDecisionFor("OKF-0000000RNG01", "store/store.go"),
		"canon/cache.md": governedDecisionFor("OKF-0000000RNG02", "cache/cache.go"),
		"store/store.go": "package store\n\nfunc Put() {}\n",
		"cache/cache.go": "package cache\n\nfunc Get() {}\n",
		"app/app.go":     "package app\n\nimport \"example.com/store\"\n\nfunc Run() { store.Put() }\n",
	})
	r.Commit("change the store", map[string]string{"store/store.go": "package store\n\nfunc Put() { _ = 1 }\n"})
	r.Stage(map[string]string{"cache/cache.go": "package cache\n\nfunc Get() { _ = 2 }\n"})

	src := changegate.Source{Kind: changegate.SourceRange, Base: "HEAD~1", Head: "HEAD"}
	res, changed, err := computeGate(r.Root, config.Default(), src, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 {
		t.Errorf("changed files = %d, want 1 (the staged cache change is not in the range)", changed)
	}
	byCode := map[string][]string{}
	for _, iss := range res.Issues {
		byCode[iss.Code] = append(byCode[iss.Code], iss.Path)
	}
	for _, code := range []string{"canon-governed-change", "risk-governance", "risk-missing-tests"} {
		if len(byCode[code]) != 1 || byCode[code][0] != "store/store.go" {
			t.Errorf("%s on %v, want exactly store/store.go", code, byCode[code])
		}
	}
	if len(byCode["change-risk"]) != 1 {
		t.Errorf("want one change-risk headline, got %d", len(byCode["change-risk"]))
	}
	for code, paths := range byCode {
		for _, p := range paths {
			if p == "cache/cache.go" {
				t.Errorf("%s reported the staged cache/cache.go, which is outside the range", code)
			}
		}
	}
}

func governedDecisionFor(id, governed string) string {
	return "---\nschema_version: 1\nid: " + id + "\ntype: decision\n---\n\n# Decision " + id + "\n\n## Status\n\nAccepted\n\n## Context\n\nThe file " + governed + " must stay fast.\n\n## Decision\n\nWe SHALL keep it fast.\n\n## Consequences\n\nFast.\n"
}
