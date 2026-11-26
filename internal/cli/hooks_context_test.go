package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/hooks"
)

func runHooksCtxT(t *testing.T, run func(*cobra.Command, []string) error, store string, flags map[string]string) string {
	t.Helper()
	c := newHooksSubCmd(run)
	c.Flags().Bool("codex", false, "")
	c.Flags().Bool("context", false, "")
	flags["store"] = store
	for k, v := range flags {
		if err := c.Flags().Set(k, v); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	old, oldColor := os.Stdout, color.Output
	r, w, _ := os.Pipe()
	os.Stdout, color.Output = w, w
	err := run(c, nil)
	_ = w.Close()
	os.Stdout, color.Output = old, oldColor
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	return buf.String()
}

// TestHooksInstallContextOptIn proves plain install adds no context hooks,
// --context adds only context hooks, and status reports both separately
// (OKF-6XT62SP2VB99 REQ-306, REQ-307, REQ-309).
func TestHooksInstallContextOptIn(t *testing.T) {
	dir := hooksStore(t)
	for _, d := range []string{".claude", ".codex"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	runHooksCtxT(t, runHooksInstall, dir, map[string]string{"claude": "true", "codex": "true"})
	for _, p := range []string{".claude/settings.json", ".codex/hooks.json"} {
		body, _ := os.ReadFile(filepath.Join(dir, p))
		if strings.Contains(string(body), hooks.ContextMarker) {
			t.Errorf("%s: install without --context added context hooks", p)
		}
	}
	status := runHooksCtxT(t, runHooksStatus, dir, map[string]string{})
	for _, want := range []string{"claude    gate    present", "claude    context absent", "codex     context absent", "kiro-cli  context absent"} {
		if !strings.Contains(status, want) {
			t.Errorf("status missing %q:\n%s", want, status)
		}
	}
	gateBefore, _ := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))

	out := runHooksCtxT(t, runHooksInstall, dir, map[string]string{"all": "true", "context": "true"})
	for _, want := range []string{"git       skipped", "kiro-ide  skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("--context should skip surfaces without context hooks (%q):\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
		t.Error("--context must not install gate hooks")
	}
	var obj map[string]any
	body, _ := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatal(err)
	}
	var before map[string]any
	_ = json.Unmarshal(gateBefore, &before)
	gb, _ := json.Marshal(before["hooks"].(map[string]any)["PostToolUse"])
	ga, _ := json.Marshal(obj["hooks"].(map[string]any)["PostToolUse"])
	if string(gb) != string(ga) {
		t.Errorf("context install changed the gate entry:\n%s\n%s", gb, ga)
	}
	status = runHooksCtxT(t, runHooksStatus, dir, map[string]string{})
	for _, want := range []string{"claude    gate    present", "claude    context present", "codex     context present", "kiro-cli  context present"} {
		if !strings.Contains(status, want) {
			t.Errorf("status missing %q:\n%s", want, status)
		}
	}

	runHooksCtxT(t, runHooksUninstall, dir, map[string]string{"all": "true"})
	for _, p := range []string{".claude/settings.json", ".codex/hooks.json", ".kiro/agents/pyra.json"} {
		body, _ := os.ReadFile(filepath.Join(dir, p))
		if strings.Contains(string(body), hooks.ManagedMarker) {
			t.Errorf("%s: uninstall left pyra entries:\n%s", p, body)
		}
	}
}

// TestInitContextHooks proves `pyra init --context-hooks` installs context
// hooks for the selected agents, and plain init does not.
func TestInitContextHooks(t *testing.T) {
	plain := t.TempDir()
	if err := runInitT(t, []string{plain}, map[string]string{"quiet": "true"}, map[string][]string{"agent": {"claude"}}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(plain, ".claude", "settings.json"))
	if !strings.Contains(string(body), "pyra gate") || strings.Contains(string(body), hooks.ContextMarker) {
		t.Errorf("plain init should install only the gate:\n%s", body)
	}

	dir := t.TempDir()
	if err := runInitT(t, []string{dir}, map[string]string{"quiet": "true", "context-hooks": "true"},
		map[string][]string{"agent": {"claude", "codex"}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".claude/settings.json", ".codex/hooks.json"} {
		body, _ := os.ReadFile(filepath.Join(dir, p))
		for _, want := range []string{"pyra gate", "pyra hooks run session-start", "pyra hooks run pre-edit"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s missing %q:\n%s", p, want, body)
			}
		}
	}
	if err := runInitT(t, []string{t.TempDir()}, map[string]string{"agents-only": "true", "context-hooks": "true"},
		map[string][]string{"agent": {"claude"}}); err == nil {
		t.Error("--context-hooks with --agents-only must be rejected")
	}
}

