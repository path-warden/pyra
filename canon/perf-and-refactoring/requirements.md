---
schema_version: 1
id: OKF-GZQ0FA2VP32F
type: requirement
---

# Requirements Document — Performance detection, refactoring plans, and triage

## Problem

The code-health layer (OKF-9YDTJPJ59W6X) scores three dimensions, but the performance dimension ships present-but-empty, so every file scores 10.0 on it. The requirement explicitly deferred its loop and I/O detectors to a follow-up capability.

Refactoring output is one label per file, such as "Extract Class", with nothing about what to move, what depends on it, or which fix matters most. `generate_refactoring_code` only produces a diff that deletes unreferenced symbols. OKF-1S8PK4X03JRA REQ-705 and REQ-608 call for structured remediation suggestions and reviewable proposed patches. There is also no way to record that a finding is a false positive, so the same noise reappears on every run.

This slice adds loop-scoped performance detectors, including chains through helper calls. It adds ranked, structured refactoring plans, with patches only where the edit is mechanical, and persistent finding triage. All of it is deterministic, offline, and advisory.

## Requirements

### Requirement 1 — Performance detection

- [REQ-101] WHEN code health analyzes a loop body in a parsed language THEN Pyra SHALL report `io_in_loop` for each file, network, or subprocess call in the body.
- [REQ-102] WHEN code health analyzes a loop body THEN Pyra SHALL report `query_in_loop` for each database driver or ORM query call in the body.
- [REQ-103] WHEN code health analyzes a loop body THEN Pyra SHALL report `regex_compile_in_loop` for each regular-expression compilation in the body.
- [REQ-104] WHEN code health analyzes a loop body in a language where repeated string concatenation is quadratic THEN Pyra SHALL report `string_concat_in_loop` for each string accumulation in the body.
- [REQ-105] WHEN code health analyzes a loop body THEN Pyra SHALL report `sequential_await_in_loop` for each awaited call in the body.
- [REQ-106] WHEN a loop body calls a repository function that reaches one of these sinks within three code-graph hops over edges at or above the default confidence floor THEN Pyra SHALL report the finding on the loop, citing the call chain.
- [REQ-107] WHEN a performance finding is reported THEN Pyra SHALL label its actionability as `actionable`, `expected`, or `investigate`.
- [REQ-108] WHEN a performance finding is reported THEN Pyra SHALL label its magnitude as `grows_with_data`, `bounded`, or `unknown`.
- [REQ-109] WHEN a loop repeats a filesystem or subprocess operation that has no batch alternative, or already iterates its input in chunks, THEN Pyra SHALL label the finding `expected`.
- [REQ-110] WHEN the default health listing is rendered THEN Pyra SHALL exclude findings labelled `expected` and report how many it excluded.
- [REQ-111] WHEN a performance finding carries a remediation THEN Pyra SHALL label the remediation `advisory`.
- [REQ-112] WHEN performance findings exist for a file THEN they SHALL deduct only from that file's performance dimension score, through the existing kernel and constants file.

### Requirement 2 — Refactoring plans

- [REQ-201] WHEN a user runs `pyra health --refactoring-targets` THEN Pyra SHALL return ranked plans of the types Extract Class, Extract Helper, Split File, Break Cycle, and Move Method.
- [REQ-202] WHEN a plan is produced THEN it SHALL list the symbols, fields, spans, or edges that the plan moves or cuts.
- [REQ-203] WHEN a plan is produced THEN it SHALL include a blast radius of callers outside the file and co-change partners, an effort estimate in lines, and a stable plan ID.
- [REQ-204] WHEN plans are ranked THEN Pyra SHALL order them by the health deduction the plan would recover, weighted by the target's PageRank centrality and divided by effort, breaking ties by plan ID.
- [REQ-205] WHEN `get_health` is called with `include` containing `plans` THEN Pyra SHALL return the same plans as `pyra health --refactoring-targets`.
- [REQ-206] WHEN existing `pyra health` or `get_health` output is rendered THEN the per-file refactoring label required by OKF-9YDTJPJ59W6X REQ-902 SHALL be byte-identical to its pre-slice form.

### Requirement 3 — Reviewable patches

- [REQ-301] WHEN `generate_refactoring_code` is called with the ID of an Extract Helper plan over exact clones in one file, or an unused-symbol deletion, THEN Pyra SHALL return a unified diff implementing the plan.
- [REQ-302] WHEN a diff is returned THEN Pyra SHALL have verified that it applies cleanly to the current working tree.
- [REQ-303] WHEN `generate_refactoring_code` runs THEN Pyra SHALL NOT modify the working tree or the index.
- [REQ-304] IF a plan has no deterministic mechanical edit, or its diff fails verification, THEN `generate_refactoring_code` SHALL return the plan steps with `patch_available` set to false and a reason.

