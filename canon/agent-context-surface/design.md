---
schema_version: 1
id: OKF-EAZWSAM3CC6Y
type: design
---

# Design Document — Agent context hooks and MCP surface

## Context

This design implements the draft `specs/agent-context-surface/requirements.md`, Requirements 1–7. It is slice 4 of the depth-parity programme.

It fulfils OKF-1S8PK4X03JRA REQ-1104 (curated surface) and REQ-1204 (augment hooks). It extends the hook installers governed by OKF-0YN6M5Y66N4R and OKF-DEBA7FA1Z6A5, and reuses the change-aware gate's governance resolution from OKF-E6BA6PHEFK4Q and OKF-Y0J3D76SMBHP.

## User Need

Agents should learn which Accepted Canon governs a file at the moment they are about to change it, and how fresh the index is when a session begins, without having to remember to ask. They should never receive a silently truncated MCP result, and teams should control how many intelligence tools an agent sees.

## Design

### Overview

A new package, `internal/hookctx`, implements the hook logic behind a hidden command, `pyra hooks run <event> --host <host>`. `internal/hooks` installers gain a second managed entry set, marked `pyra-managed:context`, installed only with `--context`. `internal/mcp` gains `budget.go` (item shedding) and `toolsurface.go` (profiles), applied to every intelligence tool spec from slice 1. Three small read-only additions support them:

- `store.LoadCanon` loads only the Canon tier.
- `changegate.Governing` and `changegate.IsGoverningStatus` expose the gate's governance resolution.
- `tokens.NewOfflineEstimator` provides the shared estimator without network access.

### Architecture

```mermaid
sequenceDiagram
  participant Host as Agent host (Claude / Codex / Kiro CLI)
  participant Hook as pyra hooks run
  participant HC as internal/hookctx
  participant CG as internal/changegate (governance)
  participant St as store.Store (read-only)
  participant Snap as intelligence snapshot
  Host->>Hook: event JSON on stdin (SessionStart / PreToolUse / agentSpawn / preToolUse)
  Hook->>HC: parse payload (2 s deadline)
  HC->>St: store.LoadCanon (Canon tier only)
  alt session-start
    HC->>Snap: manifest revision vs HEAD + dirty digest
    HC->>St: Accepted Canon count
    HC->>CG: governing artifacts for git diff --name-only HEAD
  else pre-edit
    HC->>CG: governing artifacts for target path
    HC->>HC: drop artifacts already cited this session
  end
  HC-->>Host: additional-context output (no permission decision), exit 0
```

### Components and Interfaces

**`internal/hookctx` (new)**

```go
type Host string  // claude|codex|kiro-cli
type Event string // session-start|pre-edit
type Payload struct{ SessionID, Cwd string; TargetPaths []string }
type Output struct{ Text string } // empty = no output

func Parse(host Host, event Event, stdin []byte) (Payload, error)
func Run(ctx context.Context, root string, host Host, event Event, p Payload, cfg Config) (Output, error)
func Render(host Host, event Event, out Output) []byte // host-specific additional-context JSON or text
func Invoke(ctx context.Context, inv Invocation)        // deadline, recover, silent failure
type Config struct{ BriefingMaxChars int /* + test seams */ } // default 1500, from .okf/config.yaml hooks.briefing_max_chars
```

- **The command.** `pyra hooks run` calls `Invoke`, which runs the hook under `context.WithTimeout(2*time.Second)` and a `recover()`. It also reads stdin within the deadline, so a host that never closes stdin cannot hold it. On timeout, error, or panic it writes nothing and exits 0, and `PYRA_HOOK_DEBUG=1` sends the error to stderr (REQ-302–REQ-304). The store root is the nearest ancestor of the payload `cwd` that holds `.okf/config.yaml`.
- **Payload.** `TargetPaths` is a list because one Codex `apply_patch` can add or update several files. Paths are resolved against `cwd`, symlink-normalized, and dropped when they fall outside the store.
- **Governance** is `changegate.Governing`: the change-aware gate's path-to-governing-artifact resolution without the drift pass, in read-only mode.
  - It runs over `store.LoadCanon`, which loads the Canon tier and relationship graph but skips the Reference tier and the search index. The full store load took about 1.8 s on this repository and would not fit the deadline. The Canon-only load takes about 0.15 s warm.
  - "Accepted Canon" means the gate's governing statuses: Accepted, or a requirement or design with no status section. A superseded artifact resolves to its live successor (REQ-104, REQ-201).
