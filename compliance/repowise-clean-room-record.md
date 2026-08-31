# Repowise Clean-room Contribution Record

## Contribution

- Capability / scope: Complete Annex A CLI and Annex B MCP repository-intelligence compatibility surface
- Contributor: Pyra project contributors
- Date: 2026-08-31
- Related parity fixture ID: `parity-cli-*` (41 entries), `parity-mcp-*` (17 entries)
- Related requirement IDs: `REQ-301` through `REQ-1402` as enumerated in `internal/intelligence/parity_manifest.json`
- Owner phase: 0–9; per-entry ownership is recorded in the parity manifest

## Observed public behavior

The behavioral target was limited to public command/MCP names and documented input/output concerns. No Repowise implementation artifact is included in this repository.

- Interface and invocation: 41 command mappings and 17 read-only MCP tool mappings in `internal/intelligence/parity_manifest.json`
- Inputs and defaults: repository root, selector/query, bounded pagination/depth/concurrency, offline structural providers by default, explicit optional prose provider
- Successful output contract: deterministic structured results carrying repository, revision, evidence, authority, and freshness; workspace results additionally carry member attribution and partial failures
- Error and boundary behavior: typed unsupported/unavailable/corruption errors; cancellation and request limits propagate; unsafe paths, symlinks, endpoints, origins, and unauthenticated remote requests are rejected
- Determinism / ordering observations: fixture outputs and persistent snapshots use stable sorting, checksums, schema versions, and atomic publication
- Evidence or fixture location: package tests under `internal/intelligence`, `internal/cli`, `internal/mcp`, `internal/httpapi`, `internal/workspace`, `internal/providers`, `internal/security`, `internal/coverage`, and `internal/knowledge`

## Independent implementation notes

- Design summary: Pyra-owned `intelligence.Repository` seam over deterministic local snapshots, composed with separate analysis, knowledge, coverage, security, provider, workspace, transport, and client modules
- Pyra route / composition: CLI, HTTP, MCP, dashboard, TypeScript, and VS Code faces call shared repository-scoped services rather than shelling out to or linking Repowise
- Authority-boundary isolation: snapshots live below `.pyra/intelligence`; Accepted Canon is read-only evidence and is never written, relabeled, or inferred by intelligence code
- Differences intentionally preserved: Pyra uses its own transparent change-risk and code-health heuristics; provider use is opt-in; destructive cleanup is plan/apply; hosted custom endpoints receive stricter SSRF controls
- Reviewer reproduction steps: run `go test ./...`, targeted benchmarks, client/extension builds, dashboard browser smoke, container smoke, `pyra gate . --sarif`, and `pyra relationships . --summary --validate`

## Source, asset, and dependency license inventory

| Item | Origin / version | Type | License | Included? | Approval / notes |
|---|---|---|---|---|---|
| Repowise source, assets, models, queries, templates, schemas, generated output | Excluded from the final implementation | Prohibited material | AGPL | No | Previous AGPL-derived constants and golden fixtures were identified and removed |
| Approved Pyra requirements | Canon `OKF-1S8PK4X03JRA` | Specification | Repository license | Yes | Governing approved authority |
| Approved Pyra design | Canon `OKF-GFG265NFXCGS` | Design | Repository license | Yes | Governing approved authority |
| Existing Go dependencies | `go.mod` / `go.sum` | Runtime/build dependencies | Per dependency metadata | Yes | Existing project dependency policy; no Repowise runtime dependency |
| TypeScript client dependencies | `clients/typescript/package-lock.json` | Client dependencies | Per package metadata | Yes | Lockfile committed |
| VS Code extension dependencies | `editors/vscode/package-lock.json` | Editor dependencies | Per package metadata | Yes | Lockfile committed |
| Dashboard markup and styling | Independently designed in this repository | Source/assets | Repository license | Yes | No Repowise web asset or visual design used |

## Prohibited materials attestation

- [x] No AGPL Repowise source or asset is present in the contribution.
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
