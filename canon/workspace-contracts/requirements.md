---
schema_version: 1
id: OKF-9S2QKMXCJ897
type: requirement
---

# Requirements Document — Workspace contract layer

## Problem

Pyra's workspaces record membership in a JSON manifest and fan a substring search out to every member. That is all they do. No cross-repository edge is ever built: `ResolveEdge` is called only from tests, and `pyra workspace status` calls `manifest.Analyze(nil)`, so conformance rules and cycle checks always receive an empty edge set. The workspace-scoped MCP tools (`get_blast_radius`, `get_conformance`, `get_architecture`) query a single repository and take no `repo` argument.

OKF-1S8PK4X03JRA REQ-1003 requires cross-repository dependencies to reach blast-radius, architecture, and change-impact results. REQ-607 requires conformance violations and cross-repository cycles to be reported. Neither is met.

This slice adds a contract layer. It extracts HTTP providers from OpenAPI documents and framework routes, extracts HTTP consumers from client calls with static URLs, and links the two with explicit `exact`/`candidate` labels. It also reads package-manifest dependencies between members. It then uses those edges for conformance, a CI check command, cross-repository blast radius, and an OpenAPI breaking-change guard.

## Requirements

### Requirement 1 — Provider extraction

- [REQ-101] WHEN a workspace member contains an OpenAPI 3.x document in JSON or YAML THEN Pyra SHALL extract one provider contract per declared operation.
- [REQ-102] WHEN a workspace member declares HTTP routes with Go net/http, chi, gin, or echo THEN Pyra SHALL extract one provider contract per route.
- [REQ-103] WHEN a workspace member declares HTTP routes with Python FastAPI, Flask, or Django URL configuration THEN Pyra SHALL extract one provider contract per route.
- [REQ-104] WHEN a workspace member declares HTTP routes with JavaScript or TypeScript Express or NestJS THEN Pyra SHALL extract one provider contract per route.
- [REQ-105] WHEN a workspace member declares HTTP routes with Java or Kotlin Spring annotations THEN Pyra SHALL extract one provider contract per route.
- [REQ-106] WHEN a provider contract is extracted THEN Pyra SHALL identify it as `http::<METHOD>::<normalized-path>`, with path parameters normalized to `{}`.
- [REQ-107] IF a route's mount prefix cannot be determined from literals in the same file THEN Pyra SHALL mark the provider contract's path as prefix-unknown.

### Requirement 2 — Consumer extraction

- [REQ-201] WHEN a workspace member calls fetch, axios, Python requests, Python httpx, a Go net/http client, Spring RestTemplate, or Spring WebClient THEN Pyra SHALL extract a consumer contract for the call.
- [REQ-202] WHEN a consumer URL is a literal, a concatenation of literals, or a template of literals THEN Pyra SHALL derive the consumer's method and normalized path from it.
- [REQ-203] WHEN an axios call uses an instance created in the same file with a literal `baseURL` THEN Pyra SHALL prefix the consumer path with that base.
- [REQ-204] IF a consumer URL or method cannot be statically determined THEN Pyra SHALL record the consumer as unmatched with one of the reasons `dynamic_url`, `unknown_base`, or `computed_method`.

### Requirement 3 — Linking and package edges

- [REQ-301] WHEN a consumer's method and normalized path equal a provider's without an unknown prefix THEN Pyra SHALL link them with the label `exact`.
- [REQ-302] WHEN a consumer matches a provider only after ignoring an unknown prefix or a configured service base THEN Pyra SHALL link them with the label `candidate`.
- [REQ-303] WHEN a link is reported THEN it SHALL cite the repository, file, and line of both the provider and the consumer.
- [REQ-304] WHEN a member's go.mod, package.json, pyproject.toml, requirements.txt, Cargo.toml, or pom.xml declares a dependency on another member's module or package name THEN Pyra SHALL create a package dependency edge between the two members.
- [REQ-305] WHEN contract and edge data are persisted THEN Pyra SHALL store them under the workspace's Pyra-owned intelligence directory.
- [REQ-306] WHEN contract and edge data are persisted THEN Pyra SHALL NOT write them to any Canon root.

### Requirement 4 — Conformance and CI check

- [REQ-401] WHEN `pyra workspace status` runs THEN Pyra SHALL evaluate the configured dependency rules and cycle detection over the extracted contract and package edges.
- [REQ-402] WHEN `pyra workspace check` finds a forbidden edge or a cross-repository cycle THEN Pyra SHALL exit with a non-zero status.
- [REQ-403] WHEN `pyra workspace check` finds no forbidden edge and no cross-repository cycle THEN Pyra SHALL exit with status 0.
- [REQ-404] WHEN `pyra workspace check` runs with `--json` or `--sarif` THEN Pyra SHALL emit its findings in that format.
- [REQ-405] WHEN `get_conformance` or `get_architecture` is called in workspace mode THEN Pyra SHALL compute its result from the extracted cross-repository edges.

