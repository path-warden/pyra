package hookctx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/testkit"
)

var update = flag.Bool("update", false, "rewrite golden hook outputs")

var fixedNow = time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)

const indexedRev = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func decision(id, status, body string) string {
	return `---
schema_version: 1
id: ` + id + `
type: decision
---

# Payments ` + id + `

## Status

` + status + `

## Context

` + body + `

## Decision

We SHALL keep it that way.

## Consequences

Fine.
`
}

// fixtureStore builds a store where src/pay.go is governed by one Accepted
// decision (and cited by a Proposed one, which must never be reported) and
// src/free.go is ungoverned.
func fixtureStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		".okf/config.yaml":                 config.Render(config.Default()),
		"canon/pay.md":                     decision("OKF-000000000PAY", "Accepted", "The file src/pay.go must round half-even."),
		"canon/draft.md":                   decision("OKF-00000000DRFT", "Proposed", "Maybe src/pay.go should change."),
		"canon/ledger.md":                  decision("OKF-0000000LEDGR", "Accepted", "The file src/ledger.go is append-only."),
		"src/pay.go":                       "package src\n",
		"src/free.go":                      "package src\n",
		"src/ledger.go":                    "package src\n",
		".pyra/intelligence/manifest.json": `{"schema":2,"revision":"` + indexedRev + `"}`,
	})
	return root
}

func fakeConfig(changed ...string) Config {
	return Config{
		Now:          func() time.Time { return fixedNow },
		ChangedFiles: func(context.Context, string) ([]string, error) { return changed, nil },
		LiveRevision: func(context.Context, string) string { return "2222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" },
		SessionKey:   func(string) string { return "fallback" },
	}
}

func fixture(t *testing.T, host Host, event Event, root, target string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", string(host)+"-"+string(event)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(data), "{{ROOT}}", filepath.ToSlash(root))
	return []byte(strings.ReplaceAll(s, "{{TARGET}}", target))
}

func invokeFixture(t *testing.T, host Host, event Event, root, target string, cfg Config) (string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	Invoke(context.Background(), Invocation{
		Host: string(host), Event: string(event),
		Stdin:  bytes.NewReader(fixture(t, host, event, root, target)),
		Stdout: &out, Stderr: &errb, Debug: true, Config: cfg,
	})
	return out.String(), errb.String()
}

func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name+".out")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s (run with -update): %v", path, err)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

var hosts = []Host{HostClaude, HostCodex, HostKiroCLI}

// TestGoldenPerHost pins the briefing and notice for every host: session
// start, a governed edit, an ungoverned edit (no output), and a repeated
// citation within the session (no output) (REQ-101–REQ-104, REQ-201–REQ-203).
func TestGoldenPerHost(t *testing.T) {
	testkit.WithNoNetwork(t)
	for _, host := range hosts {
		t.Run(string(host), func(t *testing.T) {
			root := fixtureStore(t)
			cfg := fakeConfig("src/free.go", "src/ledger.go", "src/pay.go")

			out, errs := invokeFixture(t, host, EventSessionStart, root, "", cfg)
			if errs != "" {
				t.Fatalf("session-start stderr: %s", errs)
			}
			assertGolden(t, string(host)+"-session-start", out)

			out, errs = invokeFixture(t, host, EventPreEdit, root, "src/pay.go", cfg)
			if errs != "" {
				t.Fatalf("pre-edit stderr: %s", errs)
			}
			assertGolden(t, string(host)+"-pre-edit-governed", out)

			if out, _ = invokeFixture(t, host, EventPreEdit, root, "src/free.go", cfg); out != "" {
				t.Errorf("ungoverned edit must emit nothing, got %q", out)
			}
			if out, _ = invokeFixture(t, host, EventPreEdit, root, "src/pay.go", cfg); out != "" {
				t.Errorf("repeated citation must emit nothing, got %q", out)
			}
			// A different governed file still gets its own (new) artifact.
			out, _ = invokeFixture(t, host, EventPreEdit, root, "src/ledger.go", cfg)
			if !strings.Contains(out, "OKF-0000000LEDGR") || strings.Contains(out, "OKF-000000000PAY") {
				t.Errorf("second governed file should cite only the new artifact, got %q", out)
			}
		})
	}
}

