package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fatih/color"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/evidence"
	"github.com/chasedputnam/pyra/internal/rulecatalog"
	"github.com/chasedputnam/pyra/internal/testkit"
)

type evidenceDoc struct {
	Schema             string `json:"schema"`
	RuleCatalogVersion string `json:"rule_catalog_version"`
	Pyra               struct {
		Version      string `json:"version"`
		BinarySHA256 string `json:"binary_sha256"`
	} `json:"pyra"`
	EvaluationTime *string `json:"evaluation_time"`
	Inputs         struct {
		Config struct{ From, SHA256 string } `json:"config"`
		Canon  struct {
			From, Ref, SHA256 string
			Artifacts         int `json:"artifacts"`
		} `json:"canon"`
		History *struct {
			Source  string `json:"source"`
			Shallow bool   `json:"shallow"`
			Partial bool   `json:"partial"`
			Sampled int    `json:"sampled"`
		} `json:"history"`
		Flags struct{ Risk bool } `json:"flags"`
	} `json:"inputs"`
	Subject struct {
		Kind, Base, Head string
		DiffSHA256       string `json:"diff_sha256"`
		ChangedFiles     int    `json:"changed_files"`
	} `json:"subject"`
	Coverage struct {
		Unparsed []string `json:"unparsed"`
	} `json:"coverage"`
	Result       json.RawMessage `json:"result"`
	ResultSHA256 string          `json:"result_sha256"`
}

func readEvidence(t *testing.T, path string) (evidenceDoc, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc evidenceDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("evidence is not JSON: %v\n%s", err, data)
	}
	return doc, data
}

