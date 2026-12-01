---
schema_version: 1
id: OKF-6XT62SP2VB99
type: requirement
---

# Requirements Document — Agent context hooks and MCP surface

## Problem

Pyra's agent hooks for Claude Code, Codex, and Kiro CLI run one command: the gate, after a file is written. The agent learns which Accepted Canon governs a file only if it remembers to call `find_decisions` or `get_context` first. OKF-1S8PK4X03JRA REQ-1204 requires hooks that inject repository context and freshness notices. Nothing currently does.

On the MCP side, results longer than `--max-result-chars` are cut at a character offset and followed by `...truncated`. The output is invalid JSON, it does not say what was lost, and there is no way to retrieve the rest. Every intelligence tool is always registered, although OKF-1S8PK4X03JRA REQ-1104 calls for a curated default surface with discoverable specialist tools.

This slice adds opt-in context hooks: a session-start briefing and an edit-time governing-Canon notice. It adds reversible, item-level response budgeting and configurable tool-surface profiles.

## Requirements

### Requirement 1 — Session-start briefing

- [REQ-101] WHEN a Claude Code or Codex session starts, or a Kiro CLI agent spawns, with context hooks installed THEN Pyra SHALL emit a briefing to the agent.
- [REQ-102] WHEN a briefing is emitted THEN it SHALL state the intelligence index freshness relative to the current HEAD.
- [REQ-103] WHEN a briefing is emitted THEN it SHALL state the number of Accepted Canon artifacts in the store.
- [REQ-104] WHEN a briefing is emitted THEN it SHALL list the ID and title of each Accepted Canon artifact governing a file changed in the working tree.
- [REQ-105] WHEN a briefing would exceed the configured character limit THEN Pyra SHALL trim whole list entries until it fits, using a default limit of 1,500 characters.

### Requirement 2 — Edit-time governing-Canon notice

- [REQ-201] WHEN an agent is about to edit or write a file governed by Accepted Canon with context hooks installed THEN Pyra SHALL emit a notice citing each governing artifact's ID and title.
- [REQ-202] WHEN a governing artifact has already been cited in the current session THEN Pyra SHALL omit it from later notices in that session.
- [REQ-203] WHEN the target file is governed by no Accepted Canon THEN the pre-edit hook SHALL emit no output.

### Requirement 3 — Hook safety and installation

- [REQ-301] WHEN a context hook emits output THEN the output SHALL contain no permission decision and no modification of the tool call.
- [REQ-302] WHEN a context hook finishes, succeeds, or fails THEN it SHALL exit with status 0.
- [REQ-303] IF a context hook cannot complete within 2 seconds THEN it SHALL emit no output.
- [REQ-304] IF a context hook encounters an error THEN it SHALL emit no output.
- [REQ-305] WHEN a context hook runs THEN it SHALL write only session de-duplication state under the Pyra-owned intelligence directory.
- [REQ-306] WHEN `pyra hooks install` runs without the context option THEN Pyra SHALL NOT install context hooks.
- [REQ-307] WHEN context hooks are installed or reinstalled THEN Pyra SHALL add or update only entries carrying the Pyra context marker, leaving gate entries and unrelated hooks unchanged.
- [REQ-308] WHEN Pyra hooks are uninstalled THEN Pyra SHALL remove both gate and context entries carrying a Pyra marker, leaving unrelated hooks unchanged.
- [REQ-309] WHEN `pyra hooks status` runs THEN it SHALL report the gate and context hook state separately for each host.

### Requirement 4 — Response budgeting

- [REQ-401] WHEN an intelligence MCP result exceeds its response budget THEN Pyra SHALL remove whole items in the tool's declared shed order until the result fits.
- [REQ-402] WHEN an intelligence MCP result is reduced for budget THEN the serialized result SHALL remain valid JSON.
- [REQ-403] WHEN items are removed for budget THEN `_meta.omitted` SHALL list, per item class, the number removed and the arguments that retrieve them.
- [REQ-404] IF a single remaining item exceeds the budget THEN Pyra SHALL elide that item's longest string fields and record the elision in `_meta.omitted`.
- [REQ-405] WHEN a response budget is measured THEN Pyra SHALL use the same token estimator used by `compression_stats`.
- [REQ-406] WHEN a legacy authority or Reference tool result exceeds `--max-result-chars` THEN Pyra SHALL apply its existing truncation behavior.

