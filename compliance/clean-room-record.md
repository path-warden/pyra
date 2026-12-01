# Clean-room Contribution Record

## Contribution

- Capability / scope: Complete Annex A CLI and Annex B MCP repository-intelligence compatibility surface
- Contributor: Pyra project contributors
- Date: 2026-08-31
- Related parity fixture ID: `parity-cli-*` (41 entries), `parity-mcp-*` (17 entries)
- Related requirement IDs: `REQ-301` through `REQ-1402` as enumerated in `internal/intelligence/parity_manifest.json`
- Owner phase: 0–9; per-entry ownership is recorded in the parity manifest

## Observed public behavior

The behavioral target was limited to the public command/MCP names and documented input/output concerns of the third-party reference implementation, an AGPL-3.0 project. No implementation artifact from it is included in this repository.

- Interface and invocation: 41 command mappings and 17 read-only MCP tool mappings in `internal/intelligence/parity_manifest.json`
- Inputs and defaults: repository root, selector/query, bounded pagination/depth/concurrency, offline structural providers by default, explicit optional prose provider
- Successful output contract: deterministic structured results carrying repository, revision, evidence, authority, and freshness; workspace results additionally carry member attribution and partial failures
- Error and boundary behavior: typed unsupported/unavailable/corruption errors; cancellation and request limits propagate; unsafe paths, symlinks, endpoints, origins, and unauthenticated remote requests are rejected
- Determinism / ordering observations: fixture outputs and persistent snapshots use stable sorting, checksums, schema versions, and atomic publication
- Evidence or fixture location: package tests under `internal/intelligence`, `internal/cli`, `internal/mcp`, `internal/httpapi`, `internal/workspace`, `internal/providers`, `internal/security`, `internal/coverage`, and `internal/knowledge`

## Independent implementation notes

- Design summary: Pyra-owned `intelligence.Repository` seam over deterministic local snapshots, composed with separate analysis, knowledge, coverage, security, provider, workspace, transport, and client modules
- Pyra route / composition: CLI, HTTP, MCP, dashboard, TypeScript, and VS Code faces call shared repository-scoped services rather than shelling out to or linking the reference implementation
- Authority-boundary isolation: snapshots live below `.pyra/intelligence`; Accepted Canon is read-only evidence and is never written, relabeled, or inferred by intelligence code
- Differences intentionally preserved: Pyra uses its own transparent change-risk and code-health heuristics; provider use is opt-in; destructive cleanup is plan/apply; hosted custom endpoints receive stricter SSRF controls
- Reviewer reproduction steps: run `go test ./...`, targeted benchmarks, client/extension builds, dashboard browser smoke, container smoke, `pyra gate . --sarif`, and `pyra relationships . --summary --validate`

## Source, asset, and dependency license inventory

| Item | Origin / version | Type | License | Included? | Approval / notes |
|---|---|---|---|---|---|
| Reference-implementation source, assets, models, queries, templates, schemas, generated output | Excluded from the final implementation | Prohibited material | AGPL | No | Previous AGPL-derived constants and golden fixtures were identified and removed |
| Approved Pyra requirements | Canon `OKF-1S8PK4X03JRA` | Specification | Repository license | Yes | Governing approved authority |
| Approved Pyra design | Canon `OKF-GFG265NFXCGS` | Design | Repository license | Yes | Governing approved authority |
| Existing Go dependencies | `go.mod` / `go.sum` | Runtime/build dependencies | Per dependency metadata | Yes | Existing project dependency policy; no reference-implementation runtime dependency |
| TypeScript client dependencies | `clients/typescript/package-lock.json` | Client dependencies | Per package metadata | Yes | Lockfile committed |
| VS Code extension dependencies | `editors/vscode/package-lock.json` | Editor dependencies | Per package metadata | Yes | Lockfile committed |
| Dashboard markup and styling | Independently designed in this repository | Source/assets | Repository license | Yes | No reference-implementation web asset or visual design used |

