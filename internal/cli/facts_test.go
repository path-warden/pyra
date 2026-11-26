package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestFindingsCarryTypedFacts (REQ-403): on the Go compatibility fixture, each
// producer puts the details it knows in typed fields, and none of them reaches
// the gate's JSON.
func TestFindingsCarryTypedFacts(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	res, _, err := computeGate(root, config.Default(), changegate.Source{Kind: changegate.SourceStaged}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	byCode := map[string]*model.Facts{}
	for _, iss := range res.Issues {
		if iss.Code != "change-risk" && iss.Facts == nil {
			t.Errorf("%s has no facts", iss.Code)
			continue
		}
		byCode[iss.Code] = iss.Facts
	}
	for code, check := range map[string]func(*model.Facts) bool{
		"canon-governed-change":  func(f *model.Facts) bool { return f.File == "store/store.go" && f.Artifact == "OKF-0000000C0G01" },
		"risk-governance":        func(f *model.Facts) bool { return f.Artifact == "OKF-0000000C0G01" },
		"risk-missing-tests":     func(f *model.Facts) bool { return f.ExpectedTest == "store/store_test.go" },
		"risk-missing-cochanges": func(f *model.Facts) bool { return strings.Join(f.Partners, ",") == "store/config.go" },
		"risk-will-break": func(f *model.Facts) bool {
			return strings.Join(f.Dependents, ",") == "app/app.go,store/store_test.go" && f.Count == 2
		},
	} {
		if f := byCode[code]; f == nil || !check(f) {
			t.Errorf("%s facts = %+v", code, f)
		}
	}
	data, _ := json.Marshal(res)
	for _, field := range []string{"expected_test", "partners", "dependents", "Facts", "facts"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Errorf("gate JSON exposes %q; facts belong in the evidence document only", field)
		}
	}
}