### Requirement 5 — Tool-surface profiles

- [REQ-501] WHEN the MCP server starts THEN Pyra SHALL register intelligence tools according to the configured profile `default`, `lean`, or `all`.
- [REQ-502] WHEN the tool configuration lists additions or removals THEN Pyra SHALL apply them after the selected profile.
- [REQ-503] WHEN `pyra serve` is given `--tools` THEN that value SHALL override the configured profile.
- [REQ-504] WHEN any profile is selected THEN Pyra SHALL register every authority tool.
- [REQ-505] WHERE a tool writes intelligence state THEN Pyra SHALL register it only when the tool configuration names it explicitly.
- [REQ-506] WHEN a tool that writes intelligence state is registered THEN its annotations SHALL declare it not read-only and not destructive.

### Requirement 6 — Documentation

- [REQ-601] WHEN this slice is complete THEN README.md SHALL contain a matrix of hosts and hook events covering both gate and context hooks, and the opt-in instructions.
- [REQ-602] WHEN this slice is complete THEN README.md SHALL show example briefing and notice output and state the silent-failure guarantee.
- [REQ-603] WHEN this slice is complete THEN README.md SHALL document `_meta.omitted` retry usage and tool profiles with a `.okf/config.yaml` example.
- [REQ-604] WHEN this slice is complete THEN ARCHITECTURE.md SHALL describe the hook-context package, the hook data flow, response budgeting, and tool profiles.
- [REQ-605] WHEN the managed `AGENTS.md` instructions are generated THEN they SHALL describe the context-hook notices and tell agents to retrieve omitted items with the `_meta.omitted` retry arguments.
- [REQ-606] WHEN this slice ships THEN a release-notes file under `internal/lifecycle/release-notes/` SHALL describe the context hooks, budgeting, and profiles.
- [REQ-607] WHEN this slice ships THEN `compliance/clean-room-record.md` SHALL contain a contribution entry listing the public reference-implementation hook and MCP documents consulted.
- [REQ-608] WHEN this slice ships THEN the parity ledger entries for `hook`, `augment`, and `mcp` SHALL reflect the delivered behavior in the regenerated `docs/capability-inventory.md`.

### Requirement 7 — Authority boundary and determinism

- [REQ-701] WHERE code is added by this slice THEN no file under `internal/canon/` SHALL be modified.
- [REQ-702] WHEN the test suite runs THEN the architecture boundary test SHALL fail if any package under `internal/canon/` imports `internal/hookctx`.
- [REQ-703] WHEN `pyra gate` runs on identical repository state THEN its findings, ordering, severity, exit status, JSON, and SARIF SHALL be byte-identical to the output before this slice.
- [REQ-704] WHEN a context hook runs twice on identical repository state and session state THEN Pyra SHALL produce byte-identical output.
- [REQ-705] WHEN a context hook or budgeting runs THEN Pyra SHALL perform no network access and invoke no LLM.
- [REQ-706] WHEN host payload and output formats are implemented THEN contributors SHALL derive them from each host's public documentation, without including reference-implementation hook source.

## Success Metrics

- Per-host golden fixtures show the briefing and notice for governed files and no output for ungoverned files.
- A fake slow store proves the 2-second silent timeout.
- No intelligence tool returns invalid JSON under budget pressure, and every omission carries retry arguments that retrieve the omitted items.
- Gate goldens and existing gate hook entries are unchanged.

## Risks

- Host hook event names and output fields are owned by Claude Code, Codex, and Kiro, and can change. Silent failure keeps agents unaffected, and fixtures pin the verified formats.
- Hook latency is felt by every agent session. The 2-second budget and cached governance resolution bound it.

## Assumptions

- Claude Code exposes `SessionStart` and `PreToolUse`, Codex exposes `SessionStart` and `PreToolUse`, and Kiro CLI exposes `agentSpawn` and `preToolUse`, each with an additional-context output channel. These are verified at implementation time.
- intel-engine-parity has shipped the `_meta` envelope and typed tool specs.

## Related Requirements

- OKF-0YN6M5Y66N4R
- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-DEBA7FA1Z6A5
- OKF-E6BA6PHEFK4Q

## Related Designs

- OKF-3FKN7JQ8CB3K
- OKF-GFG265NFXCGS
- OKF-Y0J3D76SMBHP
- OKF-YJ4EQ58FKYRT

