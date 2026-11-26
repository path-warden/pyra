// Package agents plans repository-local coding-agent setup for Pyra.
package agents

import (
	"fmt"
	"strings"
)

// ID is a stable command-line identifier for a supported coding agent.
type ID string

const (
	Claude   ID = "claude"
	Codex    ID = "codex"
	VSCode   ID = "vscode"
	Cursor   ID = "cursor"
	OpenCode ID = "opencode"
	Hermes   ID = "hermes"
	Pi       ID = "pi"
	Kiro     ID = "kiro"
)

// Definition describes one supported coding agent.
type Definition struct {
	ID   ID
	Name string
}

var definitions = []Definition{
	{ID: Claude, Name: "Claude Code"},
	{ID: Codex, Name: "Codex"},
	{ID: VSCode, Name: "VS Code"},
	{ID: Cursor, Name: "Cursor"},
	{ID: OpenCode, Name: "OpenCode"},
	{ID: Hermes, Name: "Hermes"},
	{ID: Pi, Name: "Pi"},
	{ID: Kiro, Name: "Kiro"},
}

// Definitions returns the supported agents in stable display order.
func Definitions() []Definition {
	out := make([]Definition, len(definitions))
	copy(out, definitions)
	return out
}

// ParseIDs validates, deduplicates, and returns agent IDs in stable order.
func ParseIDs(values []string) ([]ID, error) {
	known := make(map[ID]bool, len(definitions))
	for _, d := range definitions {
		known[d.ID] = true
	}
	want := map[ID]bool{}
	for _, raw := range values {
		id := ID(strings.TrimSpace(raw))
		if !known[id] {
			return nil, fmt.Errorf("unsupported agent %q; supported: %s", raw, supportedIDs())
		}
		want[id] = true
	}
	out := make([]ID, 0, len(want))
	for _, d := range definitions {
		if want[d.ID] {
			out = append(out, d.ID)
		}
	}
	return out, nil
}

func supportedIDs() string {
	ids := make([]string, 0, len(definitions))
	for _, d := range definitions {
		ids = append(ids, string(d.ID))
	}
	return strings.Join(ids, ", ")
}

const (
	agentsBegin = "<!-- >>> pyra managed instructions >>> -->"
	agentsEnd   = "<!-- <<< pyra managed instructions <<< -->"
)

const managedInstructions = `## Pyra authority workflow (managed)

Apply these rules to equivalent specification, planning, implementation, and review work, regardless of skill, command, prompt, or workflow name.

### Plan

- Obtain explicit human approval before requirements → design and design → implementation planning.
- Before design: ` + "`get_artifact`" + ` approved requirements; ` + "`find_decisions`" + `/` + "`get_context`" + ` applicable Canon; preserve literal IDs and relationships.
- After requirements/design approval: ` + "`pyra project <file>`" + ` (` + "`--write`" + ` if existing), then ` + "`pyra gate .`" + `. Tasks must trace to approved requirements/design. Do not implement unapproved or failing authority.

### Implement

- Before code exploration/change, query Pyra MCP: ` + "`find_decisions`" + ` (area), ` + "`get_artifact`" + ` (governing Canon), ` + "`get_context`" + ` (Canon-first context).
- Accepted Canon is binding. On conflict, stop and report; never work around it.
- After authority status/relationship changes, run ` + "`pyra rebuild .`" + ` before further grounding.
- If an intelligence result's ` + "`_meta.stale`" + ` is true, run ` + "`pyra intel update`" + ` before relying on it.
- If ` + "`_meta.omitted`" + ` is present, call the tool again with each entry's ` + "`retry`" + ` arguments (advance ` + "`offset`" + ` by ` + "`limit`" + `) before relying on partial results.
- A ` + "`Canon governing <path>`" + ` hook notice cites binding Accepted Canon; read it with ` + "`get_artifact`" + ` before editing.

### Review and complete

- For any code/change/pre-commit/equivalent review, check correctness, security, tests, clarity, and conventions; also run ` + "`pyra gate . --sarif`" + ` and ` + "`pyra relationships . --summary --validate`" + `.
- Blocking gate findings block approval: cite known Canon, fix, and rerun.
- Claim completion only with test evidence, a passing gate, and no blocking relationship-integrity failures.
- Keep ` + "`pyra`" + ` on PATH; repository-local MCP configuration starts ` + "`pyra serve`" + ` automatically.`

