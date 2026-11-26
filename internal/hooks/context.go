package hooks

import (
	"fmt"
	"strings"
)

// contextCommand is the command a context hook entry runs. The marker comment
// makes the entry identifiable for idempotent install and uninstall.
func contextCommand(event, host string) string {
	return "pyra hooks run " + event + " --host " + host + "  # " + ContextMarker
}

// contextEvent is one host event receiving a context entry.
type contextEvent struct {
	Key   string         // event key in the host's hooks object
	Entry map[string]any // the entry pyra installs
}

// isContextCommand reports whether cmd is a pyra context hook command.
func isContextCommand(cmd string) bool { return strings.Contains(cmd, ContextMarker) }

// nestedCommands returns the commands of a Claude/Codex-style entry
// ({matcher, hooks:[{type, command}]}).
func nestedCommands(entry any) []string {
	var out []string
	for _, h := range asArray(asObject(entry)["hooks"]) {
		if cmd, ok := asObject(h)["command"].(string); ok {
			out = append(out, cmd)
		}
	}
	return out
}

// flatCommands returns the command of a Kiro CLI entry ({matcher, command}).
func flatCommands(entry any) []string {
	if cmd, ok := asObject(entry)["command"].(string); ok {
		return []string{cmd}
	}
	return nil
}

func anyCommand(cmds []string, pred func(string) bool) bool {
	for _, c := range cmds {
		if pred(c) {
			return true
		}
	}
	return false
}

// upsertContextEvents replaces the context-marked entries under each event key
// with pyra's current entries, leaving every other entry unchanged.
func upsertContextEvents(hooksObj map[string]any, events []contextEvent, commands func(any) []string, path string) error {
	for _, ev := range events {
		existing, err := arrayField(hooksObj, ev.Key)
		if err != nil {
			return fmt.Errorf("%s: hooks.%w", path, err)
		}
		kept := make([]any, 0, len(existing)+1)
		for _, e := range existing {
			if !anyCommand(commands(e), isContextCommand) {
				kept = append(kept, e)
			}
		}
		hooksObj[ev.Key] = append(kept, ev.Entry)
	}
	return nil
}

// removeManagedEvents removes every pyra-managed entry (gate and context) from
// the given event keys. It reports whether anything was removed.
func removeManagedEvents(hooksObj map[string]any, keys []string, commands func(any) []string, path string) (bool, error) {
	changed := false
	for _, key := range keys {
		before, err := arrayField(hooksObj, key)
		if err != nil {
			return false, fmt.Errorf("%s: hooks.%w", path, err)
		}
		if before == nil {
			continue
		}
		after := make([]any, 0, len(before))
		for _, e := range before {
			if !anyCommand(commands(e), func(c string) bool { return strings.Contains(c, ManagedMarker) }) {
				after = append(after, e)
			}
		}
		if len(after) == len(before) {
			continue
		}
		changed = true
		if len(after) == 0 {
			delete(hooksObj, key)
		} else {
			hooksObj[key] = after
		}
	}
	return changed, nil
}