### Requirement 4 — Finding triage

- [REQ-401] WHEN a user records a status of `false_positive`, `acknowledged`, or `resolved` with a reason for a finding THEN Pyra SHALL persist the status by stable finding fingerprint under the Pyra-owned intelligence directory.
- [REQ-402] WHEN a later analysis produces a finding marked `false_positive` THEN Pyra SHALL omit it from default output.
- [REQ-403] WHEN a user requests triaged findings explicitly THEN Pyra SHALL include `false_positive` findings with their recorded reason.
- [REQ-404] WHEN a finding marked `acknowledged` is reported THEN Pyra SHALL show it with its acknowledged status.
- [REQ-405] WHEN a finding marked `resolved` is detected again after its file content has changed THEN Pyra SHALL report it as open.
- [REQ-406] WHERE the MCP tool configuration names `set_finding_status` THEN Pyra SHALL register it as a triage-recording tool.
- [REQ-407] WHEN triage state exists THEN `pyra gate` SHALL produce output identical to its output without triage state.
- [REQ-408] WHEN triage state is written THEN Pyra SHALL NOT write it to any Canon root.
- [REQ-409] IF the triage file is unreadable or corrupt THEN Pyra SHALL warn, ignore triage for that run, and leave the file in place.

### Requirement 5 — Documentation

- [REQ-501] WHEN this slice is complete THEN README.md SHALL document the performance markers, actionability and magnitude labels, `--refactoring-targets`, the plan types, the limits of `generate_refactoring_code`, and the triage commands.
- [REQ-502] WHEN a user runs `pyra health --help` THEN the help text SHALL describe the performance detectors in place of the statement that the performance dimension is empty.
- [REQ-503] WHEN this slice is complete THEN ARCHITECTURE.md SHALL describe the performance, refactoring, and triage packages and their data flow into code health.
- [REQ-504] WHEN this slice ships THEN the parity ledger entries for `health`, `get_health`, `generate_refactoring_code`, and `set_finding_status` SHALL reflect the delivered behavior in the regenerated `docs/capability-inventory.md`.
- [REQ-505] WHEN this slice ships THEN a release-notes file under `internal/lifecycle/release-notes/` SHALL describe the performance detectors, plans, patches, and triage.
- [REQ-506] WHEN this slice ships THEN `compliance/clean-room-record.md` SHALL contain a contribution entry listing the public reference-implementation code-health and refactoring documents consulted.

### Requirement 6 — Authority boundary and determinism

- [REQ-601] WHERE code is added by this slice THEN no file under `internal/canon/` SHALL be modified.
- [REQ-602] WHEN the test suite runs THEN the architecture boundary test SHALL fail if any package under `internal/canon/` imports `internal/perf`, `internal/refactor`, or `internal/triage`.
- [REQ-603] WHEN `pyra gate` runs with or without `--risk` on identical repository state THEN its findings, ordering, severity, exit status, JSON, and SARIF SHALL be byte-identical to the output before this slice.
- [REQ-604] WHEN performance detection, planning, or patch generation runs twice on identical repository state THEN Pyra SHALL produce byte-identical output.
- [REQ-605] WHEN performance detection, planning, patch generation, or triage runs THEN Pyra SHALL perform no network access and invoke no LLM.
- [REQ-606] WHEN sink tables, detectors, and plan generators are written THEN contributors SHALL derive them from language and library documentation and the reference implementation's public documentation, without including reference-implementation source.

## Success Metrics

- Seeded fixtures produce every performance marker directly and through one-, two-, and three-hop chains. A four-hop chain produces nothing.
- Files without sinks score exactly 10.0 on performance, and defect and maintainability scores are unchanged on every existing fixture.
- Plan output is deterministic. Every returned patch passes `git apply --check`, and the REQ-902 label output is byte-identical.
- A `false_positive` finding disappears from default output and reappears with `--include-triaged`.

## Risks

- Sink tables are heuristic and library-specific. Actionability labels and the advisory remediation keep claims modest, and triage lets teams suppress noise.
- The Break Cycle cut search is combinatorial. It is bounded to strongly connected components of at most 12 nodes.
- Approvers can decide that C1 requires superseding REQ-902 rather than refining it. In that case this document is revised before design.

## Assumptions

- graph-edge-resolution has shipped the confidence-stamped edges and `DefaultMinConfidence`.
- agent-context-surface has shipped the opt-in tool registration used by `set_finding_status`.

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-6XT62SP2VB99
- OKF-9YDTJPJ59W6X
- OKF-G7NDSBZ4W37H
- OKF-N3GWW3KZRC56
- OKF-SGZ2E6T4HZZM

## Related Designs

- OKF-3VJSKN4WQ0ZF
- OKF-54A5Q9FR55GN
- OKF-B0RBDAA3VGDC
- OKF-GFG265NFXCGS

