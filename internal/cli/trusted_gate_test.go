package cli

import (
	"testing"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/testkit"
	"github.com/chasedputnam/pyra/internal/trusted"
)

// TestCanonRefResolvesSymbolsAgainstTheChange: with --canon-ref, Canon comes
// from the trusted commit, but the symbols it cites resolve against the changed
// tree, so drift is measured against the change (OKF-GRGF6NN9NVWE REQ-107).
//
// Two cases make the test discriminating. Renaming the cited function must
// report drift, which resolving against the trusted commit would miss. Keeping
// it must not, which resolving against the temporary Canon directory, where no
// code exists, would get wrong.
func TestCanonRefResolvesSymbolsAgainstTheChange(t *testing.T) {
	for _, tc := range []struct {
		name      string
		changed   string
		wantDrift bool
	}{
		{"renamed", "package pkg\n\nfunc Renamed() {}\n", true},
		{"kept", "package pkg\n\nfunc Foo() { _ = 1 }\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testkit.HermeticGit(t)
			r := testkit.NewGitRepo(t)
			r.Commit("trusted", map[string]string{
				"pkg/x.go":   "package pkg\n\nfunc Foo() {}\n",
				"canon/d.md": "---\nschema_version: 1\nid: OKF-0000000TRS01\ntype: decision\n---\n\n# D\n\n## Status\n\nAccepted\n\n## Context\n\nGoverns `go:pkg/x.go#Foo@3`.\n\n## Decision\n\nWe SHALL keep Foo.\n\n## Consequences\n\nStable.\n",
			})
			r.Stage(map[string]string{"pkg/x.go": tc.changed})
			inputs, err := trusted.Resolve(r.Root, trusted.Source{CanonRef: "HEAD"})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = inputs.Cleanup() }()
			res, _, err := computeGateWith(r.Root, inputs, changegate.Source{Kind: changegate.SourceStaged}, true, false, changerisk.Options{})
			if err != nil {
				t.Fatal(err)
			}
			drift := false
			for _, iss := range res.Issues {
				drift = drift || iss.Code == changegate.CodeSymbolUnresolved
			}
			if drift != tc.wantDrift {
				t.Fatalf("drift = %v, want %v: %+v", drift, tc.wantDrift, res.Issues)
			}
		})
	}
}