// hasContextEvents reports whether every event key carries a context entry.
func hasContextEvents(hooksObj map[string]any, events []contextEvent, commands func(any) []string, path string) (bool, error) {
	for _, ev := range events {
		entries, err := arrayField(hooksObj, ev.Key)
		if err != nil {
			return false, fmt.Errorf("%s: hooks.%w", path, err)
		}
		found := false
		for _, e := range entries {
			if anyCommand(commands(e), isContextCommand) {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// installContextFile applies the context entries to one JSON hook file.
func installContextFile(target Target, path string, events []contextEvent, commands func(any) []string, prepare func(obj map[string]any)) (Result, error) {
	_, existed := readFileOK(path)
	obj, err := readJSONObject(path)
	if err != nil {
		return Result{}, err
	}
	hooksObj, err := objectField(obj, "hooks")
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := upsertContextEvents(hooksObj, events, commands, path); err != nil {
		return Result{}, err
	}
	obj["hooks"] = hooksObj
	if prepare != nil {
		prepare(obj)
	}
	if err := writeJSONObject(path, obj); err != nil {
		return Result{}, err
	}
	action := ActionUpdated
	if !existed {
		action = ActionCreated
	}
	return Result{Target: target, Action: action, Paths: []string{path}}, nil
}

// contextStatusFile reports the context state of one JSON hook file.
func contextStatusFile(target Target, path string, events []contextEvent, commands func(any) []string) (Result, error) {
	obj, err := readJSONObject(path)
	if err != nil {
		return Result{}, err
	}
	hooksObj, err := objectField(obj, "hooks")
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", path, err)
	}
	ok, err := hasContextEvents(hooksObj, events, commands, path)
	if err != nil {
		return Result{}, err
	}
	if ok {
		return Result{Target: target, Action: ActionPresent, Paths: []string{path}}, nil
	}
	return Result{Target: target, Action: ActionAbsent}, nil
}

// Claude Code: SessionStart and PreToolUse on file-writing tools.
func claudeContextEvents() []contextEvent {
	return []contextEvent{
		{Key: "SessionStart", Entry: map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": contextCommand("session-start", "claude")}},
		}},
		{Key: "PreToolUse", Entry: map[string]any{
			"matcher": "Write|Edit|MultiEdit|NotebookEdit",
			"hooks":   []any{map[string]any{"type": "command", "command": contextCommand("pre-edit", "claude")}},
		}},
	}
}

func (claudeInstaller) InstallContext(ctx Context) (Result, error) {
	return installContextFile(TargetClaude, claudePath(ctx), claudeContextEvents(), nestedCommands, nil)
}

func (claudeInstaller) ContextStatus(ctx Context) (Result, error) {
	return contextStatusFile(TargetClaude, claudePath(ctx), claudeContextEvents(), nestedCommands)
}

// Codex: SessionStart and PreToolUse on Edit|Write (apply_patch).
func codexContextEvents() []contextEvent {
	return []contextEvent{
		{Key: "SessionStart", Entry: map[string]any{
			"hooks": []any{map[string]any{
				"type": "command", "command": contextCommand("session-start", "codex"),
				"statusMessage": "Loading Pyra briefing",
			}},
		}},
		{Key: "PreToolUse", Entry: map[string]any{
			"matcher": "Edit|Write",
			"hooks": []any{map[string]any{
				"type": "command", "command": contextCommand("pre-edit", "codex"),
				"statusMessage": "Checking governing Canon",
			}},
		}},
	}
}

func (codexInstaller) InstallContext(ctx Context) (Result, error) {
	return installContextFile(TargetCodex, codexPath(ctx), codexContextEvents(), nestedCommands, nil)
}

func (codexInstaller) ContextStatus(ctx Context) (Result, error) {
	return contextStatusFile(TargetCodex, codexPath(ctx), codexContextEvents(), nestedCommands)
}

// Kiro CLI: agentSpawn only. Kiro CLI adds exit-0 stdout to the agent's
// context for agentSpawn and userPromptSubmit and ignores it for other
// events (kiro.dev/docs/hooks/actions, CLI), so a preToolUse notice would
// never reach the agent; no pre-edit entry is installed. Uninstall still
// removes any Pyra-managed preToolUse entry.
func kiroCLIContextEvents() []contextEvent {
	return []contextEvent{
		{Key: "agentSpawn", Entry: map[string]any{"command": contextCommand("session-start", "kiro-cli")}},
	}
}

func (k kiroCLIInstaller) InstallContext(ctx Context) (Result, error) {
	if ctx.Crew && ctx.KiroAgent != "" {
		return Result{}, fmt.Errorf("--crew and --kiro-agent cannot be used together")
	}
	one := func(path string) (Result, error) {
		prepare := func(obj map[string]any) {
			kiroAgentName(path)(obj)
			// Earlier versions installed a preToolUse context entry, which
			// Kiro CLI ignores; drop it on reinstall.
			if hooksObj, ok := obj["hooks"].(map[string]any); ok {
				before := asArray(hooksObj["preToolUse"])
				var kept []any
				for _, e := range before {
					if !anyCommand(flatCommands(e), isContextCommand) {
						kept = append(kept, e)
					}
				}
				switch {
				case len(kept) == len(before):
					// nothing of ours; leave the user's entries untouched
				case len(kept) == 0:
					delete(hooksObj, "preToolUse")
				default:
					hooksObj["preToolUse"] = kept
				}
			}
		}
		return installContextFile(TargetKiroCLI, path, kiroCLIContextEvents(), flatCommands, prepare)
	}
	if ctx.Crew {
		agents := k.listAgents(ctx)
		if len(agents) == 0 {
			path, _, err := k.selectAgent(ctx)
			if err != nil {
				return Result{}, err
			}
			return one(path)
		}
		res := Result{Target: TargetKiroCLI, Action: ActionUnchanged}
		for _, path := range agents {
			r, err := one(path)
			if err != nil {
				return Result{}, err
			}
			res.Paths = append(res.Paths, r.Paths...)
			res.Action = ActionUpdated
		}
		return res, nil
	}
	path, ambiguous, err := k.selectAgent(ctx)
	if err != nil {
		return Result{}, err
	}
	if ambiguous {
		return Result{Target: TargetKiroCLI, Action: ActionAmbiguous,
			Detail: "multiple agent configs in .kiro/agents; select one with --kiro-agent <name>"}, nil
	}
	return one(path)
}

func (k kiroCLIInstaller) ContextStatus(ctx Context) (Result, error) {
	path, ambiguous, err := k.selectAgent(ctx)
	if err != nil {
		return Result{}, err
	}
	if ambiguous {
		return Result{Target: TargetKiroCLI, Action: ActionAmbiguous,
			Detail: "multiple agent configs in .kiro/agents; select one with --kiro-agent <name>"}, nil
	}
	return contextStatusFile(TargetKiroCLI, path, kiroCLIContextEvents(), flatCommands)
}

// kiroAgentName names a newly created agent config after its file.
func kiroAgentName(path string) func(map[string]any) {
	return func(obj map[string]any) {
		if _, ok := obj["name"]; !ok {
			base := path[strings.LastIndexAny(path, `/\`)+1:]
			obj["name"] = strings.TrimSuffix(base, ".json")
		}
	}
}

var (
	_ ContextInstaller = claudeInstaller{}
	_ ContextInstaller = codexInstaller{}
	_ ContextInstaller = kiroCLIInstaller{}
)