// TestHooksRunEndToEnd runs the hidden command against a real git repository:
// the briefing cites the governing Canon of a changed file, the pre-edit notice
// fires once per session, and failures exit 0 silently.
func TestHooksRunEndToEnd(t *testing.T) {
	root := t.TempDir()
	writeGateFile(t, root, ".okf/config.yaml", config.Render(config.Default()))
	writeGateFile(t, root, "canon/d.md", governedDecision("OKF-000000000AAA"))
	writeGateFile(t, root, "internal/cache/store.go", "package cache\n")
	gitCmd(t, root, "init")
	gitCmd(t, root, "add", ".")
	gitCmd(t, root, "commit", "-m", "init")
	writeGateFile(t, root, "internal/cache/store.go", "package cache\n\nfunc Put() {}\n")

	run := func(event, host, stdin string) string {
		c := &cobra.Command{RunE: runHooksRun}
		c.Flags().String("host", "", "")
		_ = c.Flags().Set("host", host)
		oldIn, oldOut := os.Stdin, os.Stdout
		inR, inW, _ := os.Pipe()
		outR, outW, _ := os.Pipe()
		os.Stdin, os.Stdout = inR, outW
		go func() { _, _ = io.WriteString(inW, stdin); _ = inW.Close() }()
		if err := runHooksRun(c, []string{event}); err != nil {
			t.Errorf("hooks run must never fail: %v", err)
		}
		_ = outW.Close()
		os.Stdin, os.Stdout = oldIn, oldOut
		b, _ := io.ReadAll(outR)
		return string(b)
	}

	brief := run("session-start", "kiro-cli", `{"hook_event_name":"agentSpawn","cwd":"`+root+`","session_id":"s1"}`)
	for _, want := range []string{"Pyra index: absent", "Accepted Canon: 1", "- OKF-000000000AAA Cache Decision (internal/cache/store.go)"} {
		if !strings.Contains(brief, want) {
			t.Errorf("briefing missing %q:\n%s", want, brief)
		}
	}
	pre := `{"session_id":"s1","cwd":"` + root + `","tool_name":"Write","tool_input":{"file_path":"internal/cache/store.go"}}`
	notice := run("pre-edit", "claude", pre)
	if !strings.Contains(notice, `"additionalContext":"Canon governing internal/cache/store.go: OKF-000000000AAA Cache Decision"`) {
		t.Errorf("unexpected notice: %s", notice)
	}
	if again := run("pre-edit", "claude", pre); again != "" {
		t.Errorf("repeat citation must be silent, got %s", again)
	}
	if bad := run("pre-edit", "nope", "{"); bad != "" {
		t.Errorf("bad input must be silent, got %s", bad)
	}
}

func TestParseHookArgsLenient(t *testing.T) {
	flag := "--ho" + "st"
	cases := map[string][2]string{
		"pre-edit " + flag + " claude":      {"pre-edit", "claude"},
		flag + "=codex session-start":       {"session-start", "codex"},
		"pre-edit " + flag:                  {"pre-edit", ""},
		"pre-edit --bogus x " + flag + " k": {"pre-edit", "k"},
		"":                                  {"", ""},
	}
	for in, want := range cases {
		ev, h := parseHookArgs(strings.Fields(in))
		if ev != want[0] || h != want[1] {
			t.Errorf("%q → %q %q, want %q %q", in, ev, h, want[0], want[1])
		}
	}
}
