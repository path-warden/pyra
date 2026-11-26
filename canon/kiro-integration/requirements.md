---
schema_version: 1
id: OKF-0YN6M5Y66N4R
type: requirement
---

# Requirements Document — Kiro CLI, Kiro Crew, and sub-module Canon integration

## Problem

Pyra treats Kiro as one of many supported agent tools: it writes an MCP server entry, installs a `postToolUse` gate hook into a single agent config, and generates the same single-agent `AGENTS.md` instructions given to every tool. This is adequate for a solo Kiro CLI session but does not address two realities of the Kiro platform:

1. **Kiro CLI is the harness Pyra runs inside.** Unlike Claude Code or Codex, the kiro-cli is the runtime that launches Pyra's own MCP server, executes its hooks, and mediates the agent's access to tools and files. Pyra's initialization, hook installation, and managed instructions should recognize this relationship and exploit it: tighter lifecycle integration, structured output where the harness can consume it, and first-class support for the harness's agent configuration model (`.kiro/agents/*.json`).

2. **Kiro Crew enables multi-agent orchestration.** A director (primary) agent decomposes work and delegates to subagents that run concurrently, each with its own context window, tool access, and optional role constraints. Pyra's authority workflow — discover Canon, respect it during implementation, gate before completion — must work correctly and efficiently when several agents touch the same repository simultaneously. Today the managed instructions assume a single agent, Canon retrieval is role-unaware, and the gate hook fires in every agent without coordination.

3. **Monorepo sub-module Canon.** Many organizations use a monorepo where independent services or teams coexist. Each service has its own requirements, designs, and decisions that may not apply to other services. Today Pyra has one flat Canon corpus per store root — every artifact is visible to every query and every gate run. A payments team's Canon about PCI compliance should not clutter the frontend team's context, and a service-local gate should validate only that service's Canon without noise from unrelated modules. Sub-module `.okf` configurations with their own `canon_roots` allow each service to own its Canon while still enabling cross-module references for shared platform decisions.

The minimum viable change makes Pyra a first-class participant in the single-agent kiro-cli loop, the multi-agent Kiro Crew topology, and the monorepo sub-module Canon model, without changing the authority engine or the gate's deterministic behavior.

## Requirements

### Requirement 1: Kiro CLI as primary harness

#### Acceptance Criteria

- [REQ-101] WHEN `pyra init` runs with the `kiro` agent selected THEN Pyra SHALL generate a `.kiro/settings/mcp.json` entry that the kiro-cli can discover and launch without manual configuration.
- [REQ-102] WHEN `pyra init` runs with the `kiro` agent selected inside a directory containing a `.kiro/` tree THEN Pyra SHALL additionally install the Kiro CLI `postToolUse` gate hook and the Kiro IDE on-save hook, without requiring the user to separately select hook targets.
- [REQ-103] WHEN Pyra's MCP server is launched by the kiro-cli THEN the server SHALL detect the kiro-cli environment and expose harness-aware metadata in its tool annotations (read-only, idempotent, destructive markers) so the harness can enforce its tool-use policy.
- [REQ-104] WHEN the kiro-cli invokes a Pyra CLI command (gate, project, relationships, rebuild) THEN Pyra SHALL support a `--json` output mode that returns structured results the harness can parse, route, and display without screen-scraping text.
- [REQ-105] WHEN `pyra init --agent kiro` runs and an `AGENTS.md` is created or updated THEN the managed instruction section SHALL include kiro-cli-specific guidance: how to use the harness's MCP tool bridge, how hooks integrate with the harness lifecycle, and how to invoke Pyra's CLI through the harness's command execution surface.
- [REQ-106] WHEN `pyra init --agent kiro` runs THEN the `AGENTS.md` managed section SHALL map the Pyra authority lifecycle to the kiro-cli's native concepts (tool calls, agent configs, specs directories at `.kiro/specs/`, and hook events) rather than requiring translation from another tool's terminology.

