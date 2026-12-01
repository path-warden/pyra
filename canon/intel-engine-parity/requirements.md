---
schema_version: 1
id: OKF-27TJ9XVBF6DY
type: requirement
---

# Requirements Document — Intelligence engine parity

## Problem

The approved repository-intelligence integration (OKF-1S8PK4X03JRA, OKF-GFG265NFXCGS) marks every
Annex B MCP tool `implemented` in `internal/intelligence/parity_manifest.json`. Several
of those tools do not run the engines their names imply. At `internal/intelligence/repository.go:353-357`, MCP `get_risk` and
`get_change_risk` rank files by `bytes + symbols*10`. They never call
`internal/changerisk`, which is the engine `pyra risk` uses. `get_blast_radius`,
`get_dependency_path`, and `get_execution_flows` run a name-match breadth-first search
over the snapshot and do not use the code graph. Every intelligence tool accepts only
`text` or `query`. Results carry no freshness metadata.

Agents act on these results as though they were real analysis. The ledger also
overstates parity, which OKF-1S8PK4X03JRA REQ-1404 and REQ-1405 exist to prevent.

This slice wires the real engines behind those tools, gives the tools typed schemas and a
freshness envelope, makes the parity ledger distinguish `partial` from `implemented`,
and updates the documentation to match.

## Requirements

### Requirement 1 — Change risk over MCP

- [REQ-101] WHEN `get_change_risk` is called with a staged, commit, or range selector THEN Pyra SHALL return the ranking, percentile, raw score, drivers, and directives that `pyra risk --json` returns for the same selector and repository state.
- [REQ-102] IF `get_change_risk` is called without a selector THEN Pyra SHALL score the staged diff.
- [REQ-103] IF git history is unavailable THEN `get_change_risk` SHALL return diff-only metrics with the ranking reported as unavailable, consistent with OKF-3YZWFZ1FF1C3 REQ-205 and REQ-403.

### Requirement 2 — Target risk

- [REQ-201] WHEN `get_risk` is called for a file target THEN Pyra SHALL return the file's temporal hotspot score, primary owner, owner share, bus factor, incoming dependent count, co-change partners, prior-fix count, and test-gap state.
- [REQ-202] WHEN `get_risk` is called for a directory target THEN Pyra SHALL return the signals aggregated over the indexed files beneath the directory together with the count of files aggregated.
- [REQ-203] WHEN `get_risk` is called with several targets THEN Pyra SHALL return one entry per target in request order.
- [REQ-204] IF a `get_risk` target resolves to no indexed file THEN Pyra SHALL report that target as `unresolved` with a reason.
- [REQ-205] WHEN a `get_risk` target is reported as `unresolved` THEN its entry SHALL contain no numeric signal fields.

### Requirement 3 — Graph traversal tools

- [REQ-301] WHEN `get_blast_radius` is called for a symbol or file THEN Pyra SHALL traverse reverse code-graph edges to the requested depth, defaulting to 2 and capped at 4.
- [REQ-302] WHEN `get_blast_radius` reports a dependent THEN the entry SHALL include the dependent's hop distance from the target.
- [REQ-303] WHERE the code graph records edge confidence THEN each `get_blast_radius` entry SHALL include the minimum edge confidence along its path.
- [REQ-304] WHEN `get_dependency_path` is called for two targets THEN Pyra SHALL return the shortest code-graph path between them, or the nearest common dependency when no direct path exists.
- [REQ-305] WHEN `get_execution_flows` is called THEN Pyra SHALL return call paths from detected or supplied entry points, ranked by the code-graph centrality of their members.
- [REQ-306] WHEN a dependency path or execution flow ends THEN Pyra SHALL report its termination reason as one of `reached_target`, `leaf`, `depth_limit`, `confidence_floor`, `external`, or `cycle`.

### Requirement 4 — Tool schemas and freshness metadata

- [REQ-401] WHEN intelligence MCP tools are listed THEN each tool's input schema SHALL declare the parameters specific to that tool's operation.
- [REQ-402] WHEN an intelligence MCP tool is called with a `text` or `query` argument THEN Pyra SHALL treat the value as that tool's primary target argument.
- [REQ-403] WHEN an intelligence MCP tool returns a result THEN the result SHALL include a `_meta` object containing `indexed_revision`, `live_head`, `stale`, `index_age_seconds`, `timing_ms`, and `evidence_basis`.
- [REQ-404] WHEN an intelligence MCP tool receives an argument that its schema does not declare THEN Pyra SHALL list that argument in `_meta.ignored_arguments` and complete the call.
- [REQ-405] IF an intelligence operation requires an analysis input that is unavailable THEN Pyra SHALL return a typed `unavailable` error naming the missing input.
- [REQ-406] WHEN an intelligence operation listed in Requirements 1–3 runs THEN Pyra SHALL NOT compute its result from file size or symbol-count placeholder scoring.