// TestEvidenceDocument (REQ-302 to REQ-307, REQ-404, REQ-505).
func TestEvidenceDocument(t *testing.T) {
	testkit.HermeticGit(t)
	noColor := color.NoColor
	color.NoColor = true
	t.Cleanup(func() { color.NoColor = noColor })
	root := testkit.CompatGoRepo(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")

	stdout := runCompat(t, []string{"gate", root, "--diff", "--risk", "--json", "--evidence", first})
	_ = runCompat(t, []string{"gate", root, "--diff", "--risk", "--json", "--evidence", second})

	// Standard output is exactly what it was without --evidence (REQ-302).
	compareCompatGolden(t, filepath.Join("testdata", "compat-golden", "go", "gate-diff-risk.json"),
		testkit.RoundLongFloats(normalizeGateRoot(root, []byte(stdout))))

	doc, data := readEvidence(t, first)
	if other, _ := os.ReadFile(second); !bytes.Equal(data, other) {
		t.Fatal("two runs on identical inputs wrote different evidence (REQ-306)")
	}
	if doc.Schema != evidence.Schema || doc.RuleCatalogVersion != rulecatalog.Version || doc.Pyra.BinarySHA256 == "" || doc.Pyra.Version == "" {
		t.Errorf("header = %+v / %+v", doc.Schema, doc.Pyra)
	}
	if doc.EvaluationTime != nil {
		t.Errorf("evaluation_time = %q, want it omitted without --evaluation-time (REQ-305)", *doc.EvaluationTime)
	}
	if doc.Inputs.Config.From != "default" || doc.Inputs.Config.SHA256 != "" {
		t.Errorf("config = %+v, want the default with no digest", doc.Inputs.Config)
	}
	if doc.Inputs.Canon.From != "worktree" || len(doc.Inputs.Canon.SHA256) != 64 || doc.Inputs.Canon.Artifacts != 1 {
		t.Errorf("canon = %+v", doc.Inputs.Canon)
	}
	if h := doc.Inputs.History; h == nil || h.Source != "store" || h.Shallow || h.Partial || h.Sampled < 20 || !doc.Inputs.Flags.Risk {
		t.Errorf("history = %+v, risk flag %v", h, doc.Inputs.Flags.Risk)
	}
	head := testkit.OpenGitRepo(t, root).Git("rev-parse", "HEAD")
	if s := doc.Subject; s.Kind != "staged" || s.Base != head || s.Head != "" || len(s.DiffSHA256) != 64 || s.ChangedFiles != 1 {
		t.Errorf("subject = %+v, want staged on %s", s, head)
	}
	if doc.Coverage.Unparsed == nil || len(doc.Coverage.Unparsed) != 0 {
		t.Errorf("coverage.unparsed = %q, want an empty list for a changed Go file (REQ-1204)", doc.Coverage.Unparsed)
	}

	// result_sha256 is the SHA-256 of the result section's compact canonical
	// form (REQ-307), so a consumer can recompute it.
	var section any
	if err := json.Unmarshal(doc.Result, &section); err != nil {
		t.Fatal(err)
	}
	compact, err := evidence.Canonical(section, false)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(bytes.TrimSuffix(compact, []byte("\n"))); hex.EncodeToString(sum[:]) != doc.ResultSHA256 {
		t.Error("result_sha256 does not match the result section")
	}
	for _, want := range []string{`"expected_test": "store/store_test.go"`, `"partners": [`, `"artifact": "OKF-0000000C0G01"`} {
		if !strings.Contains(string(doc.Result), want) {
			t.Errorf("result lacks the typed fact %s", want)
		}
	}

	// The diff digest is reproducible with the documented command (REQ-304).
	cmd := exec.Command("git", changegate.CanonicalDiffArgs("staged")...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(out); hex.EncodeToString(sum[:]) != doc.Subject.DiffSHA256 {
		t.Error("the documented canonical diff command does not reproduce diff_sha256")
	}

	// --evaluation-time is recorded verbatim.
	timed := filepath.Join(dir, "timed.json")
	_ = runCompat(t, []string{"gate", root, "--diff", "--risk", "--json", "--evidence", timed, "--evaluation-time", "2026-11-27T09:30:00+01:00"})
	if doc, _ := readEvidence(t, timed); doc.EvaluationTime == nil || *doc.EvaluationTime != "2026-11-27T09:30:00+01:00" {
		t.Errorf("evaluation_time = %v, want the given value verbatim", doc.EvaluationTime)
	}
}

// TestEvidenceCanonDigestIsTheSameFromTheTreeAndTheCommit: the canonical
// Canon digest does not depend on where the Canon was read (design 4.2).
func TestEvidenceCanonDigestIsTheSameFromTheTreeAndTheCommit(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatJavaGradleRepo(t)
	dir := t.TempDir()
	tree, commit := filepath.Join(dir, "tree.json"), filepath.Join(dir, "commit.json")
	_ = runCompat(t, []string{"gate", root, "--diff", "--json", "--evidence", tree})
	_ = runCompat(t, []string{"gate", root, "--diff", "--json", "--evidence", commit, "--canon-ref", "HEAD", "--read-only"})
	a, _ := readEvidence(t, tree)
	b, _ := readEvidence(t, commit)
	if a.Inputs.Canon.SHA256 != b.Inputs.Canon.SHA256 || a.Inputs.Canon.Artifacts != b.Inputs.Canon.Artifacts {
		t.Fatalf("canon digest from the tree %+v differs from the commit %+v", a.Inputs.Canon, b.Inputs.Canon)
	}
	if b.Inputs.Canon.From != "commit" || b.Inputs.Canon.Ref == "" || b.Inputs.Config.From != "default" {
		t.Errorf("commit inputs = %+v / %+v", b.Inputs.Canon, b.Inputs.Config)
	}
	if a.Inputs.History != nil || a.Inputs.Flags.Risk {
		t.Error("history must be absent without --risk")
	}
	// Editing a Canon file in the tree changes the tree's digest only.
	decision, err := os.ReadFile(filepath.Join(root, "canon", "store.md"))
	if err != nil {
		t.Fatal(err)
	}
	// A valid edit: an invalid one would be a blocking finding, and the gate
	// would end the test binary with os.Exit(1).
	testkit.OpenGitRepo(t, root).Write(map[string]string{"canon/store.md": strings.Replace(string(decision), "Reads stay fast.", "Reads stay quick.", 1)})
	edited := filepath.Join(dir, "edited.json")
	_ = runCompat(t, []string{"gate", root, "--json", "--evidence", edited})
	if c, _ := readEvidence(t, edited); c.Inputs.Canon.SHA256 == a.Inputs.Canon.SHA256 {
		t.Error("an edited Canon file did not change the digest")
	}
}

// TestUnparsedFiles (REQ-1204): coverage.unparsed is every changed file that
// no grammar parses and no analyzer fact describes, sorted, documentation and
// configuration included. Content decides an extensionless file, and a file
// that is not in the working tree is judged by its name.
func TestUnparsedFiles(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"scripts/deploy": "#!/usr/bin/env bash\necho hi\n",
		"gradlew":        "exec java -jar wrapper.jar\n",
		"inc/x.h":        "int f(void);\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	facts, err := changerisk.ParseAnalyzerFacts([]byte(`{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [{"path": "server/x.k", "language": "k"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	changed := []string{"server/y.k", "server/x.k", "README.md", "store/a.go", "scripts/deploy", "gradlew", "app/b.rb", "inc/x.h", "deleted.py", "gone", ".okf/config.yaml"}
	noFacts := []string{".okf/config.yaml", "README.md", "app/b.rb", "gone", "gradlew", "server/x.k", "server/y.k"}
	if got := unparsedFiles(root, changed, nil); !reflect.DeepEqual(got, noFacts) {
		t.Errorf("without facts: %q, want %q", got, noFacts)
	}
	withFacts := []string{".okf/config.yaml", "README.md", "app/b.rb", "gone", "gradlew", "server/y.k"}
	if got := unparsedFiles(root, changed, facts); !reflect.DeepEqual(got, withFacts) {
		t.Errorf("with facts for server/x.k: %q, want %q", got, withFacts)
	}
}

// TestEvidenceCoverageUnparsed (REQ-1204): a gate run records its unparsed
// changed files in the evidence, less those that --analyzer-facts describes.
// The flag needs only --evidence for that; without --risk it changes nothing
// else.
func TestEvidenceCoverageUnparsed(t *testing.T) {
	testkit.HermeticGit(t)
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{".gitignore": ".pyra/\n", "a.go": "package a\n", "server/y.k": "g: { 1 }\n"})
	r.Stage(map[string]string{"a.go": "package a\n\nfunc A() {}\n", "server/y.k": "g: { 2 }\n", "README.md": "# a\n"})
	dir := t.TempDir()
	facts := filepath.Join(dir, "facts.json")
	if err := os.WriteFile(facts, []byte(`{"schema": "pyra.analyzer-facts/v1", "analyzer": "krust", "files": [{"path": "server/y.k", "language": "k"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plain, covered := filepath.Join(dir, "plain.json"), filepath.Join(dir, "covered.json")
	plainOut := runCompat(t, []string{"gate", r.Root, "--diff", "--json", "--evidence", plain})
	coveredOut := runCompat(t, []string{"gate", r.Root, "--diff", "--json", "--evidence", covered, "--analyzer-facts", facts})
	if plainOut != coveredOut {
		t.Errorf("--analyzer-facts without --risk changed the gate's output:\n%s\n%s", plainOut, coveredOut)
	}
	for _, c := range []struct {
		path string
		want []string
	}{
		{plain, []string{"README.md", "server/y.k"}},
		{covered, []string{"README.md"}},
	} {
		if doc, _ := readEvidence(t, c.path); !reflect.DeepEqual(doc.Coverage.Unparsed, c.want) {
			t.Errorf("%s: coverage.unparsed = %q, want %q", filepath.Base(c.path), doc.Coverage.Unparsed, c.want)
		}
	}
}