### Requirement 2: Multi-agent (Kiro Crew) awareness in managed instructions

#### Acceptance Criteria

- [REQ-201] WHEN the managed `AGENTS.md` section is generated and the kiro agent is selected THEN the instructions SHALL include a multi-agent authority protocol that tells a director agent how to distribute Canon context and authority constraints to subagents.
- [REQ-202] The multi-agent protocol SHALL instruct the director to retrieve applicable Canon and authority decisions once and pass the grounded context (artifact IDs, status, relationship edges, and governing requirements) to each subagent as part of its task assignment, rather than having every subagent independently call the MCP server.
- [REQ-203] The multi-agent protocol SHALL instruct subagents that receive authority context from the director to treat it as binding without re-querying, unless the subagent modifies a Canon artifact, in which case it SHALL re-ground via the MCP server before proceeding.
- [REQ-204] The multi-agent protocol SHALL instruct the director to consolidate gate checks: run `pyra gate` once after all subagent work is merged rather than after each subagent's individual changes.
- [REQ-205] The multi-agent protocol SHALL instruct subagents that they MUST NOT approve, project, or change the status of Canon artifacts; only the director or a human may do so.
- [REQ-206] The multi-agent protocol SHALL instruct the director to run `pyra relationships . --summary --validate` after merging subagent changes to verify cross-artifact integrity introduced by concurrent edits.
- [REQ-207] WHEN a non-kiro agent is selected THEN the managed instructions SHALL NOT include the multi-agent protocol, preserving backward compatibility for single-agent tools.

### Requirement 3: Crew-aware Kiro CLI agent configuration

#### Acceptance Criteria

- [REQ-301] WHEN `pyra init --agent kiro` detects or is told that the repository uses Kiro Crew (presence of multiple `.kiro/agents/*.json` files or an explicit `--crew` flag) THEN Pyra SHALL install the `postToolUse` gate hook into every existing agent config, not just the first or a single selected one.
- [REQ-302] WHEN `pyra init --agent kiro --crew` runs and no agent configs exist THEN Pyra SHALL create a `pyra.json` agent config with a director role hint and the gate hook, matching the existing single-agent creation behavior.
- [REQ-303] WHEN a new `.kiro/agents/<name>.json` is created after initialization THEN `pyra init --agent kiro` run again SHALL install the gate hook into the new config without duplicating hooks in already-configured agents.
- [REQ-304] WHEN `--kiro-agent <name>` is provided alongside `--crew` THEN Pyra SHALL reject the conflicting flags before writing any files and explain that `--crew` configures all agents while `--kiro-agent` targets one.
- [REQ-305] WHEN uninstalling Kiro hooks THEN Pyra SHALL remove the pyra-managed hook entry from every agent config, regardless of whether `--crew` was used at install time.

### Requirement 4: Role-scoped Canon retrieval for subagents

#### Acceptance Criteria

- [REQ-401] WHEN the MCP `get_context` tool is called with a `scope` parameter (a file path, directory, or symbol-id pattern) THEN the retrieval SHALL prefer Canon artifacts that govern the scoped area, ranking them higher in the budgeted projection.
- [REQ-402] WHEN the MCP `get_context` tool is called with a `budget` parameter that is smaller than the default THEN the retrieval SHALL compress more aggressively while preserving Canon-first ordering and verbatim requirement text.
- [REQ-403] WHEN a subagent calls `get_context` with both a scope and a reduced budget THEN the result SHALL contain at minimum the governing Canon artifact IDs, their status, and their requirement text, even if Reference material is entirely elided.
- [REQ-404] The `scope` parameter SHALL NOT change which Canon artifacts are valid or accepted; it SHALL only influence ranking within the budgeted projection.
- [REQ-405] WHEN `get_context` is called without a `scope` parameter THEN its behavior SHALL remain identical to the current implementation.

### Requirement 5: Concurrent gate safety

#### Acceptance Criteria