// TestOutputNeverDecides proves no rendered output carries a permission
// decision, a block decision, or a modified tool input (REQ-301).
func TestOutputNeverDecides(t *testing.T) {
	forbidden := []string{"permissionDecision", "permissionDecisionReason", "decision", "updatedInput", "tool_input", "continue", "stopReason"}
	for _, host := range hosts {
		for _, event := range []Event{EventSessionStart, EventPreEdit} {
			out := Render(host, event, Output{Text: "Canon governing a.go: OKF-1 Title"})
			if len(out) == 0 {
				t.Fatalf("%s %s: expected output", host, event)
			}
			if host == HostKiroCLI {
				if json.Valid(bytes.TrimSpace(out)) {
					t.Errorf("kiro-cli output should be plain text, got %s", out)
				}
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal(out, &obj); err != nil {
				t.Fatalf("%s %s: invalid JSON: %v", host, event, err)
			}
			if len(obj) != 1 || obj["hookSpecificOutput"] == nil {
				t.Errorf("%s %s: unexpected top-level keys %v", host, event, obj)
			}
			hso, _ := obj["hookSpecificOutput"].(map[string]any)
			if len(hso) != 2 || hso["additionalContext"] == nil || hso["hookEventName"] == nil {
				t.Errorf("%s %s: hookSpecificOutput must hold only hookEventName and additionalContext: %v", host, event, hso)
			}
			for _, key := range forbidden {
				if bytes.Contains(out, []byte(`"`+key+`"`)) {
					t.Errorf("%s %s: output carries %q: %s", host, event, key, out)
				}
			}
		}
		if out := Render(host, EventPreEdit, Output{}); out != nil {
			t.Errorf("%s: empty output must render nothing, got %q", host, out)
		}
	}
}

// TestTimeoutIsSilent uses a fake slow store to prove the deadline (REQ-303).
func TestTimeoutIsSilent(t *testing.T) {
	root := fixtureStore(t)
	cfg := fakeConfig("src/pay.go")
	cfg.LoadStore = func(root string, c config.Config) (*store.Store, error) {
		time.Sleep(2 * time.Second)
		return store.LoadCanon(root, c)
	}
	var out, errb bytes.Buffer
	started := time.Now()
	Invoke(context.Background(), Invocation{
		Host: "claude", Event: "session-start", Stdin: bytes.NewReader(fixture(t, HostClaude, EventSessionStart, root, "")),
		Stdout: &out, Stderr: &errb, Debug: true, Deadline: 100 * time.Millisecond, Config: cfg,
	})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("hook ran %s past a 100ms deadline", elapsed)
	}
	if out.Len() != 0 {
		t.Errorf("timed-out hook must emit nothing, got %q", out.String())
	}
	if !strings.Contains(errb.String(), "exceeded") {
		t.Errorf("debug stderr should report the timeout, got %q", errb.String())
	}
}

// TestPanicIsSilent proves an injected panic produces no output (REQ-302,
// REQ-304).
func TestPanicIsSilent(t *testing.T) {
	root := fixtureStore(t)
	cfg := fakeConfig()
	cfg.LoadStore = func(string, config.Config) (*store.Store, error) { panic("boom") }
	var out, errb bytes.Buffer
	Invoke(context.Background(), Invocation{
		Host: "codex", Event: "pre-edit", Stdin: bytes.NewReader(fixture(t, HostCodex, EventPreEdit, root, "src/pay.go")),
		Stdout: &out, Stderr: &errb, Debug: true, Config: cfg,
	})
	if out.Len() != 0 {
		t.Errorf("panicking hook must emit nothing, got %q", out.String())
	}
	if !strings.Contains(errb.String(), "panic: boom") {
		t.Errorf("debug stderr should report the panic, got %q", errb.String())
	}
}

// TestMalformedInputIsSilent covers bad payloads, hosts, and events.
func TestMalformedInputIsSilent(t *testing.T) {
	root := fixtureStore(t)
	cases := []struct{ host, event, stdin string }{
		{"claude", "pre-edit", "not json"},
		{"claude", "pre-edit", `{"cwd":"` + root + `","tool_input":{}}`},
		{"codex", "pre-edit", `{"cwd":"` + root + `","tool_input":"oops"}`},
		{"vim", "pre-edit", `{}`},
		{"claude", "post-edit", `{}`},
		{"kiro-cli", "session-start", `{"cwd":"` + t.TempDir() + `"}`}, // not a store
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		Invoke(context.Background(), Invocation{Host: c.host, Event: c.event, Stdin: strings.NewReader(c.stdin),
			Stdout: &out, Stderr: &errb, Config: fakeConfig()})
		if out.Len() != 0 {
			t.Errorf("%+v: expected no output, got %q", c, out.String())
		}
		if errb.Len() != 0 {
			t.Errorf("%+v: stderr must stay quiet without debug, got %q", c, errb.String())
		}
	}
}

func treeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, _ := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestOnlySessionStateIsWritten proves the hooks' only filesystem writes are
// session state under .pyra/intelligence/hooks (REQ-305).
func TestOnlySessionStateIsWritten(t *testing.T) {
	root := fixtureStore(t)
	before := treeDigest(t, root)
	cfg := fakeConfig("src/pay.go")
	for _, host := range hosts {
		invokeFixture(t, host, EventSessionStart, root, "", cfg)
		invokeFixture(t, host, EventPreEdit, root, "src/pay.go", cfg)
		invokeFixture(t, host, EventPreEdit, root, "src/free.go", cfg)
	}
	after := treeDigest(t, root)
	var changed []string
	for path, sum := range after {
		if before[path] != sum {
			changed = append(changed, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, path)
		}
	}
	sort.Strings(changed)
	if len(changed) != len(hosts) {
		t.Errorf("expected one session state file per host, got %v", changed)
	}
	for _, path := range changed {
		if !strings.HasPrefix(path, ".pyra/intelligence/hooks/") {
			t.Errorf("hook wrote outside session state: %s", path)
		}
	}
}

// TestDeterministicWithFixedState proves identical repository and session
// state yield byte-identical output (REQ-704).
func TestDeterministicWithFixedState(t *testing.T) {
	root := fixtureStore(t)
	cfg := fakeConfig("src/pay.go", "src/ledger.go")
	for _, host := range hosts {
		testkit.AssertDeterministic(t, func() []byte {
			out, _ := invokeFixture(t, host, EventSessionStart, root, "", cfg)
			return []byte(out)
		})
		testkit.AssertDeterministic(t, func() []byte {
			_ = os.RemoveAll(StateDir(root)) // fixed (empty) session state
			out, _ := invokeFixture(t, host, EventPreEdit, root, "src/pay.go", cfg)
			return []byte(out)
		})
	}
}

// TestBriefingTrimsWholeEntries proves the limit drops whole list entries
// (REQ-105) and notes how many were omitted.
func TestBriefingTrimsWholeEntries(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{".okf/config.yaml": config.Render(config.Default()) + "hooks:\n  briefing_max_chars: 260\n"}
	var changed []string
	for i := 0; i < 12; i++ {
		f := fmt.Sprintf("src/f%02d.go", i)
		files[fmt.Sprintf("canon/d%02d.md", i)] = decision(fmt.Sprintf("OKF-00000000D%03d", i), "Accepted", "The file "+f+" is governed.")
		files[f] = "package src\n"
		changed = append(changed, f)
	}
	testkit.WriteTree(t, root, files)
	if got := LoadConfig(root).BriefingMaxChars; got != 260 {
		t.Fatalf("briefing_max_chars = %d, want 260", got)
	}
	var out bytes.Buffer
	Invoke(context.Background(), Invocation{Host: "kiro-cli", Event: "session-start",
		Stdin: strings.NewReader(`{"cwd":"` + root + `"}`), Stdout: &out, Config: fakeConfig(changed...)})
	text := strings.TrimRight(out.String(), "\n")
	if len(text) > 260 {
		t.Errorf("briefing is %d chars, over the 260 limit:\n%s", len(text), text)
	}
	if !strings.HasPrefix(text, "Pyra index: absent\nAccepted Canon: 12\nGoverning Canon for changed files:\n- OKF-00000000D000 ") {
		t.Errorf("unexpected briefing head:\n%s", text)
	}
	if !strings.Contains(text, "more omitted") {
		t.Errorf("trimmed briefing should say entries were omitted:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "- OKF-") && !strings.HasSuffix(line, ".go)") {
			t.Errorf("entry was cut mid-line: %q", line)
		}
	}
	if def := LoadConfig(t.TempDir()).BriefingMaxChars; def != DefaultBriefingMaxChars {
		t.Errorf("default limit = %d, want %d", def, DefaultBriefingMaxChars)
	}
}