- **Session-start** produces these lines, then trims whole list entries from the end until the text fits `BriefingMaxChars` (REQ-101–REQ-105):
  - `Pyra index: fresh | stale (indexed <rev>, HEAD <rev>) | absent`. "Fresh" uses the same definition as `pyra intel status`: the manifest revision equals HEAD plus the dirty-tree digest of `git status --porcelain`, excluding `.pyra`. Revisions print as `<sha7>`, or as `<sha7>-dirty`.
  - `Accepted Canon: <n>`
  - `Governing Canon for changed files:`, followed by `- <ID> <title> (<path>, …)` entries, one per artifact, over `git diff --name-only HEAD`. When entries are trimmed, a final `- (<n> more omitted; run pyra gate --since HEAD for the full list)` entry says how many were dropped.
- **Pre-edit**:
  - It resolves the governing artifacts for each target path.
  - It loads `.pyra/intelligence/hooks/<session>.json`, removes the artifacts already cited, and appends the new ones. Session IDs that are not plain file-name characters are hashed.
  - It writes the state file atomically (`safepath.AtomicWrite`), but only while the deadline is live, and emits one `Canon governing <path>: <ID> <title>; …` line per governed file.
  - It emits nothing when there is no governance or nothing new to cite (REQ-201–REQ-203, REQ-305).
  - Other state files not modified for 7 days are pruned on each save.
- **`Render`** produces a JSON object with only `hookSpecificOutput.{hookEventName, additionalContext}` for Claude Code and Codex, and plain stdout for Kiro CLI. It trims whole trailing lines to stay under 9,000 characters, below Claude Code's 10,000-character cap. It never emits `permissionDecision`, `decision`, or a modified tool input (REQ-301). The host formats were verified against the hosts' own documentation (Open Question 1, resolved), recorded in `hookctx/hosts.go`, and pinned by fixtures under `internal/hookctx/testdata/`:
  - **Claude Code** reads `tool_input.file_path` (or `notebook_path`).
  - **Codex** reads the `*** Add File:` / `*** Update File:` lines of `tool_input.command` for `apply_patch`, and uses JSON output for both events, because it ignores plain stdout on `PreToolUse`.
  - **Kiro CLI** reads `tool_input.path` for `fs_write`. It adds the plain stdout of an exit-0 `agentSpawn` hook to the agent's context, but ignores `preToolUse` stdout, so only the briefing is installed for it.
  - Hook git reads use `--no-optional-locks` and a deadline. Changed files come from `git status --porcelain` (staged, unstaged, and untracked), because `git diff HEAD` rewrites `.git/index`.
  - Workspace `repo=all` results honour `offset` too; federated search asks each member for `offset+limit` entries.
  - The pre-edit notice is trimmed to the host limit (counted in characters) before anything is recorded, and the commit merges with state a concurrent hook saved meanwhile.
  - `pyra hooks run` parses its arguments by hand, so a malformed invocation still exits 0. The hook context bounds every git call; `store.LoadCanon` is not cancellable, so the deadline bounds the output rather than that load.
  - `Run` returns the notice with a deferred commit of the session state. `Invoke` writes stdout first and commits only after the write succeeds, so an artifact is never recorded as cited without being emitted.

**`internal/hooks`**

| Host | Gate entry (unchanged) | Context entries (new, `--context`) |
|---|---|---|
| Claude Code `.claude/settings.json` | `PostToolUse` `Write\|Edit\|MultiEdit` → `pyra gate` | `SessionStart` → `pyra hooks run session-start --host claude`; `PreToolUse` `Write\|Edit\|MultiEdit\|NotebookEdit` → `pyra hooks run pre-edit --host claude` |
| Codex `.codex/hooks.json` | `PostToolUse` `Edit\|Write` → gate | `SessionStart`; `PreToolUse` `Edit\|Write` |
| Kiro CLI `.kiro/agents/*.json` | `postToolUse` → gate | `agentSpawn` only (Kiro CLI ignores `preToolUse` stdout) |