## Prohibited materials attestation

- [x] No AGPL reference-implementation source or asset is present in the contribution.
- [x] Reused dependencies and assets are listed above and governed by the approved design and repository dependency policy.
- [x] Generated and inferred output is labeled non-authoritative intelligence/reference data.

## Reviewer approval

- Reviewer: Pending independent technical and human license review
- Review date: Pending
- Behavioral fixture executed: Pending final verification run
- License review completed: No—human/licensor approval is required before public release
- Authority-boundary review completed: Pending final independent review
- Decision: [ ] approved  [ ] rejected  [ ] changes requested
- Review comments: The implementation record is complete for technical review. A tool cannot supply the required human/legal approval or confirm provisional BSL parameters in `NOTICE`.

## Change history

| Date | Author | Change | Reviewer |
|---|---|---|---|
| 2026-08-31 | Pyra project contributors | Implemented independently designed Annex A/B compatibility surfaces and removed AGPL-derived constants/golden fixtures | Pending |
| 2026-09-28 | Pyra project contributors | Intelligence engine parity (slice 1 of the depth-parity programme; see the contribution record below) | Pending |
| 2026-09-28 | Pyra project contributors | Graph edge resolution and language breadth (slice 2; see the contribution record below) | Pending |
| 2026-09-28 | Pyra project contributors | Workspace contract layer (slice 3; see the contribution record below) | Pending |
| 2026-09-28 | Pyra project contributors | Agent context hooks and MCP surface (slice 4; see the contribution record below) | Pending |
| 2026-09-28 | Pyra project contributors | Performance detection, refactoring plans, and triage (slice 5; see the contribution record below) | Pending |

## Contribution record — Intelligence engine parity (2026-09-28)

- Scope: slice 1 of the depth-parity programme. It rewires the MCP `get_change_risk`, `get_risk`, `get_blast_radius`, `get_dependency_path`, and `get_execution_flows` tools to Pyra's own engines, adds typed tool schemas and the `_meta` freshness envelope, and makes the parity ledger distinguish `partial` from `implemented`.
- Governing Canon: requirement OKF-27TJ9XVBF6DY and design OKF-7A7VSFGH6Q3B, under OKF-1S8PK4X03JRA and OKF-GFG265NFXCGS.
- Public reference-implementation material consulted (documentation only, read for observable behavior):
  - `README.md`
  - `docs/layers/CHANGE_RISK.md`
  - `docs/layers/GRAPH.md`
  - `docs/agent/MCP_TOOLS.md` (tool parameters, `_meta`, `ignored_arguments`)
  - `docs/reference/CLI_REFERENCE.md` (`risk`)
  - `docs/CHANGELOG.md` (0.48–0.53)
- Reference-implementation material not consulted: all source code, queries, schemas, templates, tests, plugins, and assets (`packages/`, `plugins/`, `tests/`, `scripts/`, `docker/`, `website/`).
- Independent implementation:
  - Change risk reuses `internal/changerisk.Assess` unchanged, through a shared `MarshalReport`.
  - Target risk composes `internal/gitint`, `internal/codegraph`, and the existing `changerisk` test-convention map.
  - Traversals are breadth-first searches over Pyra's existing code graph. Flow ranking uses Pyra's existing PageRank.
  - Field names such as `indexed_revision`, `live_head`, `stale`, `timing_ms`, and `ignored_arguments` describe observable concepts. No reference-implementation schema or code was reused.
- New dependencies: none.
- Reviewer: Pending independent technical and human license review.
- License review completed: No. Human/licensor approval is required before public release.

## Contribution record — Graph edge resolution and language breadth (2026-09-28)

