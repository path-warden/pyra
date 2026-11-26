package hooks

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/config"
)

var updateGate = flag.Bool("update", false, "rewrite gate hook entry goldens")

type contextHost struct {
	name      string
	installer interface {
		Installer
		ContextInstaller
	}
	path     func(Context) string
	gateKey  string
	ctxKeys  []string
	commands func(any) []string
	// unrelated is a pre-existing config with foreign hooks on every event.
	unrelated string
}

func contextHosts() []contextHost {
	nestedForeign := `{"model":"x","hooks":{` +
		`"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo post"}]}],` +
		`"SessionStart":[{"hooks":[{"type":"command","command":"echo start"}]}],` +
		`"PreToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"echo pre"}]}]}}`
	return []contextHost{
		{name: "claude", installer: claudeInstaller{}, path: claudePath, gateKey: "PostToolUse",
			ctxKeys: []string{"SessionStart", "PreToolUse"}, commands: nestedCommands, unrelated: nestedForeign},
		{name: "codex", installer: codexInstaller{}, path: codexPath, gateKey: "PostToolUse",
			ctxKeys: []string{"SessionStart", "PreToolUse"}, commands: nestedCommands, unrelated: nestedForeign},
		{name: "kiro-cli", installer: kiroCLIInstaller{},
			path:    func(c Context) string { return filepath.Join(c.StoreRoot, ".kiro", "agents", "dev.json") },
			gateKey: "postToolUse", ctxKeys: []string{"agentSpawn"}, commands: flatCommands,
			unrelated: `{"name":"dev","tools":["*"],"hooks":{` +
				`"postToolUse":[{"matcher":"shell","command":"echo post"}],` +
				`"agentSpawn":[{"command":"echo start"}],` +
				`"preToolUse":[{"matcher":"fs_write","command":"echo pre"}]}}`},
	}
}