- Each context command carries `# pyra-managed:context`. Context-capable installers implement `ContextInstaller` (`InstallContext` and `ContextStatus`).
  - `isPyraEntry` and `isPyraCLIEntry` match `pyra-managed`, which the context marker contains, and uninstall scans the gate and context event keys, so it removes both (REQ-308).
  - `pyra hooks install --context` installs only the context entries and touches only context-marked entries. Surfaces with no context hooks (git, Kiro IDE) report `skipped` (REQ-306, REQ-307).
- **Kiro CLI.** Installation follows the existing single-agent and crew rules (OKF-0YN6M5Y66N4R REQ-301–REQ-305). Only an `agentSpawn` entry is installed. Kiro CLI adds exit-0 stdout to the agent's context for `agentSpawn` and `userPromptSubmit` and ignores it for `preToolUse` (kiro.dev/docs/hooks/actions, CLI tab), so REQ-201 cannot be met on Kiro CLI, which has no pre-edit context channel. Uninstall still removes any Pyra-managed `preToolUse` entry. The entries use the agent-configuration format that the gate entry already uses. Kiro CLI 3.0 also documents standalone `.kiro/hooks/*.json` files, but agent configurations remain compatible, and moving both hook kinds to the new format is left to a later change.
- **Status.** `pyra hooks status` prints `<host> gate <state>` for every surface, and `<host> context <state>` for Claude Code, Codex, and Kiro CLI (REQ-309).
- **Init.** `pyra init --context-hooks` also installs the context entries for the selected agents. It is rejected with `--agents-only`.

**`internal/mcp/budget.go`**

```go
type Omission = intelligence.Omission // {Class, Count, Retry}; carried in ToolMeta.Omitted
type RetryFunc func(path string, kept, removed int) map[string]any
func Shed(env map[string]any, order []string, budgetTokens int, est func(string) int, retry RetryFunc) (map[string]any, []Omission)
```

- **When it runs.** An intelligence result whose indented JSON fits the budget is returned byte-for-byte as before. Otherwise the envelope is decoded with `UseNumber`, so numbers round-trip exactly, and `Shed` runs over it.
- **List shedding.** For each list path in the spec's `ShedOrder`, `Shed` keeps the largest prefix that fits, found by binary search, and records `Omission{Class: path, Count: removed}` (REQ-401, REQ-403).
  - Paths are relative to `result`: `items`, `data`, or `data.<list>`. For example, `get_blast_radius` sheds `data.dependents`, then `items`, then `data.roots`, and `get_risk` sheds `data`, then `items`.
  - The `items` list always keeps at least one entry, so an oversized single item is elided rather than dropped.