- [REQ-501] WHEN multiple agents run `pyra gate` concurrently against the same working tree THEN each invocation SHALL produce correct, complete results without corrupting state or producing partial output.
- [REQ-502] WHEN `pyra gate` runs while another agent is actively writing files THEN the gate SHALL operate on a consistent snapshot of the Canon directory (files read at invocation time) and SHALL NOT interleave reads across concurrent writes.
- [REQ-503] WHEN the gate hook fires in a subagent's `postToolUse` and the director has instructed consolidated gating THEN the subagent's managed instructions SHALL tell it to skip or defer the automatic gate invocation, reducing redundant work.
- [REQ-504] `pyra gate` SHALL remain a pure function of repository state with no side effects (no lock files, no shared mutable caches) so that concurrent invocations are inherently safe.

### Requirement 6: Safety, compatibility, and verification

#### Acceptance Criteria

- [REQ-601] WHEN a repository does not use Kiro THEN `pyra init` without the `kiro` agent SHALL produce byte-identical output to the current implementation.
- [REQ-602] WHEN a repository uses Kiro as a solo agent (no Crew) THEN `pyra init --agent kiro` without `--crew` SHALL produce equivalent output to the current implementation plus any new kiro-specific `AGENTS.md` guidance.
- [REQ-603] WHEN the `--crew` flag is used without `--agent kiro` THEN Pyra SHALL reject the invocation before writing any files and identify the incompatible input.
- [REQ-604] The implementation SHALL have automated tests covering: solo kiro init, crew init with no existing agents, crew init with existing agents, crew init idempotency, hook install across multiple agents, `--crew` and `--kiro-agent` conflict, scope-aware retrieval ranking, concurrent gate invocation, and backward compatibility with non-kiro agents.
- [REQ-605] The existing authority architecture boundary tests SHALL continue to pass after all changes, proving no intelligence or agent-setup code has leaked into `internal/canon/`.
- [REQ-606] WHEN `pyra gate` is invoked THEN its findings, ordering, severity, exit status, and SARIF output SHALL remain identical regardless of whether Crew-aware initialization was used.

### Requirement 7: Sub-module Canon discovery and isolation

#### Acceptance Criteria

- [REQ-701] WHEN a subdirectory of a monorepo contains its own `.okf/config.yaml` with `canon_roots` THEN `pyra gate <subdir>` SHALL validate only the Canon artifacts under that sub-module's configured roots, not the entire monorepo's Canon.
- [REQ-702] WHEN `pyra gate` is run at the monorepo root THEN it SHALL validate the root-level Canon defined by the root `.okf/config.yaml` without descending into sub-module stores.
- [REQ-703] WHEN `pyra gate` is run with a `--recursive` flag at the monorepo root THEN it SHALL discover every sub-module `.okf/config.yaml` under the root, run the gate for each sub-module independently, and report per-module results with a single aggregate exit code.
- [REQ-704] WHEN `pyra init` is run in a subdirectory THEN it SHALL create a `.okf/config.yaml` and Canon roots scoped to that subdirectory without modifying any parent or sibling store configuration.
- [REQ-705] WHEN a sub-module's Canon artifact references an artifact ID from the root or a sibling module THEN the relationship integrity check SHALL resolve the reference if the referenced artifact is discoverable from a parent store on the path to the repository root.
- [REQ-706] WHEN a sub-module's Canon artifact references an artifact ID that cannot be resolved locally or in any ancestor store THEN the gate SHALL report a relationship-target-not-found finding, consistent with the existing behavior for unresolved references.
- [REQ-707] WHEN the MCP server is started with a sub-module store root THEN it SHALL serve only that sub-module's Canon and Reference, with cross-module references reported as unresolved citations rather than silently dropped.
- [REQ-708] WHEN `pyra serve` is started at the monorepo root THEN it SHALL serve only the root-level Canon, not an implicit union of all sub-module stores.

### Requirement 8: Sub-module Canon and Crew integration

