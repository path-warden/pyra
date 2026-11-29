package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/rulecatalog"
)

func TestRulesJSON(t *testing.T) {
	resetFlags(t, rulesCmd)
	out := runCompat(t, []string{"rules", "--json"})
	var got struct {
		Version string             `json:"version"`
		Rules   []rulecatalog.Rule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("rules --json is not JSON: %v\n%s", err, out)
	}
	if got.Version != rulecatalog.Version || len(got.Rules) != len(rulecatalog.All()) {
		t.Fatalf("rules --json: version %q with %d rules, want %q with %d", got.Version, len(got.Rules), rulecatalog.Version, len(rulecatalog.All()))
	}
}

// TestGoldenCodesAreCatalogued cross-checks the catalog against real output:
// every code in the gate and change-risk goldens is listed, with the severity
// the gate gave it under the default policy (REQ-401, REQ-402). Intelligence
// API error codes, such as the index_too_old refusal that an MCP golden pins,
// are a separate namespace (design 3.6) and are not rules.
func TestGoldenCodesAreCatalogued(t *testing.T) {
	pair := regexp.MustCompile(`"severity": "(error|warning)",\s*"code": "([^"]+)"`)
	code := regexp.MustCompile(`"(?:code|Code)": "([^"]+)"`)
	notRules := map[string]bool{intelligence.CodeIndexTooOld: true}
	checked := 0
	for _, dir := range []string{"testdata/compat-golden", "testdata/gate-golden", "../mcp/testdata/compat-golden"} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(p) != ".json" {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range code.FindAllSubmatch(data, -1) {
				if notRules[string(m[1])] {
					continue
				}
				checked++
				if _, ok := rulecatalog.Lookup(string(m[1])); !ok {
					t.Errorf("%s: code %q is not in the rule catalog", p, m[1])
				}
			}
			for _, m := range pair.FindAllSubmatch(data, -1) {
				if r, _ := rulecatalog.Lookup(string(m[2])); r.DefaultSeverity != string(m[1]) {
					t.Errorf("%s: %s has severity %s, the catalog says %s", p, m[2], m[1], r.DefaultSeverity)
				}
			}
			return nil
		})
	}
	if checked == 0 {
		t.Fatal("no codes found in the goldens; the scan is broken")
	}
}