- **Retry arguments.** `retry` is the original arguments plus `offset` (the caller's offset plus the kept count), `limit`, and `shed_class` (the omitted class). With `shed_class`, `offset` and `limit` page only that list and the other lists keep their first window; without it, `offset` windows every shed list.
  - `limit` is capped to a chunk that is expected to fit the budget. The chunk is computed from the per-entry token cost of the shed lists, measured inside the envelope, and the base cost of the envelope with those lists emptied.
  - Callers advance `offset` by `limit` until `count` entries are retrieved.
  - To make retries work, every paged intelligence spec declares `offset`, and `limit` where it was missing (`get_change_risk`, `get_dependency_path`, `get_overview`). When `offset` is present, `intelligence.CallTool` asks the backend for `offset+limit` and windows `items` and the spec's `data` lists to `[offset, offset+limit)`.
- **Field elision.** If the result still exceeds the budget, string leaves of at least 48 characters are replaced with `"[elided N chars]"`, longest first, until it fits. Each elided field name is recorded once as `field:<name>`, with a count and no retry (REQ-404).
- **Valid JSON.** The result is always re-marshalled with `encoding/json` (REQ-402).
- **Estimator.** The estimator is `tokens.Estimator.Count`, the one `compression_stats` uses, constructed by `tokens.NewOfflineEstimator()` (REQ-405). tiktoken-go downloads its encoding on first use, so the offline constructor uses `cl100k_base` only when tiktoken's local cache already holds it, and otherwise the 4 characters per token fallback. This keeps budgeting off the network (REQ-705).
- **Budget.** The budget is `--max-result-chars` converted to tokens at the result's own characters-per-token ratio under the estimator, so shedding starts at about `--max-result-chars` characters whether or not tiktoken's cache is present. With the fallback ratio that is 3,000 tokens at the default of 12,000.
- **Legacy tools** keep the existing `jsonResult` string truncation (REQ-406).

**`internal/mcp/toolsurface.go`**

- The configuration lives in `.okf/config.yaml`:

  ```yaml
  mcp:
    tools:
      profile: default   # default | lean | all
      add: [get_execution_flows]
      remove: [get_overview]
  ```

- `pyra serve --tools <profile>` (and `pyra serve mcp --tools`) overrides the configured profile, and `add` then `remove` still apply after it (REQ-501–REQ-503). Profiles apply to the stdio MCP server. The HTTP `/mcp` face keeps its fixed tool list, and `--tools` has no effect with `--http`.
- Each intelligence tool spec declares `Profiles` and `OptIn`. A table in `toolsurface.go` covers the analysis tools served by legacy handlers:
  - `lean`: `get_answer`, `search_codebase`, `get_symbol`, `get_change_risk`, `get_risk`, `get_blast_radius`. `get_context` is a core tool and is always present.
  - `default`: `lean`, plus `get_why`, `get_overview`, and `get_architecture`.
  - `all`: every catalog tool not marked `OptIn`. This adds `list_repos`, `get_dependency_path`, `get_execution_flows`, `generate_refactoring_code`, and `get_conformance`.
  - The code-health, dead-code, git, and graph tools (`get_health`, `get_dead_code`, `get_hotspots`, `get_ownership`, `get_graph_centrality`, `get_communities`, `get_cycles`) are outside the catalog and always registered, because Accepted Canon requires them whenever the MCP server runs (OKF-9YDTJPJ59W6X REQ-1003, the dead-code REQ-503, OKF-BGBM6E7V1CPH REQ-503, OKF-SGZ2E6T4HZZM REQ-602). The catalog's legacy-handler table holds only the opt-in `set_finding_status`.
- **Registration.** The server registers every tool, and then `applyToolSurface` deletes the catalog tools that the resolved profile, plus `add` and minus `remove`, does not enable.
  - The authority, grounding, code-intelligence, and Reference tools are outside the catalog, so they are never filtered (REQ-504).
  - Moving from "every tool registered" to the `default` profile removes five repository-intelligence tools from the default surface. The release notes carry an upgrade note.
- **Opt-in tools.** Tools marked `OptIn` (such as the future `set_finding_status`) register only when named in `add`, including under `all`. Their annotations are `readOnlyHint:false` and `destructiveHint:false` (REQ-505, REQ-506). No opt-in tool ships in this slice. The mechanism is tested with a test-only spec.

**Documentation (REQ-601–REQ-608)**

The documentation updates are:

- README: the agents/hooks section with the host × event matrix, opt-in commands, example output, and the silent-failure guarantee; plus a new MCP subsection on `_meta.omitted` retries and profiles.
- ARCHITECTURE: an `internal/hookctx` row, the updated `internal/hooks` and `internal/mcp` rows, and a "Hook context" data-flow subsection.
- `managedInstructions` and the Kiro appendix: notices and retry guidance.
- Release notes.
- A clean-room entry.
- The ledger and a regenerated `docs/capability-inventory.md`.

### Data Models

| Artifact | Location | Schema |
|---|---|---|
| Hook session state | `.pyra/intelligence/hooks/<session>.json` (unsafe IDs hashed) | `{schema_version:1, cited:[ID], updated_at}` |
| `_meta.omitted[]` | MCP result (`intelligence.ToolMeta.Omitted`) | `{class, count, retry?}` |
| Tool configuration | `.okf/config.yaml` `mcp.tools` | `{profile, add[], remove[]}` |
| Hook configuration | `.okf/config.yaml` `hooks` | `{briefing_max_chars}` |

### Error Handling

- **Hooks.** Any payload parse error, store error, timeout, or panic results in no output and exit 0 (REQ-302–REQ-304). The same applies to an unknown host or event, and to a `cwd` outside any Pyra store. A missing session ID uses `cwd`+`ppid` as the key. A corrupt state file is replaced.
- **Unknown profile names or tool names in `add`/`remove`.** The server starts with the plain `default` profile, ignoring `add` and `remove`, and prints a stderr warning naming each unknown value. Naming an always-registered tool in `add` or `remove` prints a warning and is ignored, without the fallback.
- **Budget.** Shedding cannot fail. In the worst case one item remains with elided fields and valid JSON.

### Testing Strategy

- **Hooks.**
  - Per-host stdin payload fixtures for both events, with golden output: governed, ungoverned, and a repeated artifact within a session.
  - A fake slow store to prove the timeout.
  - An injected panic to prove the silent exit 0.
  - A test that the output never contains permission-decision fields.
  - A test that the state files are the only writes.
- **Installers.** Install and uninstall with and without `--context` on configurations containing unrelated hooks and existing gate entries. Idempotent reinstall. Kiro crew multi-agent installation. Per-marker `status` output.
- **Budget.** Shed-order correctness, retry arguments that fetch the removed items, single oversized item elision, valid JSON under random oversized results (a property test), and the estimator shared with `compression_stats`.
- **Profiles.** Each profile's tool list, add/remove ordering, `--tools` precedence, authority tools always present, unknown-name fallback with a warning, and opt-in tool annotations (using a test-only opt-in spec).
- **Invariants.** Gate goldens byte-compared, a boundary test for `internal/hookctx` (Canon packages and the gate command may not import it), a no-network helper over hooks and budgeting, and determinism of hook output with fixed session state.

## Constraints

- Hooks never block or alter tool calls and never exceed 2 seconds.
- Context hooks are opt-in.
- Gate hook entries remain byte-identical.
- No change to `internal/canon/`.
- Host formats are taken from host documentation, never from reference-implementation source.

## Rationale

- **One hidden `pyra hooks run` command for all hosts.** This keeps host-specific parsing and rendering in one tested package, and the installed hook lines stay short.
- **Reusing change-gate governance.** The notice then cites exactly the artifacts the gate would enforce, so the agent sees the same authority before and after the edit.
- **A Canon-only store load.** Governance needs only Canon. Skipping the Reference tier and the search index brings the hook well inside its deadline without changing `store.Load`.
- **Item shedding with retry arguments instead of reference stores.** This is stateless and needs no expiring cache. A generic `offset` window in `CallTool` gives every paged tool the same retrieval path, and chunked retries keep each retried page within the budget.
- **An offline estimator.** It keeps budgeting on the same estimator as `compression_stats` while honouring the no-network rule, without changing the behavior of the existing tools.
- **Registering every tool, then filtering.** This keeps registration code unchanged and guarantees that authority tools, which sit outside the catalog, cannot be filtered.

## Alternatives

- **Inject governing Canon into every prompt through `UserPromptSubmit`.** Rejected. It costs too much noise and too many tokens.
- **A durable omission store with reference IDs.** Deferred. Retry arguments give the same recovery without state.
- **Default-on context hooks.** Deferred until `hooks stats` (Should) shows value.
- **Kiro CLI 3.0 standalone hook files (`.kiro/hooks/*.json`, `SessionStart`/`PreToolUse`).** Deferred. The gate hook still uses the agent-configuration format, and both hook kinds should move together.
- **Profiles and budgeting on the HTTP `/mcp` face.** Deferred. That face has a fixed tool list and no character limit today.

## Accessibility

Hook text is plain, labelled prose with artifact IDs and titles. No colour or glyph carries meaning.

## Style Guidance

Host-specific code is confined to `hookctx.Parse` and `hookctx.Render`. Managed markers are constants in `internal/hooks`.

## Open Questions

1. Resolved: the payload and additional-context fields for Claude Code `SessionStart`/`PreToolUse`, Codex `SessionStart`/`PreToolUse`, and Kiro CLI `agentSpawn`/`preToolUse` were confirmed from each host's documentation. They are recorded in `internal/hookctx/hosts.go` and pinned by fixtures.
2. Should `lean` be the default profile when Pyra detects it was launched by Kiro CLI? Not adopted in this slice: `default` applies everywhere.

## Related Requirements

- OKF-0YN6M5Y66N4R
- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-6XT62SP2VB99
- OKF-9YDTJPJ59W6X
- OKF-BGBM6E7V1CPH
- OKF-DEBA7FA1Z6A5
- OKF-E6BA6PHEFK4Q
- OKF-SGZ2E6T4HZZM

