// Package hookctx implements Pyra's opt-in agent context hooks: a session-start
// briefing (index freshness, Accepted Canon count, governing Canon for changed
// files) and an edit-time governing-Canon notice (OKF-6XT62SP2VB99 Requirements
// 1–3). It runs behind the hidden `pyra hooks run <event> --host <host>`
// command, never blocks or rewrites a tool call, and fails silently.
//
// Host-specific code is confined to Parse and Render. The formats below were
// taken from each host's public documentation (REQ-706) and are pinned by the
// fixtures under testdata/:
//
// Claude Code (docs.claude.com/en/docs/claude-code/hooks):
//   - Events: SessionStart; PreToolUse with matcher "Write|Edit|MultiEdit|NotebookEdit".
//   - stdin: {session_id, transcript_path, cwd, hook_event_name, tool_name,
//     tool_input}; Write/Edit/MultiEdit carry tool_input.file_path and
//     NotebookEdit carries tool_input.notebook_path.
//   - Output: exit 0 with {"hookSpecificOutput": {"hookEventName":
//     "SessionStart"|"PreToolUse", "additionalContext": "..."}} on stdout.
//     Context strings are capped by the host at 10,000 characters.
//
// Codex (developers.openai.com/codex/hooks):
//   - Events: SessionStart; PreToolUse with matcher "Edit|Write" (which
//     matches the apply_patch tool).
//   - stdin: {session_id, cwd, hook_event_name, tool_name, tool_input};
//     apply_patch carries the patch text in tool_input.command, naming files
//     on "*** Add File: <path>" / "*** Update File: <path>" lines, and a
//     rename's destination on "*** Move to: <path>".
//   - Output: the same hookSpecificOutput.additionalContext JSON. Plain
//     stdout is context for SessionStart but ignored for PreToolUse, so JSON
//     is always used.
//
// Kiro CLI (kiro.dev/docs/hooks/types, kiro.dev/docs/hooks/actions CLI tab,
// kiro.dev/docs/cli/2x-reference):
//   - Events: agentSpawn, declared in the agent configuration
//     .kiro/agents/<agent>.json (the format Pyra's gate hook already uses and
//     agent profiles remain compatible with).
//   - stdin: {hook_event_name, cwd, session_id, tool_name, tool_input};
//     fs_write carries tool_input.path.
//   - Output: exit 0 adds plain stdout to the agent's context for agentSpawn
//     and userPromptSubmit only; it is ignored for preToolUse. The installer
//     therefore installs no Kiro CLI pre-edit hook. Parse and Render still
//     accept kiro-cli pre-edit so a manually configured hook stays silent-safe.
//
// No output ever carries a permission decision, a block decision, or a
// modified tool input (REQ-301).
package hookctx

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Host is an agent host whose hook protocol Pyra speaks.
type Host string

// Supported hosts.
const (
	HostClaude  Host = "claude"
	HostCodex   Host = "codex"
	HostKiroCLI Host = "kiro-cli"
)

// Event is a Pyra context-hook event, independent of host naming.
type Event string

// Supported events.
const (
	EventSessionStart Event = "session-start"
	EventPreEdit      Event = "pre-edit"
)

// ParseHost validates a --host value.
func ParseHost(s string) (Host, error) {
	switch h := Host(strings.TrimSpace(s)); h {
	case HostClaude, HostCodex, HostKiroCLI:
		return h, nil
	}
	return "", fmt.Errorf("unknown hook host %q (want claude, codex, or kiro-cli)", s)
}

// ParseEvent validates an event argument.
func ParseEvent(s string) (Event, error) {
	switch e := Event(strings.TrimSpace(s)); e {
	case EventSessionStart, EventPreEdit:
		return e, nil
	}
	return "", fmt.Errorf("unknown hook event %q (want session-start or pre-edit)", s)
}

// Payload is the host-independent view of a hook's stdin.
type Payload struct {
	SessionID string
	Cwd       string
	// TargetPaths are the files a pre-edit tool call is about to write, as
	// given by the host (absolute or relative to Cwd). A Codex patch can name
	// several files; the other hosts name one.
	TargetPaths []string
}