### Requirement 5 — Truthful parity ledger

- [REQ-501] WHEN a ledger entry maps to a route whose observable behavior does not satisfy its mapped requirement IDs THEN the entry SHALL carry the status `partial`.
- [REQ-502] WHEN a ledger entry carries the status `partial` THEN the entry SHALL include a note naming the missing behavior.
- [REQ-503] WHEN the ledger is validated THEN every `implemented` entry SHALL name a fixture ID with a registered contract test.
- [REQ-504] IF an `implemented` ledger entry names no registered contract test THEN the ledger validation test SHALL fail.
- [REQ-505] WHEN the ledger is loaded THEN it SHALL contain entries for the capabilities the reference implementation documented after v0.47: `overlap`, `doc-drift`, `set_finding_status`, `workspace scan`, `workspace set-default`, `workspace diagnostics`, `workspace check`, `workspace metrics`, and `hook stats`.
- [REQ-506] WHEN this slice is complete THEN `get_risk`, `get_change_risk`, `get_blast_radius`, `get_dependency_path`, and `get_execution_flows` SHALL each carry the status `implemented` backed by a passing contract fixture.

### Requirement 6 — Documentation

- [REQ-601] WHEN `make parity-docs` runs THEN Pyra SHALL write the ledger's Markdown renderer output to `docs/capability-inventory.md`.
- [REQ-603] WHEN this slice is complete THEN README.md SHALL document the parameters and results of the tools in Requirements 1–3, the `_meta` fields, and the meaning of the `partial` ledger status.
- [REQ-604] WHEN README.md contains a `pyra` command example THEN a repository test SHALL verify that every flag in the example appears in that command's `--help` output.
- [REQ-605] WHEN this slice is complete THEN ARCHITECTURE.md SHALL describe the analyzer seam between `internal/intelligence` and the analysis engines, and the `_meta` envelope.
- [REQ-606] WHEN the managed `AGENTS.md` instructions are generated THEN they SHALL tell agents to treat any result whose `_meta.stale` is true as stale evidence.
- [REQ-607] WHEN the example code-review skill is used THEN it SHALL instruct the reviewer to call `get_change_risk` and `get_blast_radius` in addition to the gate and relationship checks.
- [REQ-608] WHEN this slice ships THEN a release-notes file under `internal/lifecycle/release-notes/` SHALL describe the rewired tools and the ledger corrections.
- [REQ-609] WHEN this slice ships THEN `compliance/clean-room-record.md` SHALL contain a contribution entry listing the public reference-implementation documents consulted and the capabilities reimplemented.

### Requirement 7 — Authority boundary and determinism

- [REQ-701] WHERE code is added by this slice THEN no file under `internal/canon/` SHALL be modified.
- [REQ-702] WHEN the test suite runs THEN the architecture boundary test SHALL fail if any package under `internal/canon/` imports `internal/intelengine`.
- [REQ-703] WHEN `pyra gate` runs with or without `--risk` on identical repository state THEN its findings, ordering, severity, exit status, JSON, and SARIF SHALL be byte-identical to the output before this slice.
- [REQ-704] WHEN any operation in Requirements 1–3 runs twice on identical repository state and arguments THEN Pyra SHALL produce byte-identical results apart from `_meta.timing_ms` and `_meta.index_age_seconds`.
- [REQ-705] WHEN any operation in Requirements 1–3 runs THEN Pyra SHALL perform no network access and invoke no LLM.
- [REQ-706] WHEN reference-implementation behavior is reimplemented THEN contributors SHALL derive it only from the reference implementation's public documentation and observable behavior, without including reference-implementation source, schemas, templates, or assets.

## Success Metrics

- Contract fixtures for every rewired tool pass, and `get_change_risk` output equals `pyra risk --json` byte for byte inside the result envelope.
- The ledger contains no `implemented` entry without a passing fixture.
- The existing gate fixtures produce byte-identical gate JSON and SARIF.

## Risks

- Real engines are slower than the placeholders. `get_change_risk` has git cost comparable to `pyra risk`, and callers need `timing_ms` to see it.
- Re-auditing the ledger will visibly downgrade many entries to `partial`. The documentation must explain this rather than hide it.

## Assumptions

- `internal/intelligence` receives the engines through an injected interface, which avoids import cycles with `changerisk` and `codehealth`.
- Approving these requirements authorizes design work only.

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-3YZWFZ1FF1C3
- OKF-9YDTJPJ59W6X
- OKF-BGBM6E7V1CPH
- OKF-SGZ2E6T4HZZM

## Related Designs

- OKF-54A5Q9FR55GN
- OKF-GFG265NFXCGS
- OKF-NF15F2MWMYGX

