---
schema_version: 1
id: OKF-YJ4EQ58FKYRT
type: design
---

# Design Document — Kiro CLI, Kiro Crew, and sub-module Canon integration

## Context

Pyra already recognizes Kiro as a supported agent tool: `pyra init --agent kiro`
writes `.kiro/settings/mcp.json`, the `kiroCLIInstaller` manages `postToolUse`
gate hooks in `.kiro/agents/*.json`, and the `kiroIDEInstaller` writes
`.kiro/hooks/pyra-gate.json`. The generic `AGENTS.md` managed section covers
single-agent workflows. The approved requirements call for three enhancements:
elevating kiro-cli to the primary harness, making Pyra's authority workflow
function under Kiro Crew's director-subagent topology, and supporting sub-module
`.okf` stores so monorepo teams get isolated Canon with cross-module references.

## User Need

A developer using Kiro CLI as their coding agent should get a fully functional
Pyra setup from one `pyra init --agent kiro` invocation: MCP server, CLI and IDE
hooks, and instructions that speak in Kiro-native terms. A team using Kiro Crew
should get the same, plus a multi-agent protocol that lets the director
distribute Canon context to subagents efficiently and consolidate gate checks.
A monorepo team should be able to run `pyra init` in a service subdirectory and
get isolated Canon that their gate validates independently, while still
referencing shared platform decisions from the root store.

## Design

The design touches five packages and the managed instruction template. No
changes touch `internal/canon/...`, the gate, or the deterministic authority
path. The scope is: agent configuration, hooks, managed instructions, retrieval
ranking, and sub-module store resolution.

```mermaid
flowchart TB
  subgraph Init["pyra init --agent kiro"]
    MCP[".kiro/settings/mcp.json"]
    CLI["kiroCLIInstaller\n.kiro/agents/*.json hooks"]
    IDE["kiroIDEInstaller\n.kiro/hooks/pyra-gate.json"]
    AM["AGENTS.md\nkiro-aware managed section"]
  end

  subgraph Crew["pyra init --agent kiro --crew"]
    AllHooks["install hooks into\nALL .kiro/agents/*.json"]
    CrewProto["multi-agent protocol\nin AGENTS.md"]
  end

  subgraph Retrieval["get_context scope parameter"]
    Scope["scope: path/dir/symbol-id"]
    Budget["token_budget (existing)"]
    Rank["Canon governing scope\nranked higher"]
  end

  subgraph SubModule["sub-module Canon"]
    SubInit["pyra init in services/auth/"]
    SubOKF["services/auth/.okf/config.yaml"]
    SubGate["pyra gate services/auth/"]
    Recursive["pyra gate --recursive"]
    AncestorWalk["ancestor store walk\nfor cross-module refs"]
  end

  Init --> MCP
  Init --> CLI
  Init --> IDE
  Init --> AM
  Crew --> AllHooks
  Crew --> CrewProto
  Scope --> Rank
  Budget --> Rank
  SubInit --> SubOKF
  SubGate --> SubOKF
  Recursive --> SubGate
  AncestorWalk --> SubGate

### 1. Kiro-aware `pyra init` (REQ-101 through REQ-106)

When `kiro` is in the selected agent set:

1. **MCP config** — unchanged, `.kiro/settings/mcp.json` via `renderMCPJSON`.
2. **Auto-hook install** — after the agent plan is built and applied, `pyra init`
   detects the `.kiro/` directory and invokes the `kiroIDEInstaller` and
   `kiroCLIInstaller` automatically, without the user separately requesting hook
   installation. This is the "primary harness" semantic: selecting `kiro` means
   the full Kiro integration surface, not just MCP.
3. **Kiro-specific AGENTS.md section** — the `managedInstructions` template gains
   a conditional Kiro appendix when the selected agent set includes `kiro`. The
   appendix maps Pyra lifecycle to kiro-native concepts:
   - Specs live at `.kiro/specs/` (already a configured `spec_root`)
   - MCP tools are accessed through the harness's tool bridge (no manual server
     URL)
   - Hooks run automatically on `postToolUse` and file save
   - `pyra gate`, `pyra project`, `pyra relationships` are invoked through the
     harness's command execution

#### Implementation: `internal/agents`

`renderAgents` currently emits a static `managedInstructions` string. Change it
to accept an `agents.RenderOptions` struct:

```go
type RenderOptions struct {
    Selected []ID    // which agents are being configured
    Crew     bool    // whether --crew was used
}