// Output is what a hook emits; empty Text means no output at all.
type Output struct {
	Text string
	// commit persists the session state for Text. Invoke calls it only after
	// Text is written, so an artifact is never recorded as cited without
	// having been emitted (REQ-201, REQ-202).
	commit func() error
}

// Commit persists the session state that accompanies o, if any. Callers of
// Run that emit o themselves must call it after a successful write.
func (o Output) Commit() error {
	if o.commit == nil {
		return nil
	}
	return o.commit()
}

type rawPayload struct {
	SessionID string          `json:"session_id"`
	Cwd       string          `json:"cwd"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}

type rawToolInput struct {
	FilePath     string `json:"file_path"`
	Path         string `json:"path"`
	NotebookPath string `json:"notebook_path"`
	Command      any    `json:"command"`
}

// patchFileRe finds the files an apply_patch writes: added and updated
// files, and the destination of a move.
var patchFileRe = regexp.MustCompile(`(?m)^\*\*\* (?:Add File|Update File|Move to): (.+?)\s*$`)

// Parse decodes a host's stdin payload. Session-start accepts an empty
// payload; pre-edit requires at least one target path.
func Parse(host Host, event Event, stdin []byte) (Payload, error) {
	var raw rawPayload
	if len(strings.TrimSpace(string(stdin))) > 0 {
		if err := json.Unmarshal(stdin, &raw); err != nil {
			return Payload{}, fmt.Errorf("parse %s payload: %w", host, err)
		}
	}
	p := Payload{SessionID: strings.TrimSpace(raw.SessionID), Cwd: strings.TrimSpace(raw.Cwd)}
	if event != EventPreEdit {
		return p, nil
	}
	var in rawToolInput
	if len(raw.ToolInput) > 0 && string(raw.ToolInput) != "null" {
		if err := json.Unmarshal(raw.ToolInput, &in); err != nil {
			return Payload{}, fmt.Errorf("parse %s tool_input: %w", host, err)
		}
	}
	var paths []string
	switch host {
	case HostClaude:
		paths = append(paths, in.FilePath, in.NotebookPath)
	case HostCodex:
		if cmd, ok := in.Command.(string); ok {
			for _, m := range patchFileRe.FindAllStringSubmatch(cmd, -1) {
				paths = append(paths, m[1])
			}
		}
		paths = append(paths, in.FilePath, in.Path)
	case HostKiroCLI:
		paths = append(paths, in.Path, in.FilePath)
	}
	p.TargetPaths = dedupe(paths)
	if len(p.TargetPaths) == 0 {
		return Payload{}, fmt.Errorf("%s pre-edit payload names no target file", host)
	}
	return p, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, filepath.Clean(s))
	}
	sort.Strings(out)
	return out
}

// hostContextLimit keeps additional context under the smallest documented
// host cap (Claude Code: 10,000 characters) with headroom.
const hostContextLimit = 9000

// hostEventName maps a Pyra event to the host's hookEventName.
func hostEventName(event Event) string {
	if event == EventPreEdit {
		return "PreToolUse"
	}
	return "SessionStart"
}

// Render produces the bytes written to stdout: additional-context JSON for
// Claude Code and Codex, plain text for Kiro CLI. Empty output renders to nil.
func Render(host Host, event Event, out Output) []byte {
	text := trimLines(strings.TrimRight(out.Text, "\n"), hostContextLimit)
	if text == "" {
		return nil
	}
	switch host {
	case HostClaude, HostCodex:
		body := map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName":     hostEventName(event),
			"additionalContext": text,
		}}
		data, err := json.Marshal(body)
		if err != nil {
			return nil
		}
		return append(data, '\n')
	case HostKiroCLI:
		return []byte(text + "\n")
	}
	return nil
}

// trimLines drops whole trailing lines until text fits limit characters
// (runes, as host limits count characters).
func trimLines(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && utf8.RuneCountInString(strings.Join(lines, "\n")) > limit {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