### Requirement 5 — Cross-repository impact

- [REQ-501] WHEN cross-repository blast radius is requested for a provider file or contract THEN Pyra SHALL return the linked consumer files in other members with their repository, link label, and evidence.
- [REQ-502] WHEN a workspace-capable MCP tool is called THEN it SHALL accept a `repo` argument naming a member or `all`.
- [REQ-503] WHEN a workspace-capable tool returns results THEN every result item SHALL name its originating repository.
- [REQ-504] IF a workspace member is unavailable or fails extraction THEN Pyra SHALL return results for the remaining members together with a failure entry for that member.

### Requirement 6 — Breaking-change guard

- [REQ-601] WHEN `pyra workspace breaking` compares a provider's OpenAPI document between two revisions THEN Pyra SHALL report removed operations.
- [REQ-602] WHEN `pyra workspace breaking` compares two revisions THEN Pyra SHALL report removed response properties.
- [REQ-603] WHEN `pyra workspace breaking` compares two revisions THEN Pyra SHALL report request properties that became required.
- [REQ-604] WHEN `pyra workspace breaking` compares two revisions THEN Pyra SHALL report property type changes.
- [REQ-605] WHEN a breaking finding is reported THEN Pyra SHALL attach the consumers linked to the affected operation.
- [REQ-606] IF either revision's OpenAPI document is missing or fails to parse THEN Pyra SHALL report the comparison as `uncertain` instead of reporting removals.

### Requirement 7 — Documentation

- [REQ-701] WHEN this slice is complete THEN README.md SHALL document the extraction matrix by framework and language, the `exact`, `candidate`, and unmatched semantics, `pyra workspace check`, and `pyra workspace breaking`.
- [REQ-702] WHEN this slice is complete THEN README.md SHALL include an example CI step that runs `pyra workspace check`.
- [REQ-703] WHEN this slice is complete THEN ARCHITECTURE.md SHALL describe the contracts package, workspace edge building, and the contract-linking data flow.
- [REQ-704] WHEN this slice ships THEN the parity ledger entries for `workspace`, `get_blast_radius`, `get_conformance`, `get_architecture`, `list_repos`, and `workspace check` SHALL reflect the delivered behavior in the regenerated `docs/capability-inventory.md`.
- [REQ-705] WHEN this slice ships THEN a release-notes file under `internal/lifecycle/release-notes/` SHALL describe the contract layer and new commands.
- [REQ-706] WHEN this slice ships THEN `compliance/clean-room-record.md` SHALL contain a contribution entry listing the public reference-implementation workspace documents consulted.

### Requirement 8 — Authority boundary and determinism

- [REQ-801] WHERE code is added by this slice THEN no file under `internal/canon/` SHALL be modified.
- [REQ-802] WHEN the test suite runs THEN the architecture boundary test SHALL fail if any package under `internal/canon/` imports `internal/contracts`.
- [REQ-803] WHEN `pyra gate` runs on identical repository state THEN its findings, ordering, severity, exit status, JSON, and SARIF SHALL be byte-identical to the output before this slice.
- [REQ-804] WHEN extraction and linking run twice on identical workspace state THEN Pyra SHALL produce byte-identical contracts, links, and edges.
- [REQ-805] WHEN extraction, linking, check, or breaking comparison runs THEN Pyra SHALL perform no network access and invoke no LLM.
- [REQ-806] WHEN extractors are written THEN contributors SHALL derive them from framework documentation and the reference implementation's public documentation, without including reference-implementation source or queries.

## Success Metrics

- A two-member fixture (a Go chi provider with an OpenAPI file and a TypeScript axios consumer) produces `exact` links for every static call, `candidate` links for prefix-unknown routes, and unmatched entries with reasons for dynamic URLs.
- `pyra workspace check` exits 1 on a fixture with a forbidden edge and 0 on a conformant fixture.
- `pyra workspace breaking` reports a removed operation, and reports `uncertain` when the base OpenAPI document is absent.

## Risks

- Framework route extraction is heuristic. Labels (`exact`, `candidate`, unmatched) keep false certainty out of results. The documentation must state the extraction matrix precisely.
- Large workspaces multiply extraction time. Extraction reuses each member's snapshot file list and runs per member with bounded concurrency.

## Assumptions

- graph-edge-resolution has shipped the additional import strategies and the parsed languages used by the framework extractors.
- Member paths remain confined to the workspace root, as the current manifest validation requires.

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-N3GWW3KZRC56
- OKF-SGZ2E6T4HZZM

## Related Designs

- OKF-54A5Q9FR55GN
- OKF-GFG265NFXCGS