func renderAgents(existing string, opts RenderOptions) (string, error)
```

The function composes the instruction text from:
- `managedInstructions` (the existing base, unchanged for all agents)
- `kiroAppendix` (appended when `hasID(opts.Selected, Kiro)`)
- `crewAppendix` (appended when `opts.Crew`)

The appendix constants are defined in `agents.go` alongside
`managedInstructions`, using the same raw-string + concat pattern.

#### Implementation: `internal/agents/config.go`

`BuildPlan` gains a `crew bool` parameter (or a `BuildOptions` struct to keep
the signature extensible):

```go
type BuildOptions struct {
    StoreRoot string
    Selected  []ID
    Crew      bool
}

func BuildPlan(opts BuildOptions) (Plan, error)
```

When `Crew` is true and `Kiro` is not in `Selected`, `BuildPlan` returns an
error (REQ-603).

The `renderAgents` call inside `BuildPlan` passes the `RenderOptions` through.

#### Implementation: hook auto-install

`pyra init`'s implementation (in `internal/cli/init.go`) already calls
`hooks.Installers()` when inside a git repo. Add logic: when `kiro` is in the
selected agents, also invoke the `kiroIDEInstaller` and `kiroCLIInstaller`
regardless of whether git hooks are being installed. The hook context is already
available (store root + config). This is a CLI-level change, not a library
change; the hook installers are already correct.

### 2. Multi-agent protocol in AGENTS.md (REQ-201 through REQ-207)

The `crewAppendix` is a Markdown section appended to the managed block when
`opts.Crew` is true. It contains principle-based instructions, not executable
contracts:

```
### Multi-agent authority protocol (Kiro Crew)

When orchestrating subagents:

#### Director responsibilities
- Retrieve applicable Canon once via `get_context` (with `scope` if the work
  is area-specific) and distribute the grounded context (artifact IDs, status,
  relationships, and governing requirement text) to each subagent's task prompt.
- Run `pyra gate .` once after all subagent changes are merged, not per-subagent.
- Run `pyra relationships . --summary --validate` after merge to catch
  cross-artifact integrity issues from concurrent edits.
- Only the director or a human may approve, project, or change the status of
  Canon artifacts.

#### Subagent responsibilities
- Treat authority context received from the director as binding. Do not re-query
  the MCP server unless you modify a Canon artifact.
- If you modify a Canon artifact, re-ground via `get_context` or `get_artifact`
  before proceeding and notify the director of the change.