const kiroAppendix = `

### Kiro CLI harness

- Specs live at ` + "`.kiro/specs/`" + `; Pyra scans this directory by default.
- MCP tools are available through the harness tool bridge; no manual server URL needed.
- The ` + "`postToolUse`" + ` hook runs ` + "`pyra gate`" + ` automatically after file-writing tool calls.
- With ` + "`pyra hooks install --context`" + `, ` + "`agentSpawn`" + ` adds a Pyra briefing (index freshness, governing Canon for changed files); it never blocks. Kiro CLI has no pre-edit context channel, so call ` + "`find_decisions`" + ` before editing governed files.
- The on-save hook runs ` + "`pyra gate`" + ` when Canon or spec files change.
- Invoke ` + "`pyra gate`" + `, ` + "`pyra project`" + `, and ` + "`pyra relationships`" + ` through the harness command execution.`

const crewAppendix = `

### Multi-agent authority protocol (Kiro Crew)

When orchestrating subagents:

#### Director responsibilities

- Retrieve applicable Canon once via ` + "`get_context`" + ` (with ` + "`scope`" + ` if the work is area-specific) and distribute the grounded context (artifact IDs, status, relationships, and governing requirement text) to each subagent task prompt.
- Run ` + "`pyra gate .`" + ` once after all subagent changes are merged, not per-subagent.
- Run ` + "`pyra relationships . --summary --validate`" + ` after merge to catch cross-artifact integrity issues from concurrent edits.
- Only the director or a human may approve, project, or change the status of Canon artifacts.

#### Subagent responsibilities

- Treat authority context received from the director as binding. Do not re-query the MCP server unless you modify a Canon artifact.
- If you modify a Canon artifact, re-ground via ` + "`get_context`" + ` or ` + "`get_artifact`" + ` before proceeding and notify the director of the change.
- Do not run ` + "`pyra gate`" + ` independently; the director consolidates gating.
- Do not approve, project, or change status of Canon artifacts.

#### Sub-module Canon in Crew

- When assigning a subagent to a specific service, include that service's Canon artifact IDs and the root-level shared Canon artifact IDs in the task context.
- For service-scoped work, use ` + "`get_context`" + ` with ` + "`scope`" + ` set to the service directory to prioritize that service's governing Canon.
- Cross-module references (to root or sibling artifacts) must be declared in the relevant Canon; the gate resolves them via ancestor store walk.`

// RenderOptions controls conditional appendices in the managed instructions.
type RenderOptions struct {
	Selected []ID
	Crew     bool
}

func renderAgents(existing string, opts RenderOptions) (string, error) {
	starts := strings.Count(existing, agentsBegin)
	ends := strings.Count(existing, agentsEnd)
	if starts > 1 || ends > 1 || starts != ends {
		return "", fmt.Errorf("AGENTS.md contains malformed or duplicate Pyra managed markers")
	}
	instructions := managedInstructions
	if hasID(opts.Selected, Kiro) {
		instructions += kiroAppendix
	}
	if opts.Crew {
		instructions += crewAppendix
	}
	block := agentsBegin + "\n" + instructions + agentsEnd + "\n"
	if starts == 1 {
		start := strings.Index(existing, agentsBegin)
		endRel := strings.Index(existing[start:], agentsEnd)
		if endRel < 0 {
			return "", fmt.Errorf("AGENTS.md contains an unterminated Pyra managed block")
		}
		end := start + endRel + len(agentsEnd)
		rest := strings.TrimPrefix(existing[end:], "\n")
		return existing[:start] + block + rest, nil
	}
	if existing == "" {
		return block, nil
	}
	separator := "\n\n"
	if strings.HasSuffix(existing, "\n\n") {
		separator = ""
	} else if strings.HasSuffix(existing, "\n") {
		separator = "\n"
	}
	return existing + separator + block, nil
}