- Scope: slice 2 of the depth-parity programme. It labels every code-graph edge with a kind, resolution origin, and fixed confidence, adds receiver typing, external package nodes, seven import-resolution strategies plus Rust module paths, a confidence floor for graph traversals, and C, C++, and Kotlin to the default language set.
- Governing Canon: requirement OKF-N3GWW3KZRC56 and design OKF-G6B8GPBPBHSW, refining OKF-SGZ2E6T4HZZM REQ-103 under the approved conflict resolution C2 (additive: every name-match edge is kept).
- Public reference-implementation material consulted: none during implementation. The requirements were written from the public documentation already listed in the slice-1 record (`README.md`, `docs/layers/GRAPH.md`), read for observable behavior only.
- Reference-implementation material not consulted: all source code, tree-sitter query files, resolver code, schemas, templates, tests, plugins, and assets.
- Query-file provenance: every `tags.scm`, `imports.scm`, `locals.scm`, and `types.scm` added or changed under `internal/codeintel/registry/` (C, C++, Kotlin, and the imports and types queries for Go, Java, JavaScript, Python, Rust, TypeScript, and TSX) was authored for Pyra from the node types of the grammars gotreesitter v0.20.7 embeds, found by parsing sample source and reading the resulting trees. No reference-implementation, nvim-treesitter, or other third-party query file was copied or adapted, and each file opens with a provenance comment saying so.
- Independent implementation:
  - The origin names, their order, and their confidence values are Pyra's own, fixed in `internal/codegraph/edge_constants.go`.
  - The resolver runs strategies in origin order over `codeintel.Facts`. It only labels the existing name-match edges and never adds or removes one.
  - Manifest readers (tsconfig/jsconfig, package.json and pnpm workspaces, go.mod, compile_commands.json) are small readers written for this slice over encoding/json and the existing yaml.v3 dependency. No build tool is invoked.
- New dependencies: none. The C, C++, and Kotlin grammars ship in the existing gotreesitter module and are selected with its `grammar_subset_c`, `grammar_subset_cpp`, and `grammar_subset_kotlin` build tags.
- Reviewer: Pending independent technical and human license review.
- License review completed: No. Human/licensor approval is required before public release.

## Contribution record — Workspace contract layer (2026-09-28)

- Scope: slice 3 of the depth-parity programme. It adds cross-repository HTTP contract and package-manifest edges for workspaces, conformance over them (`pyra workspace status`, `rules`, `check`), cross-repository blast radius, the OpenAPI breaking-change guard (`pyra workspace breaking`), `pyra workspace scan` and `diagnostics`, and a `repo` argument on the workspace-capable MCP tools.
- Governing Canon: requirement OKF-9S2QKMXCJ897 and design OKF-3BPWNDRG6913, fulfilling OKF-1S8PK4X03JRA REQ-607 and REQ-1002–REQ-1004.
- Public reference-implementation workspace documents behind the requirements (documentation only, read for observable behavior during the assessment that produced the spec): `docs/scale/WORKSPACES.md`, `docs/agent/MCP_TOOLS.md`, and `docs/CHANGELOG.md`. No reference-implementation material was consulted during implementation.
- Reference-implementation material not consulted: all source code, queries, extractors, schemas, templates, tests, plugins, and assets.
- Independent implementation:
  - Extractors were written from each framework's and client library's public documentation (net/http, chi, gin, echo, FastAPI, Flask, Django, Express, NestJS, Spring, fetch, axios, requests, httpx, RestTemplate, WebClient) and from grammar node types found by parsing sample source. Each query under `internal/contracts/queries/` opens with a provenance comment.
  - The contract ID scheme, the `exact`/`candidate`/unmatched labels, the unmatched reasons, the persisted file layouts, and the breaking-change kinds are Pyra's own.
  - Manifest readers use encoding/json, encoding/xml, and the existing yaml.v3 and go-toml/v2 dependencies. No package registry is contacted and no build tool runs.
- New dependencies: none.
- Reviewer: Pending independent technical and human license review.
- License review completed: No. Human/licensor approval is required before public release.

## Contribution record — Agent context hooks and MCP surface (2026-09-28)