- Do not run `pyra gate` independently; the director consolidates gating.
- Do not approve, project, or change status of Canon artifacts.
```

This section is NOT emitted when `opts.Crew` is false (REQ-207). The base
`managedInstructions` (Plan / Implement / Review) remain unchanged for all
agents and all modes.

### 3. Crew-aware hook installation (REQ-301 through REQ-305)

#### `--crew` flag semantics

`pyra init --agent kiro --crew` modifies only the `kiroCLIInstaller` behavior:
instead of the existing single-agent-selection logic (`selectAgent`), it
installs the `postToolUse` hook into **every** `.kiro/agents/*.json` file.

Implementation: add a `Crew bool` field to `hooks.Context`. When `Crew` is
true, `kiroCLIInstaller.Install` iterates `listAgents` and installs into each,
rather than calling `selectAgent`. If no agents exist, it creates `pyra.json`
(same as current zero-agent behavior) (REQ-302).

```go
type Context struct {
    StoreRoot string
    Config    config.Config
    KiroAgent string // explicit selection (--kiro-agent)
    Crew      bool   // install into all agents
}
```

When both `KiroAgent` and `Crew` are set, `BuildPlan` (or the CLI flag
validation in `init.go`) returns an error before any writes (REQ-304).

Uninstall already iterates all agent configs and removes pyra-managed entries
(REQ-305 is already satisfied by the existing `Uninstall` implementation).

Idempotency (REQ-303) is already handled: `filterOutPyraCLI` removes existing
pyra entries before re-adding, so re-running with new agent configs only adds
to the new ones.

### 4. Scope-aware retrieval (REQ-401 through REQ-405)

Add an optional `scope` parameter to `get_context` and propagate it through
retrieval as a ranking boost, never a filter.

#### MCP registration change

```go
s.mcpServer.AddTool(mcp.NewTool("get_context",
    // ...existing params...
    mcp.WithString("scope",
        mcp.Description("File path, directory, or symbol-id pattern to bias "+
            "retrieval toward governing Canon. Influences ranking, not filtering.")),
), s.handleGetContext)
```

#### Retrieval change: `internal/retrieval`

Add `Scope string` to `retrieval.Options`:

```go
type Options struct {
    TokenBudget int
    Limit       int
    Compression compress.Level
    Scope       string // optional: path, directory, or symbol-id prefix
}
```

In `Assemble`, after `rank(hits)`, apply a scope boost: for each hit whose
Canon body contains a literal reference to a path or symbol-id matching the
scope, multiply its score by a constant factor (e.g., 2.0) and re-sort. This
uses the same literal-reference matching that `changegate` already uses for
governance detection — it's deterministic and does not require the fuzzy search
index.

```go
func scopeBoost(hits []store.Hit, scope string) {
    if scope == "" {
        return
    }
    for i := range hits {
        if hits[i].Item.Tier == store.TierCanon && bodyReferencesScope(hits[i].Item, scope) {
            hits[i].Score *= 2.0
        }
    }
    rank(hits) // re-sort with boosted scores
}
```

`bodyReferencesScope` checks whether the Canon artifact's body contains a
literal file path or symbol-id whose path component matches `scope` (prefix
match for directories, exact match for files). This is a substring/prefix check
on the prose, not a fuzzy search — same mechanism as `changegate`'s governance
matching.

The scope boost happens **after** the standard rank, so Canon-first ordering is
preserved (a Canon artifact without scope relevance still ranks above a
Reference article with scope relevance). The boost only re-orders *within* the
Canon tier and *within* the Reference tier.

When `scope` is empty, `scopeBoost` is a no-op (REQ-405).

#### MCP handler change

`handleGetContext` reads the `scope` arg and passes it into either the
`contextUnified` path (Canon store present) or ignores it for legacy Reference-
only stores (scope is meaningless without Canon governance):

```go
scope := getArgString(args, "scope")
// ...
if s.store != nil && s.store.HasCanon() {
    return s.contextUnified(query, tokenBudget, compressionStr, scope)
}
```

### 5. Concurrent gate safety (REQ-501 through REQ-504)

`pyra gate` is already a pure function of repository state: it reads Canon
files, validates, checks relationships, and emits findings. It writes nothing
(no lock files, no caches, no state files). Multiple concurrent invocations
each read the files independently.

**REQ-501/REQ-504**: Already satisfied. Verification: add a test that runs two
`gate` invocations concurrently on the same fixture and asserts identical output
and no errors.

**REQ-502**: The gate reads all Canon files at the start via `store.Load`, which
calls `canon.LoadCorpus`. This is a directory walk that reads each file once.
If a concurrent write is mid-flight, the worst case is reading a partially
written file (which would fail validation honestly, not silently). This is
acceptable for advisory gate hook invocations; the director's final consolidated
gate runs after all writes are complete.

**REQ-503**: The `crewAppendix` instructions (§2 above) tell subagents not to
run `pyra gate` independently. The `postToolUse` hook still fires (it's a
harness behavior Pyra doesn't control), but the AGENTS.md instructions tell the
agent to treat automatic gate results during Crew work as informational, not
blocking. No code change needed beyond the instruction text.

### 6. `--json` structured output (REQ-104)

`pyra gate` already supports `--json` and `--sarif` output flags. `pyra project`
and `pyra relationships` also support `--json`. This requirement is already
satisfied. Verification: confirm by reading the CLI flag registrations in
`internal/cli/`.

### 7. Sub-module Canon discovery and isolation (REQ-701 through REQ-708)

A sub-module is any subdirectory that contains its own `.okf/config.yaml`. No
registration, manifest, or parent-store modification is required. The existing
`config.Load(storeRoot)` and `store.Load(storeRoot, cfg)` already accept an
arbitrary directory — the sub-module model reuses this by passing the
subdirectory as the store root.

#### Store root resolution (unchanged)

Every Pyra CLI command already takes an optional `[store]` positional argument
(default `.`). Running `pyra gate services/auth/` loads
`services/auth/.okf/config.yaml` and validates only the Canon under that sub-
module's configured `canon_roots`. Running `pyra gate .` at the monorepo root
loads the root `.okf/config.yaml` and validates only the root Canon. No change
to `config.Load`, `store.Load`, or `canon.LoadCorpus` is needed for basic
isolation (REQ-701, REQ-702, REQ-704).

#### Recursive gate: `--recursive` flag (REQ-703)

A new `--recursive` flag on `pyra gate` discovers sub-modules and runs the gate
for each independently:

```go
// discoverSubModules walks root for .okf/config.yaml files, returning each
// parent directory as a sub-module store root. The root itself is excluded
// (it is always gated separately). Walks honor .gitignore via the existing
// codeintel ignorer and stop at a configurable max depth (default 4).
func discoverSubModules(root string, maxDepth int) ([]string, error)
```

Implementation lives in a new file `internal/cli/gate_recursive.go` (CLI-level
orchestration, not library code). For each discovered sub-module:

1. `config.Load(subModuleRoot)` loads the sub-module config.
2. `gate.Run(subModuleRoot, cfg)` runs the isolated gate.
3. Results are collected and printed per-module, then merged into a single
   aggregate exit code (non-zero if any sub-module has a blocking finding).

The root store is always gated first (using its own config), then each
sub-module in sorted path order for determinism. The `--json` and `--sarif`
output modes emit an array of per-module results.

#### Cross-module reference resolution (REQ-705, REQ-706)

When the gate or relationship check runs on a sub-module and encounters a
reference to an artifact ID that doesn't exist in the sub-module's corpus, it
performs an **ancestor store walk**:

```go
// resolveAncestor walks parent directories from storeRoot toward the
// repository root (detected via .git/ or filesystem boundary), looking for
// .okf/config.yaml files. For each ancestor store found, it loads the Canon
// corpus and checks whether the target ID exists. Returns the resolved
// artifact or nil.
func resolveAncestor(storeRoot, targetID string) (*canon.Artifact, error)
```

This function lives in a new file `internal/store/ancestor.go`. It is called
only during relationship integrity checking (`relate.Build` / `relate.Check`),
not during normal store loading. The existing relationship integrity code
reports `relationship-target-not-found` for unresolved references — the
ancestor walk extends the resolution scope before that check fires.

Implementation constraints:
- The walk stops at the first `.git/` directory or filesystem root.
- Each ancestor store is loaded read-only and discarded after resolution (no
  caching across calls — keeps the gate a pure function).
- If an ancestor store's config is malformed or its Canon is corrupt, the
  reference is treated as unresolved (not a crash) (REQ-706).
- Sibling sub-modules are NOT searched (only ancestors). A reference from
  `services/auth/` to an artifact in `services/payments/` must be declared
  in the root store or remain unresolved.

#### MCP server scoping (REQ-707, REQ-708)

`pyra serve <path>` already accepts a store root argument. When pointed at a
sub-module directory, it serves only that sub-module's Canon and Reference.
Cross-module references that cannot be resolved locally are included in
`get_related` and `code_for_artifact` responses as `unresolved` entries (the
existing unresolved pattern), not silently dropped.

When started at the monorepo root, the server serves only root-level Canon.
This is the current behavior — no change needed.

For Crew scenarios where subagents work on different sub-modules, the director
can either:
- Start one MCP server per sub-module (each subagent gets its own via the
  harness), or
- Use the root-level server with the `scope` parameter on `get_context` to
  bias toward the relevant sub-module's Canon.

The instructions in the `crewAppendix` recommend the `scope` parameter approach
as the simpler default.

### 8. Sub-module and Crew integration for retrieval (REQ-801 through REQ-805)

The `scope` parameter from §4 naturally composes with sub-module stores:

- When the MCP server is started on a sub-module store root, `get_context`
  searches only that sub-module's Canon and Reference. The `scope` parameter
  further refines ranking within that sub-module.
- When the MCP server is started on the monorepo root, `get_context` with a
  `scope` of `services/auth/` boosts root-level Canon that governs the auth
  service directory. The root server does NOT implicitly include the auth
  sub-module's Canon (it has no knowledge of sub-module stores).

The `crewAppendix` instructions (§2) are extended to include sub-module
guidance:

```
#### Sub-module Canon in Crew
- When assigning a subagent to a specific service, include that service's Canon
  artifact IDs and the root-level shared Canon artifact IDs in the task context.
- For service-scoped work, use `get_context` with `scope` set to the service
  directory to prioritize that service's governing Canon.
- Cross-module references (to root or sibling artifacts) must be declared in the
  relevant Canon; the gate resolves them via ancestor store walk.
```

`pyra project` inside a sub-module (REQ-803) already works correctly: it reads
`config.Load(subModuleRoot)` which returns the sub-module's `canon_roots`, and
`mapTargetPath` uses `cfg.CanonRoots[0]` as the target. No change needed.

`pyra relationships --summary --validate` inside a sub-module (REQ-804) reports
the sub-module's internal integrity. Cross-module references that fail ancestor
resolution are reported as `relationship-target-not-found`, same as any other
unresolved reference.

## Constraints

1. No changes to `internal/canon/...` or the gate's deterministic behavior.
2. The managed instructions are advisory text, not executable hooks — agents may
   ignore parts. Keep the multi-agent section concise and principle-based.
3. Scope-aware retrieval is a ranking boost, never a filter. No Canon artifact
   becomes invisible because of scope.
4. The `--crew` flag is explicit opt-in. Auto-detection of Crew from multiple
   agent configs would misfire for repositories that have multiple agent configs
   for non-Crew reasons (e.g., testing different configurations).
5. Backward compatibility: all existing tests must pass unchanged. Non-kiro
   agents produce identical output. Single-store repositories are unaffected
   by sub-module changes.
6. Sub-module discovery is bounded (max depth 4 by default) to prevent
   unbounded walks in large monorepos.
7. Ancestor store resolution is read-only, uncached, and degrades to
   "unresolved" on any error — the gate remains a pure function.

## Rationale

**Why conditional AGENTS.md rather than separate files?** The managed section
is one block in one file, delimited by markers. Adding kiro/crew appendices
inside the same block is the minimum change that the existing `renderAgents`
architecture supports. Separate files (e.g., `.kiro/agents/pyra-instructions.md`)
would require Kiro to discover and load them, which is not a documented Kiro
capability.

**Why scope boost rather than scope filter?** The authority invariant: all
accepted Canon is valid everywhere. A subagent working on "auth" must still see
a Canon decision that says "all services must use mTLS" even if that decision
doesn't literally reference the auth directory. Filtering would hide it; boosting
keeps it reachable but ranks auth-specific Canon higher.

**Why `--crew` flag instead of auto-detect?** A repository may have multiple
`.kiro/agents/*.json` files for reasons other than Crew (different model configs,
testing). The flag makes the intent explicit and avoids surprising hook
installation into all agent configs.

**Why not a new package?** Kiro/Crew changes fit into existing packages:
`internal/agents`, `internal/hooks`, `internal/retrieval`, `internal/mcp`.
Sub-module adds two small files: `internal/cli/gate_recursive.go` (CLI
orchestration for `--recursive`) and `internal/store/ancestor.go` (ancestor
walk for cross-module refs). These are minimal additions, not new packages.

## Alternatives

**Per-subagent MCP server instances.** Each subagent could get its own Pyra MCP
server process with a pre-configured scope. Rejected: the server is stateless
and read-only, so sharing one instance is simpler and wastes fewer resources.
The `scope` parameter achieves the same retrieval targeting without process
multiplication.

**Executable multi-agent protocol.** Instead of advisory AGENTS.md text, Pyra
could expose MCP tools for agent coordination (`claim_work`, `release_work`,
`register_subagent`). Rejected: this couples Pyra to a specific orchestration
model and adds mutable state to the read-only MCP server, violating Design
Principle 6 ("Writes happen outside the serve path").

**Director-only gate hook.** Only install the gate hook in the director's agent
config, not subagents. Rejected: Pyra can't reliably distinguish director from
subagent configs, and having the hook in all configs is safe — the instructions
tell subagents to treat results as informational.

**Single root-level MCP server vs. sub-module-aware server.** The MCP server
could auto-discover sub-modules and serve a union of all Canon. Rejected: this
breaks isolation (a sub-module's Canon leaks into root queries), adds implicit
coupling, and makes the server non-deterministic (adding a sub-module changes
root query results). Each store root gets its own server scope.

**Explicit sub-module manifest.** Instead of filesystem discovery (`--recursive`
walks for `.okf/config.yaml`), require a `sub_modules:` list in the root config.
Rejected: adds a synchronization burden (root config must be updated when
sub-modules are added/removed). Filesystem discovery is the Git model — a
sub-module is self-describing via its own `.okf/config.yaml`, just as a Git
submodule is self-describing via `.git`.

**Sibling module resolution.** Allow `services/auth/` Canon to reference
artifacts in `services/payments/` directly. Rejected: this creates an unbounded
resolution graph and makes the gate's resolution scope dependent on the
repository's directory structure rather than the explicit authority hierarchy.
Shared artifacts belong in the root store; service-specific artifacts stay in
their sub-module.

## Accessibility

No user-facing UI changes. The AGENTS.md instructions are plain Markdown
readable by any text viewer. MCP tool parameters use descriptive names and
descriptions.

## Style Guidance

The kiro and crew appendices in AGENTS.md follow the same terse, imperative
style as the existing managed instructions: verb-first bullets, backtick-quoted
commands, no hedging.

## Open Questions

None block approval. The exact wording of the AGENTS.md appendices, the default
max depth for recursive discovery, and the ancestor walk termination heuristic
(`.git/` vs. filesystem root) can be refined during implementation.