#### Acceptance Criteria

- [REQ-801] WHEN the `get_context` MCP tool is called with a `scope` parameter that maps to a sub-module directory THEN the retrieval SHALL prefer Canon from that sub-module's store, followed by root-level Canon, followed by Reference material.
- [REQ-802] WHEN a Kiro Crew director assigns a subagent to work on a specific service subdirectory THEN the `AGENTS.md` multi-agent protocol SHALL instruct the director to include the sub-module's Canon artifact IDs and the root-level shared Canon artifact IDs in the subagent's task context.
- [REQ-803] WHEN `pyra project` is run inside a sub-module directory THEN it SHALL project the spec into that sub-module's Canon root, not the monorepo root's Canon root.
- [REQ-804] WHEN `pyra relationships --summary --validate` is run inside a sub-module THEN it SHALL report the sub-module's internal relationship integrity and flag cross-module references that cannot be resolved from ancestor stores.
- [REQ-805] Sub-module Canon isolation SHALL NOT prevent a root-level gate from detecting that a sub-module exists; `pyra gate --recursive` SHALL discover sub-modules by walking for `.okf/config.yaml` files.

## Success Metrics

- A kiro-cli user running `pyra init --agent kiro` in a fresh repository gets a fully functional Pyra setup (MCP, hooks, instructions) with zero manual configuration.
- A Kiro Crew director agent can retrieve authority context once and distribute it to subagents, with all subagents respecting the authority without redundant MCP calls.
- The gate produces identical results whether run by one agent or five concurrent agents.
- Existing non-kiro agent setups are unaffected by any change.
- A monorepo team can run `pyra init` in their service subdirectory and get isolated Canon that does not pollute other teams' gate runs or context queries.
- Cross-module references resolve when the referenced artifact exists in an ancestor store.

## Risks

- **Kiro CLI / Crew API instability.** Kiro's agent configuration format (`.kiro/agents/*.json`) and Crew orchestration model may evolve. Pyra should depend only on documented, stable configuration surfaces and degrade gracefully when the expected structure is absent.
- **Over-engineering the multi-agent protocol.** The `AGENTS.md` instructions are advisory text, not executable contracts. If the protocol is too complex, agents will ignore parts of it. Keep the multi-agent section short and principle-based.
- **Scope creep into authority.** Role-scoped retrieval (Requirement 4) must influence ranking, never filtering. An artifact governing a subagent's scope must never become invisible because of a scope parameter.
- **Hook proliferation.** Installing gate hooks into every Crew agent config could create noise if the director consolidates gating. The deferred-gating instruction (REQ-503) mitigates this, but users may still see redundant hook output.
- **Sub-module discovery cost.** Recursive sub-module discovery via filesystem walk could be slow in large monorepos. Discovery should be bounded by depth or explicit configuration, not unbounded recursive search.
- **Cross-module reference fragility.** Ancestor store resolution adds a dependency on the parent store's Canon being present and valid. A missing or corrupt parent store should degrade gracefully to an unresolved reference, not a crash.

## Assumptions

- The kiro-cli agent configuration format is `.kiro/agents/<name>.json` with a `hooks.postToolUse` array, matching the structure the existing `kiroCLIInstaller` already targets.
- Kiro Crew orchestration is a director-subagent topology where the director assigns tasks via `hub`/`task` and subagents have independent context windows but share the same filesystem and MCP server.
- The `.kiro/settings/mcp.json` format uses the `mcpServers` key, matching the existing `renderMCPJSON` implementation.
- Subagents in a Crew topology can call MCP tools independently but benefit from receiving pre-retrieved context from the director to save budget.
- A sub-module is any subdirectory that contains its own `.okf/config.yaml`. There is no registration step beyond running `pyra init` in that directory.
- Cross-module references use the same `OKF-*` artifact ID scheme. The ancestor store walk stops at the repository root (detected via `.git/` or filesystem boundary).

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-DEBA7FA1Z6A5