func hostCtx(t *testing.T, h contextHost) Context {
	t.Helper()
	ctx := Context{StoreRoot: t.TempDir(), Config: config.Default()}
	p := h.path(ctx)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(h.unrelated), 0o644); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func eventEntries(t *testing.T, path, key string) []any {
	t.Helper()
	obj, err := readJSONObject(path)
	if err != nil {
		t.Fatal(err)
	}
	return asArray(asObject(obj["hooks"])[key])
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// TestGateEntriesUnchangedByContextHooks pins each host's gate entry as a
// golden and proves context install, reinstall, and status leave it
// byte-identical (OKF-6XT62SP2VB99 REQ-307, REQ-703).
func TestGateEntriesUnchangedByContextHooks(t *testing.T) {
	for _, h := range contextHosts() {
		t.Run(h.name, func(t *testing.T) {
			ctx := hostCtx(t, h)
			if _, err := h.installer.Install(ctx); err != nil {
				t.Fatal(err)
			}
			gate := marshal(t, eventEntries(t, h.path(ctx), h.gateKey))
			golden := filepath.Join("testdata", "gate", h.name+".json")
			if *updateGate {
				_ = os.MkdirAll(filepath.Dir(golden), 0o755)
				if err := os.WriteFile(golden, []byte(gate), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read %s (run with -update): %v", golden, err)
			}
			if gate != string(want) {
				t.Fatalf("gate entries differ from golden:\n%s\nwant:\n%s", gate, want)
			}
			for i := 0; i < 2; i++ {
				if _, err := h.installer.InstallContext(ctx); err != nil {
					t.Fatal(err)
				}
				if got := marshal(t, eventEntries(t, h.path(ctx), h.gateKey)); got != string(want) {
					t.Fatalf("context install #%d changed gate entries:\n%s", i+1, got)
				}
			}
			// Reinstalling the gate does not disturb context entries either.
			if _, err := h.installer.Install(ctx); err != nil {
				t.Fatal(err)
			}
			if st, _ := h.installer.ContextStatus(ctx); st.Action != ActionPresent {
				t.Errorf("context status after gate reinstall = %s", st.Action)
			}
		})
	}
}

// TestContextInstallIdempotentAndUninstall covers idempotency, unrelated hook
// preservation, opt-in install, and uninstall of both markers (REQ-306–REQ-308).
func TestContextInstallIdempotentAndUninstall(t *testing.T) {
	for _, h := range contextHosts() {
		t.Run(h.name, func(t *testing.T) {
			ctx := hostCtx(t, h)
			path := h.path(ctx)
			if _, err := h.installer.Install(ctx); err != nil {
				t.Fatal(err)
			}
			for _, key := range h.ctxKeys {
				for _, e := range eventEntries(t, path, key) {
					if anyCommand(h.commands(e), isContextCommand) {
						t.Fatalf("gate install must not add context hooks (%s)", key)
					}
				}
			}
			if st, _ := h.installer.ContextStatus(ctx); st.Action != ActionAbsent {
				t.Errorf("context status before install = %s, want absent", st.Action)
			}

			if _, err := h.installer.InstallContext(ctx); err != nil {
				t.Fatal(err)
			}
			first, _ := os.ReadFile(path)
			if _, err := h.installer.InstallContext(ctx); err != nil {
				t.Fatal(err)
			}
			second, _ := os.ReadFile(path)
			if string(first) != string(second) {
				t.Errorf("context install is not idempotent:\n%s\n---\n%s", first, second)
			}
			for _, key := range h.ctxKeys {
				entries := eventEntries(t, path, key)
				if len(entries) != 2 {
					t.Errorf("%s: want foreign + pyra context entry, got %d", key, len(entries))
				}
				if cmds := h.commands(entries[0]); len(cmds) != 1 || strings.Contains(cmds[0], ManagedMarker) {
					t.Errorf("%s: foreign entry not preserved first: %v", key, cmds)
				}
			}
			if st, _ := h.installer.ContextStatus(ctx); st.Action != ActionPresent {
				t.Errorf("context status = %s, want present", st.Action)
			}
			if st, _ := h.installer.Status(ctx); st.Action != ActionPresent {
				t.Errorf("gate status = %s, want present", st.Action)
			}

			if _, err := h.installer.Uninstall(ctx); err != nil {
				t.Fatal(err)
			}
			body, _ := os.ReadFile(path)
			if strings.Contains(string(body), ManagedMarker) {
				t.Errorf("uninstall left pyra entries:\n%s", body)
			}
			for _, want := range []string{"echo post", "echo start", "echo pre"} {
				if !strings.Contains(string(body), want) {
					t.Errorf("uninstall removed unrelated hook %q:\n%s", want, body)
				}
			}
			if st, _ := h.installer.ContextStatus(ctx); st.Action != ActionAbsent {
				t.Errorf("context status after uninstall = %s", st.Action)
			}
		})
	}
}

// TestKiroCLIContextCrew installs context hooks into every agent config with
// --crew and refuses ambiguity without it.
func TestKiroCLIContextCrew(t *testing.T) {
	ctx := Context{StoreRoot: t.TempDir(), Config: config.Default()}
	dir := filepath.Join(ctx.StoreRoot, ".kiro", "agents")
	_ = os.MkdirAll(dir, 0o755)
	for _, n := range []string{"director", "worker"} {
		if err := os.WriteFile(filepath.Join(dir, n+".json"), []byte(`{"name":"`+n+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	k := kiroCLIInstaller{}
	res, err := k.InstallContext(ctx)
	if err != nil || res.Action != ActionAmbiguous {
		t.Fatalf("multiple agents without --crew: %v %v", res.Action, err)
	}
	ctx.Crew = true
	res, err = k.InstallContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Paths) != 2 {
		t.Fatalf("crew install paths = %v", res.Paths)
	}
	for _, n := range []string{"director", "worker"} {
		p := filepath.Join(dir, n+".json")
		if len(eventEntries(t, p, "agentSpawn")) != 1 {
			t.Errorf("%s: missing agentSpawn context entry", n)
		}
		if len(eventEntries(t, p, "preToolUse")) != 0 {
			t.Errorf("%s: Kiro CLI ignores preToolUse stdout, so no pre-edit entry is installed", n)
		}
		obj, _ := readJSONObject(p)
		if obj["name"] != n {
			t.Errorf("%s: agent name changed to %v", n, obj["name"])
		}
	}
	ctx.KiroAgent = "worker"
	if _, err := k.InstallContext(ctx); err == nil {
		t.Error("--crew with --kiro-agent must fail")
	}
	ctx.KiroAgent, ctx.Crew = "", false
	if _, err := k.Uninstall(ctx); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"director", "worker"} {
		body, _ := os.ReadFile(filepath.Join(dir, n+".json"))
		if strings.Contains(string(body), ManagedMarker) {
			t.Errorf("%s: uninstall left context entries: %s", n, body)
		}
	}
}

func TestContextCommandsCarryMarker(t *testing.T) {
	for _, evs := range [][]contextEvent{claudeContextEvents(), codexContextEvents(), kiroCLIContextEvents()} {
		for _, ev := range evs {
			cmds := append(nestedCommands(ev.Entry), flatCommands(ev.Entry)...)
			if len(cmds) != 1 || !isContextCommand(cmds[0]) {
				t.Errorf("%s: context command %v must carry %q", ev.Key, cmds, ContextMarker)
			}
			if !strings.HasPrefix(cmds[0], "pyra hooks run ") {
				t.Errorf("%s: unexpected command %q", ev.Key, cmds[0])
			}
		}
	}
	if !isPyraEntry(map[string]any{"hooks": []any{map[string]any{"command": contextCommand("pre-edit", "claude")}}}) {
		t.Error("isPyraEntry must recognize context entries")
	}
	if !isPyraCLIEntry(map[string]any{"command": contextCommand("pre-edit", "kiro-cli")}) {
		t.Error("isPyraCLIEntry must recognize context entries")
	}
}

// TestKiroCLIReinstallDropsLegacyPreToolUse proves reinstalling removes the
// preToolUse context entry earlier versions installed, which Kiro CLI
// ignores, and leaves the user's own preToolUse hooks alone.
func TestKiroCLIReinstallDropsLegacyPreToolUse(t *testing.T) {
	ctx := Context{StoreRoot: t.TempDir(), Config: config.Default()}
	p := filepath.Join(ctx.StoreRoot, ".kiro", "agents", "dev.json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	legacy := `{"name":"dev","hooks":{"preToolUse":[{"matcher":"fs_write","command":"echo mine"},{"matcher":"fs_write","command":"` + contextCommand("pre-edit", "kiro-cli") + `"}]}}`
	if err := os.WriteFile(p, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (kiroCLIInstaller{}).InstallContext(ctx); err != nil {
		t.Fatal(err)
	}
	pre := eventEntries(t, p, "preToolUse")
	if len(pre) != 1 || flatCommands(pre[0])[0] != "echo mine" {
		t.Errorf("preToolUse after reinstall = %v", pre)
	}
}