// TestSessionStatePruneAndFallbackKey covers pruning, the missing-session-ID
// key, and replacing a corrupt state file.
func TestSessionStatePruneAndFallbackKey(t *testing.T) {
	root := fixtureStore(t)
	old := filepath.Join(StateDir(root), "old.json")
	fresh := filepath.Join(StateDir(root), "fresh.json")
	testkit.WriteTree(t, root, map[string]string{
		".pyra/intelligence/hooks/old.json":      `{"schema_version":1,"cited":[]}`,
		".pyra/intelligence/hooks/fresh.json":    `{"schema_version":1,"cited":[]}`,
		".pyra/intelligence/hooks/fallback.json": `{corrupt`,
	})
	if err := os.Chtimes(old, fixedNow.Add(-8*24*time.Hour), fixedNow.Add(-8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(fresh, fixedNow.Add(-24*time.Hour), fixedNow.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Invoke(context.Background(), Invocation{Host: "claude", Event: "pre-edit",
		Stdin:  strings.NewReader(`{"cwd":"` + root + `","tool_input":{"file_path":"src/pay.go"}}`),
		Stdout: &out, Config: fakeConfig()})
	if !strings.Contains(out.String(), "OKF-000000000PAY") {
		t.Fatalf("expected a notice, got %q", out.String())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("state older than 7 days should be pruned")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("recent state must be kept")
	}
	st := loadState(root, "fallback")
	if len(st.Cited) != 1 || st.Cited[0] != "OKF-000000000PAY" || st.UpdatedAt != "2026-09-28T12:00:00Z" {
		t.Errorf("fallback-key state = %+v", st)
	}
}

func TestParseTargets(t *testing.T) {
	p, err := Parse(HostCodex, EventPreEdit, []byte(`{"tool_input":{"command":"*** Begin Patch\n*** Add File: b.go\n+x\n*** Update File: a.go\n*** Delete File: c.go\n*** End Patch"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.TargetPaths, ",") != "a.go,b.go" {
		t.Errorf("codex targets = %v", p.TargetPaths)
	}
	if _, err := Parse(HostKiroCLI, EventSessionStart, nil); err != nil {
		t.Errorf("empty session-start payload should parse: %v", err)
	}
	if got := stateFile("/r", "../../etc/passwd"); filepath.Dir(got) != StateDir("/r") {
		t.Errorf("unsafe session id escaped the state dir: %s", got)
	}
}

// TestTimedOutNoticeIsNotRecorded proves an artifact is recorded as cited
// only when its notice was emitted: a call that times out leaves no session
// state, and the next call still gets the notice (REQ-201, REQ-202, REQ-303).
func TestTimedOutNoticeIsNotRecorded(t *testing.T) {
	root := fixtureStore(t)
	slow := fakeConfig()
	slow.Now = func() time.Time { time.Sleep(300 * time.Millisecond); return fixedNow }
	var out bytes.Buffer
	Invoke(context.Background(), Invocation{Host: "claude", Event: "pre-edit",
		Stdin:  bytes.NewReader(fixture(t, HostClaude, EventPreEdit, root, "src/pay.go")),
		Stdout: &out, Deadline: 100 * time.Millisecond, Config: slow})
	time.Sleep(400 * time.Millisecond) // let the abandoned worker finish
	if out.Len() != 0 {
		t.Fatalf("timed-out call emitted %q", out.String())
	}
	if st := loadState(root, "sess-claude-1"); len(st.Cited) != 0 {
		t.Fatalf("timed-out call recorded %v as cited", st.Cited)
	}
	got, _ := invokeFixture(t, HostClaude, EventPreEdit, root, "src/pay.go", fakeConfig())
	if !strings.Contains(got, "OKF-000000000PAY") {
		t.Errorf("the next call must still cite the artifact, got %q", got)
	}
}

// TestLiveGitIsReadOnly runs the real git seams: the briefing lists untracked
// files, and neither .git/index nor any other repository file changes
// (REQ-104, REQ-305).
func TestLiveGitIsReadOnly(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := fixtureStore(t)
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "canon", ".okf", "src/free.go")
	git("commit", "-q", "-m", "seed")
	// src/pay.go and src/ledger.go stay untracked; touch a tracked file so
	// git status would want to refresh the index.
	past := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(root, "src", "free.go"), past, past)
	index := filepath.Join(root, ".git", "index")
	before, _ := os.Stat(index)
	sum := treeDigest(t, filepath.Join(root, ".git"))

	var out bytes.Buffer
	Invoke(context.Background(), Invocation{Host: "kiro-cli", Event: "session-start",
		Stdin: strings.NewReader(`{"cwd":"` + root + `"}`), Stdout: &out, Debug: true, Stderr: &out})
	if !strings.Contains(out.String(), "OKF-000000000PAY") || !strings.Contains(out.String(), "(src/pay.go)") {
		t.Errorf("the briefing must include governed untracked files:\n%s", out.String())
	}
	after, _ := os.Stat(index)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the session-start hook rewrote .git/index")
	}
	if got := treeDigest(t, filepath.Join(root, ".git")); len(got) != len(sum) {
		t.Error("the session-start hook changed the .git directory")
	}
}

// TestConcurrentNoticesMergeState proves a save merges with citations another
// hook recorded meanwhile, so parallel tool calls do not drop each other's.
func TestConcurrentNoticesMergeState(t *testing.T) {
	root := fixtureStore(t)
	st, err := store.LoadCanon(root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	cfg := fakeConfig().withDefaults()
	p := func(target string) Payload { return Payload{SessionID: "s", Cwd: root, TargetPaths: []string{target}} }
	a, err := preEdit(context.Background(), root, st, p("src/pay.go"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := preEdit(context.Background(), root, st, p("src/ledger.go"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if a.Text == "" || b.Text == "" {
		t.Fatal("both calls should emit a notice")
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(); err != nil { // loaded before a saved
		t.Fatal(err)
	}
	got := strings.Join(loadState(root, "s").Cited, ",")
	if !strings.Contains(got, "OKF-000000000PAY") || !strings.Contains(got, "OKF-0000000LEDGR") {
		t.Errorf("merged state = %s, want both artifacts", got)
	}
}

// TestNoticeTrimmedBeforeCiting proves artifacts dropped by the host length
// limit are not recorded as cited.
func TestNoticeTrimmedBeforeCiting(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{".okf/config.yaml": config.Render(config.Default())}
	var targets []string
	long := strings.Repeat("é", 400) // multi-byte: limits count characters
	for i := 0; i < 40; i++ {
		f := fmt.Sprintf("src/f%02d.go", i)
		files[fmt.Sprintf("canon/d%02d.md", i)] = strings.Replace(decision(fmt.Sprintf("OKF-00000000T%03d", i), "Accepted", "The file "+f+" is governed."), "# Payments", "# "+long, 1)
		files[f] = "package src\n"
		targets = append(targets, f)
	}
	testkit.WriteTree(t, root, files)
	st, err := store.LoadCanon(root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	out, err := preEdit(context.Background(), root, st, Payload{SessionID: "s", Cwd: root, TargetPaths: targets}, fakeConfig().withDefaults())
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(out.Text); n > hostContextLimit || n == 0 {
		t.Fatalf("notice is %d characters", n)
	}
	if err := out.Commit(); err != nil {
		t.Fatal(err)
	}
	cited := loadState(root, "s").Cited
	shown := strings.Count(out.Text, "Canon governing ")
	if len(cited) != shown || shown >= 40 {
		t.Errorf("cited %d artifacts but showed %d lines", len(cited), shown)
	}
	if string(Render(HostKiroCLI, EventPreEdit, out)) != out.Text+"\n" {
		t.Error("Render must not trim a notice that already fits")
	}
}

func TestParseCodexMove(t *testing.T) {
	p, err := Parse(HostCodex, EventPreEdit, []byte(`{"tool_input":{"command":"*** Begin Patch\n*** Update File: old.go\n*** Move to: new.go\n*** End Patch"}}`))
	if err != nil || strings.Join(p.TargetPaths, ",") != "new.go,old.go" {
		t.Errorf("targets = %v, %v", p.TargetPaths, err)
	}
	p, err = Parse(HostClaude, EventPreEdit, []byte(`{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"n.ipynb"}}`))
	if err != nil || strings.Join(p.TargetPaths, ",") != "n.ipynb" {
		t.Errorf("notebook targets = %v, %v", p.TargetPaths, err)
	}
}
