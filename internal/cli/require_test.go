package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/canon/gate"
	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/evidence"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/testkit"
)

var (
	sha1A = strings.Repeat("a", 40)
	sha1B = strings.Repeat("b", 40)
	sha2C = strings.Repeat("c", 64)
)

func payloadWith(extra string) string {
	return `{"schema": "pyra.require/v1", "repo": "/work/repo", "base": "` + sha1A + `", "head": "` + sha1B + `", "canon_ref": "` + sha2C + `"` + extra + `}`
}

// TestParseRequirePayload: a minimal and a full payload parse, with every
// optional field carried through.
func TestParseRequirePayload(t *testing.T) {
	p, err := parseRequirePayload([]byte(payloadWith("")))
	if err != nil {
		t.Fatal(err)
	}
	if p.Repo != "/work/repo" || p.Base != sha1A || p.Head != sha1B || p.CanonRef != sha2C || p.Config != nil || p.Plan != nil || p.Risk || p.HistoryRepo != nil {
		t.Errorf("minimal payload = %+v", p)
	}
	full := payloadWith(`, "config": "/policy/pyra.yaml", "plan": {"id": "OKF-0000000PLN02", "sha256": "` + strings.Repeat("0", 64) + `"}, "risk": true, "history_repo": "/opt/ae"`)
	p, err = parseRequirePayload([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	if *p.Config != "/policy/pyra.yaml" || p.Plan.ID != "OKF-0000000PLN02" || *p.Plan.SHA256 != strings.Repeat("0", 64) || !p.Risk || *p.HistoryRepo != "/opt/ae" {
		t.Errorf("full payload = %+v / %+v", p, *p.Plan)
	}
	if _, err := parseRequirePayload([]byte(payloadWith(`, "plan": {"id": "OKF-0000000PLN02"}`))); err != nil {
		t.Errorf("a plan without a digest was refused: %v", err)
	}
}

// TestParseRequirePayloadRefusesInvalid (REQ-1304): a field the schema does not
// define, and every other way a payload can be wrong, is refused.
func TestParseRequirePayloadRefusesInvalid(t *testing.T) {
	without := func(field string) string {
		all := map[string]string{"schema": `"pyra.require/v1"`, "repo": `"/r"`, "base": `"` + sha1A + `"`, "head": `"` + sha1B + `"`, "canon_ref": `"` + sha1A + `"`}
		var parts []string
		for _, k := range []string{"schema", "repo", "base", "head", "canon_ref"} {
			if k != field {
				parts = append(parts, `"`+k+`": `+all[k])
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	for _, c := range []struct{ name, doc, want string }{
		{"unknown field", payloadWith(`, "evidence": "/tmp/e.json"`), `unknown field "evidence"`},
		{"unknown plan field", payloadWith(`, "plan": {"id": "OKF-1", "grounding": "all"}`), `payload.plan: unknown field "grounding"`},
		{"differently cased key", payloadWith(`, "Risk": true`), `unknown field "Risk"`},
		{"repeated key", payloadWith(`, "risk": true, "risk": false`), `"risk" appears twice`},
		{"data after the payload", payloadWith("") + " {}", "data after the document"},
		{"not an object", `[]`, "want an object"},
		{"missing schema", without("schema"), `missing field "schema"`},
		{"missing repo", without("repo"), `missing field "repo"`},
		{"missing base", without("base"), `missing field "base"`},
		{"missing head", without("head"), `missing field "head"`},
		{"missing canon_ref", without("canon_ref"), `missing field "canon_ref"`},
		{"plan without an id", payloadWith(`, "plan": {"sha256": "x"}`), `missing field "id"`},
		{"risk as a string", payloadWith(`, "risk": "true"`), "payload.risk: want true or false"},
		{"null config", payloadWith(`, "config": null`), "payload.config: want a string"},
		{"wrong schema", strings.Replace(payloadWith(""), "pyra.require/v1", "pyra.require/v2", 1), "schema is"},
		{"empty repo", strings.Replace(payloadWith(""), "/work/repo", "", 1), "repo is empty"},
		{"branch as base", strings.Replace(payloadWith(""), sha1A, "main", 1), `base "main" is not a full commit ID`},
		{"short head", strings.Replace(payloadWith(""), sha1B, sha1B[:12], 1), "head"},
		{"uppercase canon_ref", strings.Replace(payloadWith(""), sha2C, strings.ToUpper(sha2C), 1), "canon_ref"},
		{"41-digit base", strings.Replace(payloadWith(""), sha1A, sha1A+"a", 1), "base"},
		{"empty config", payloadWith(`, "config": ""`), "config is empty"},
		{"empty plan id", payloadWith(`, "plan": {"id": ""}`), "plan.id is empty"},
		{"empty plan digest", payloadWith(`, "plan": {"id": "OKF-1", "sha256": ""}`), "plan.sha256 is empty"},
		{"empty history repo", payloadWith(`, "risk": true, "history_repo": ""`), "history_repo is empty"},
		{"history repo without risk", payloadWith(`, "history_repo": "/opt/ae"`), "history_repo needs risk"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseRequirePayload([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one containing %q", err, c.want)
			}
		})
	}
}

// TestLoadRequirePayload names the file in its error and bounds its size.
func TestLoadRequirePayload(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "payload.json")
	if err := os.WriteFile(p, []byte(payloadWith("")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRequirePayload(p); err != nil {
		t.Fatal(err)
	}
	old := maxPayloadBytes
	t.Cleanup(func() { maxPayloadBytes = old })
	maxPayloadBytes = 16
	if _, err := loadRequirePayload(p); err == nil || !strings.Contains(err.Error(), "larger than 16 bytes") || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want one naming %s as larger than 16 bytes", err, p)
	}
}

// TestVerdictOf (REQ-1301): each distinct blocking code once, sorted;
// advisory codes left out; and the result_sha256 of the evidence document.
func TestVerdictOf(t *testing.T) {
	res := gate.Result{Blocking: 3, Advisory: 1, Issues: []model.Issue{
		{Code: "plan-digest-mismatch", Severity: model.SeverityError},
		{Code: "change-outside-plan", Severity: model.SeverityError, Path: "b.go"},
		{Code: "canon-governed-change", Severity: model.SeverityWarning},
		{Code: "change-outside-plan", Severity: model.SeverityError, Path: "c.go"},
	}}
	v, err := verdictOf(res)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pass || !reflect.DeepEqual(v.Blocking, []string{"change-outside-plan", "plan-digest-mismatch"}) {
		t.Errorf("verdict = %+v", v)
	}
	doc, err := evidence.Build(evidence.Inputs{Result: res, ChangedFiles: -1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), `"result_sha256": "`+v.ResultSHA256+`"`) {
		t.Errorf("result_sha256 %s is not the evidence document's:\n%s", v.ResultSHA256, doc)
	}

	pass, err := verdictOf(gate.Result{Advisory: 1, Issues: []model.Issue{{Code: "canon-governed-change", Severity: model.SeverityWarning}}})
	if err != nil {
		t.Fatal(err)
	}
	line, err := evidence.Canonical(pass, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"blocking":[],"pass":true,"result_sha256":"` + pass.ResultSHA256 + `"}` + "\n"; string(line) != want {
		t.Errorf("passing verdict = %s, want %s", line, want)
	}
}

// TestRequireForcesReadOnly (REQ-1301): the run is read-only whether or not
// --read-only is given.
func TestRequireForcesReadOnly(t *testing.T) {
	testkit.HermeticGit(t)
	t.Cleanup(func() { statepath.SetReadOnly(false) })
	r := testkit.NewGitRepo(t)
	base := r.Commit("seed", map[string]string{"a.go": "package a\n"})
	head := r.Commit("change", map[string]string{"a.go": "package a // b\n"})
	p := filepath.Join(t.TempDir(), "payload.json")
	body := `{"schema": "pyra.require/v1", "repo": "` + r.Root + `", "base": "` + base + `", "head": "` + head + `", "canon_ref": "` + base + `"}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	resetFlags(t, requireCmd)
	out := runCompat(t, []string{"require", "--payload", p})
	if !strings.Contains(out, `"pass":true`) {
		t.Fatalf("verdict = %q, want a pass", out)
	}
	if !statepath.ReadOnly() {
		t.Error("require ran without read-only mode")
	}
	// Its deadline does not outlive the run.
	if _, err := (gitexec.Runner{Dir: r.Root}).Output("rev-parse", "HEAD"); err != nil {
		t.Errorf("a git command after require failed: %v", err)
	}

	// A run that leaves a temporary path prints no verdict.
	old := leftoverCheck
	t.Cleanup(func() { leftoverCheck = old })
	leftoverCheck = func([]string) bool { return true }
	resetFlags(t, requireCmd)
	resetFlags(t, rootCmd)
	rootCmd.SetArgs([]string{"require", "--payload", p})
	var err error
	out = captureStdout(t, func() { err = rootCmd.Execute() })
	if !errors.Is(err, errRequireLeftovers) || out != "" {
		t.Errorf("with a leftover: err = %v, stdout %q; want errRequireLeftovers and no verdict", err, out)
	}
}

// TestLeftoverSince: a temporary path the run leaves withholds the verdict,
// and one that was already left when the run started does not.
func TestLeftoverSince(t *testing.T) {
	dir, err := statepath.MkdirTemp("", "pyra-require-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = statepath.RemoveAll(dir) })
	if !leftoverSince(nil) {
		t.Error("a new leftover was not reported")
	}
	if leftoverSince(statepath.Leftovers()) {
		t.Error("a leftover from before the run was reported")
	}
}