- Scope: slice 4 of the depth-parity programme. It adds opt-in context hooks for Claude Code, Codex, and Kiro CLI (a session-start briefing and a pre-edit governing-Canon notice behind `pyra hooks run`), item-level MCP response budgeting with `_meta.omitted` retry arguments, and MCP tool-surface profiles with opt-in state-writing tools.
- Governing Canon: requirement OKF-6XT62SP2VB99 and design OKF-EAZWSAM3CC6Y, fulfilling OKF-1S8PK4X03JRA REQ-1104 and REQ-1204.
- Public reference-implementation documents behind the requirements (documentation only, read for observable behavior during the assessment that produced the spec): `docs/agent/HOOKS.md`, `docs/agent/MCP_TOOLS.md`, and `docs/agent/INTEGRATIONS.md`. No reference-implementation material was consulted during implementation.
- Host hook formats were taken from each host's own public documentation, not from the reference implementation: Claude Code (docs.claude.com/en/docs/claude-code/hooks), Codex (developers.openai.com/codex/hooks), and Kiro (kiro.dev/docs/hooks/types, kiro.dev/docs/cli/2x-reference). They are recorded in `internal/hookctx/hosts.go` and pinned by fixtures under `internal/hookctx/testdata/`.
- Reference-implementation material not consulted: all source code, hook scripts, plugins, schemas, templates, tests, and assets.
- Independent implementation:
  - The briefing and notice wording, the session de-duplication state layout, and the `pyra-managed:context` marker are Pyra's own. Governance reuses Pyra's change-aware gate resolution (`changegate.Governing`).
  - The budgeting algorithm (tail shedding by binary search in a per-tool order, chunked retry sizing, and longest-string elision), the `{class, count, retry}` omission shape, and the profile names and memberships are Pyra's own.
- New dependencies: none.
- Reviewer: Pending independent technical and human license review.
- License review completed: No. Human/licensor approval is required before public release.

## Contribution record — Performance detection, refactoring plans, and triage (2026-09-28)

- Scope: slice 5 of the depth-parity programme. It adds loop-scoped performance detectors with call chains up to three hops, actionability and magnitude labels, ranked structured refactoring plans, verified mechanical patches, and persistent finding triage.
- Governing Canon: requirement OKF-GZQ0FA2VP32F and design OKF-WGGF57APVVJ0, delivering the follow-up deferred by OKF-9YDTJPJ59W6X and refining its REQ-902 under conflict resolution C1.
- Public reference-implementation documents behind the requirements (documentation only, read for observable behavior during the assessment that produced the spec): `docs/layers/CODE_HEALTH.md`, `docs/layers/REFACTORING.md`, and `docs/CHANGELOG.md`. No reference-implementation material was consulted during implementation.
- Reference-implementation material not consulted: all source code, detector and sink tables, queries, scoring constants, plan generators, schemas, templates, tests, plugins, and assets.
- Independent implementation:
  - Sink entries were written from each library's own documentation. Every entry in `internal/perf/sinks_constants.go` cites it (Go standard library, Python standard library and DB-API, SQLAlchemy, Django, requests, httpx, Node.js, MDN, axios, Prisma, TypeORM, Knex, node-postgres, the Java SE API, JPA, Spring, Kotlin stdlib, Exposed, Rust std, reqwest, sqlx, diesel, regex, cppreference, POSIX, SQLite, libpq, and libcurl).
  - Loop node kinds were found by parsing sample source with the embedded grammars.
  - The marker names, actionability and magnitude rules, severity mapping, performance cap, and plan types are Pyra's own, as are the ranking formula, the subset-DP cut search, the delegation rewrite, the triage fingerprint, and the file format.
  - The Break Cycle cut is a standard minimum feedback arc set dynamic program.
- New dependencies: none.
- Reviewer: Pending independent technical and human license review.
- License review completed: No. Human/licensor approval is required before public release.
