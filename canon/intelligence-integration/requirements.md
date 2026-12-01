---
schema_version: 1
id: OKF-1S8PK4X03JRA
type: requirement
---

# Requirements Document — Repository-intelligence feature integration

## Problem

Pyra has a deterministic authority/control plane for typed Canon, relationship integrity, policy gates, and Canon-to-code grounding. The reference implementation has a substantially broader repository-intelligence product surface: persistent source indexing, generated repository knowledge, hybrid retrieval and answers, richer graph/git/health/security/coverage analysis, multi-repository workspaces, service and UI surfaces, agent plugins, and operational tooling. Users should be able to obtain the reference implementation's implemented feature set through Pyra without weakening, coupling to, or changing Pyra's existing authority/control plane.

The integration must therefore add a separate intelligence plane. Generated or inferred material may inform users and agents, but it must never become Canon, alter gate outcomes, or gain authority without the existing explicit approval and projection workflow.

## Requirements

### Requirement 1 — Preserve the authority/control plane

- [REQ-101] WHEN any new intelligence feature is added THEN no existing file under `internal/canon/` SHALL be modified for that feature.
- [REQ-102] WHEN any new intelligence feature is added THEN no package under `internal/canon/` SHALL import the new intelligence, persistence, network, LLM, server, UI, workspace, telemetry, or authentication packages.
- [REQ-103] WHEN `pyra gate` runs against a fixed repository state THEN its findings, ordering, severity, exit status, and SARIF SHALL remain identical with the intelligence plane enabled or disabled.
- [REQ-104] WHEN existing Canon CLI or MCP operations are invoked THEN their names, schemas, semantics, and error behavior SHALL remain backward compatible.
- [REQ-105] WHEN the intelligence plane is unavailable, unconfigured, stale, corrupt, or failing THEN Canon authoring, projection, validation, relationship checks, rebuilding, grounding, and gate execution SHALL remain operational.
- [REQ-106] WHEN generated, mined, synthesized, imported, or inferred content is stored THEN Pyra SHALL classify it as non-authoritative Reference or intelligence data.
- [REQ-107] WHEN an intelligence feature identifies a possible decision or policy THEN Pyra SHALL require the existing explicit human approval and Canon projection path before treating it as authority.
- [REQ-108] WHEN intelligence results are shown beside Canon THEN Pyra SHALL label authority status and provenance so a client can distinguish accepted Canon from inferred evidence.
- [REQ-109] WHEN new analysis findings are produced THEN they SHALL remain advisory outside the existing gate implementation.
- [REQ-110] WHEN the complete test suite runs THEN the authority architecture boundary tests SHALL prove the absence of reverse dependencies from `internal/canon/` into the intelligence plane.

### Requirement 2 — Clean-room and license-safe parity

- [REQ-201] WHEN reference-implementation behavior is reimplemented THEN Pyra SHALL derive the implementation from observable behavior and documented contracts rather than copying AGPL-covered source or assets.
- [REQ-202] WHEN any reference-implementation dependency, code, query, template, schema, or asset is proposed for reuse THEN its license compatibility SHALL be documented and approved before inclusion.
- [REQ-203] WHEN parity can be achieved through a stable external adapter THEN Pyra SHALL permit that adapter without making the reference implementation a dependency of the authority path.
- [REQ-204] WHEN an installation of the reference implementation is absent THEN Pyra's native authority and existing intelligence features SHALL continue to function.

### Requirement 3 — Repository ingestion and persistent indexing

- [REQ-301] WHEN a user initializes repository intelligence THEN Pyra SHALL parse supported source, test, configuration, documentation, and generated-file categories into a persistent index.
- [REQ-302] WHEN ingestion completes THEN Pyra SHALL persist symbol, file, dependency, git, decision-evidence, health, and repository metadata needed by later queries.
- [REQ-303] WHEN a repository contains ignored or excluded paths THEN ingestion SHALL honor repository ignore rules and configured exclusions.
- [REQ-304] WHEN repository content changes THEN Pyra SHALL incrementally index only affected files, symbols, graph edges, and derived artifacts.
- [REQ-305] WHEN filesystem watching is enabled THEN Pyra SHALL debounce changes and invoke incremental indexing without blocking authority operations.
- [REQ-306] WHEN an index is rebuilt THEN Pyra SHALL reindex it fully without requiring LLM calls.
- [REQ-307] WHEN indexed state is deleted THEN Pyra SHALL remove only Pyra-owned intelligence data and preserve Canon, source, and unrelated user configuration.
- [REQ-308] WHEN source locations are returned from an index THEN Pyra SHALL verify or clearly mark their freshness against the current working tree.
- [REQ-309] WHEN an indexed commit differs from the live repository THEN every affected API and MCP result SHALL expose a stale-state warning.

### Requirement 4 — Generated repository knowledge and providers

- [REQ-401] WHEN repository knowledge generation is requested THEN Pyra SHALL generate deterministic structural pages without requiring an LLM.
- [REQ-402] WHEN prose generation is enabled THEN Pyra SHALL connect to configured hosted and local OpenAI-compatible providers through an interface outside the authority path.
- [REQ-403] WHEN prose or embeddings require credentials THEN Pyra SHALL keep credentials outside repository content and redact them from logs and diagnostics.
- [REQ-404] WHEN model-backed generation runs THEN Pyra SHALL track provider, model, token, and estimated cost metadata.
- [REQ-405] WHEN generated knowledge is refreshed THEN Pyra SHALL regenerate only content invalidated by source or dependency changes where possible.
- [REQ-406] WHEN a user corrects generated knowledge THEN Pyra SHALL preserve the correction across regeneration and record its provenance.
- [REQ-407] WHEN a user expands or regenerates selected knowledge THEN Pyra SHALL scope the operation to the selected artifact or subsystem.
- [REQ-408] WHEN generated content is exported THEN Pyra SHALL emit Markdown and machine-readable architecture representations including Structurizr DSL.
- [REQ-409] WHEN generated content is styled THEN Pyra SHALL apply a selectable wiki style without changing the underlying indexed facts.

### Requirement 5 — Retrieval, answers, and context

- [REQ-501] WHEN a user searches repository intelligence THEN Pyra SHALL provide full-text, semantic, symbol, path, and automatic hybrid modes.
- [REQ-502] WHEN hybrid retrieval combines result sets THEN Pyra SHALL return ranked results with the contributing search method and citations.
- [REQ-503] WHEN a user asks a repository question THEN Pyra SHALL synthesize an answer from retrieved evidence with source citations and a retrieval-quality signal.
- [REQ-504] WHEN no LLM provider is configured THEN search, symbol lookup, structural context, and deterministic summaries SHALL remain usable.
- [REQ-505] WHEN a user requests context for files, modules, or symbols THEN Pyra SHALL batch targets and return summaries, signatures, architectural layer, hotspot state, ownership, history, decisions, metrics, callers, callees, and stable symbol IDs as requested.
- [REQ-506] WHEN a user requests one symbol THEN Pyra SHALL return verified source bounds and freshness information.
- [REQ-507] WHEN a user asks why code is shaped a certain way THEN Pyra SHALL combine accepted Canon, non-authoritative decision evidence, and git archaeology while preserving their distinct trust labels.
- [REQ-508] WHEN an answer or context result is cached THEN Pyra SHALL invalidate it when its indexed evidence changes.

### Requirement 6 — Graph and architecture intelligence

- [REQ-601] WHEN indexing source THEN Pyra SHALL maintain file-level and symbol-level dependency graphs.
- [REQ-602] WHEN a user requests an overview THEN Pyra SHALL return modules, entry points, dependency structure, ownership, git health, and principal risks.
- [REQ-603] WHEN a user requests a dependency path THEN Pyra SHALL return direct paths or nearest-common-dependency context when no direct path exists.
- [REQ-604] WHEN a user requests execution flows THEN Pyra SHALL return ranked call paths from detected or selected entry points.
- [REQ-605] WHEN a user requests architecture metrics THEN Pyra SHALL report coupling, propagation cost, centrality, communities, cycles, and an explained architecture score.
- [REQ-606] WHEN a user requests blast radius THEN Pyra SHALL traverse structural and optionally behavioral dependencies to the requested depth.
- [REQ-607] WHEN workspace dependency rules are configured THEN Pyra SHALL report architecture conformance violations and cross-repository cycles.
- [REQ-608] WHEN a refactoring suggestion is selected THEN Pyra SHALL generate a reviewable proposed patch without applying it automatically.

### Requirement 7 — Git, risk, health, and dead-code intelligence

- [REQ-701] WHEN git history is available THEN Pyra SHALL compute churn, ownership, bus factor, co-change, bug-fix history, and blame-derived evidence.
- [REQ-702] WHEN a user evaluates a target THEN Pyra SHALL report hotspot, ownership, dependency, test-gap, co-change, and historical-risk signals.
- [REQ-703] WHEN a user evaluates a commit, range, or working-tree diff THEN Pyra SHALL report newly introduced or worsened defect, maintainability, and performance findings attributable to that change.
- [REQ-704] WHEN risk is ranked THEN Pyra SHALL include repository-relative percentile, classification, supporting evidence, and review directives.
- [REQ-705] WHEN health is evaluated THEN Pyra SHALL provide repository KPIs, per-file scores, localized findings, trends, confidence, and structured remediation suggestions.
- [REQ-706] WHEN dead code is evaluated THEN Pyra SHALL report unreachable symbols by confidence and cleanup impact.
- [REQ-707] WHEN workspace mode is active THEN dead-code analysis SHALL account for cross-repository consumers.
- [REQ-708] WHEN a deterministic analysis runs on identical indexed state and configuration THEN it SHALL return identical results.

### Requirement 8 — Coverage, impacted tests, and security

- [REQ-801] WHEN a supported coverage report is supplied THEN Pyra SHALL ingest LCOV, Cobertura, Clover, and coverage.py data.
- [REQ-802] WHEN per-test coverage data is supplied THEN Pyra SHALL map tests to covered files and line ranges.
- [REQ-803] WHEN a change is evaluated THEN Pyra SHALL identify tests whose measured coverage intersects changed lines.
- [REQ-804] WHEN measured coverage is absent THEN Pyra SHALL label graph-inferred test relationships as inferred rather than measured.
- [REQ-805] WHEN security scanning runs on the working tree THEN Pyra SHALL report supported secret and security signal findings without transmitting source externally.
- [REQ-806] WHEN full-history security scanning is requested THEN Pyra SHALL inspect reachable git history and report commit/path evidence without rewriting history.
- [REQ-807] WHEN sensitive findings are rendered THEN Pyra SHALL redact secret values while retaining actionable locations and fingerprints.

### Requirement 9 — Decisions and knowledge lifecycle

- [REQ-901] WHEN architectural decision records are discovered or imported THEN Pyra SHALL retain their verbatim evidence and source provenance as Reference unless projected through the existing Canon workflow.
- [REQ-902] WHEN decision evidence is searched THEN Pyra SHALL label matches as exact, fuzzy, or unverified.
- [REQ-903] WHEN users list, inspect, create, or supersede authoritative decisions THEN Pyra SHALL continue to use the existing Canon artifact lifecycle.
- [REQ-904] WHEN mined decision evidence conflicts with accepted Canon THEN Pyra SHALL surface the conflict without changing or overriding Canon.

### Requirement 10 — Multi-repository workspaces

- [REQ-1001] WHEN a workspace is configured THEN Pyra SHALL manage multiple named repositories with independent index freshness and configuration.
- [REQ-1002] WHEN a workspace query runs THEN Pyra SHALL resolve repository-qualified symbols and return the originating repository in every result.
- [REQ-1003] WHEN cross-repository dependencies exist THEN Pyra SHALL include them in search, blast-radius, dead-code, architecture, and change-impact results.
- [REQ-1004] WHEN one repository is unavailable THEN Pyra SHALL report its status without preventing queries against available repositories.
- [REQ-1005] WHEN workspace configuration changes THEN Pyra SHALL preserve each repository's Canon store and authority behavior.

### Requirement 11 — MCP, API, dashboard, and editor surfaces

- [REQ-1101] WHEN Pyra serves MCP THEN it SHALL provide stdio and an explicitly enabled streamable HTTP transport.
- [REQ-1102] WHEN compatibility mode is requested THEN Pyra SHALL provide legacy SSE MCP transport or return an actionable incompatibility error.
- [REQ-1103] WHEN network transports are enabled THEN Pyra SHALL require explicit bind, authentication, authorization, origin, and TLS configuration appropriate to the deployment.
- [REQ-1104] WHEN MCP tools are listed THEN Pyra SHALL provide a curated default intelligence surface and separately discoverable specialist tools without hiding existing authority tools.
- [REQ-1105] WHEN an MCP result depends on indexed state THEN it SHALL include indexed revision, index age, evidence basis, and stale warning metadata.
- [REQ-1106] WHEN an intelligence MCP tool is read-only THEN its MCP annotations SHALL declare it read-only and non-destructive.
- [REQ-1107] WHEN the service API is enabled THEN Pyra SHALL expose the indexed repositories, search, context, symbols, graph, risk, health, dead code, coverage, decisions, and operational state through versioned endpoints.
- [REQ-1108] WHEN the dashboard is enabled THEN Pyra SHALL expose repository overview, search, graph, health, hotspots, findings, change impact, decisions, coverage, and configuration views.
- [REQ-1109] WHEN the VS Code extension is installed THEN it SHALL expose branch risk, change intelligence, diagnostics, file scores/decorations, gutter heat, hovers, dashboards, trees, refactoring lenses, staleness, status, onboarding, and agent handoff.
- [REQ-1110] WHEN UI clients consume the API THEN shared types, API client contracts, and reusable UI components SHALL remain versioned and independently testable.

### Requirement 12 — Agent integrations and output distillation

- [REQ-1201] WHEN agent integration is configured THEN Pyra SHALL configure the reference implementation's checked-in target set—Claude Code, Codex, VS Code, Cursor, OpenCode, and Hermes—while retaining Pyra's existing Pi and Kiro integrations.
- [REQ-1202] WHEN Pyra writes agent configuration THEN it SHALL merge only owned entries and preserve unrelated user content, comments where supported, and line endings.
- [REQ-1203] WHEN a host configuration cannot be safely parsed or preserved THEN Pyra SHALL decline the write and print a manual configuration.
- [REQ-1204] WHEN augment hooks run THEN Pyra SHALL inject relevant repository context and freshness notices without modifying authority state.
- [REQ-1205] WHEN rewrite hooks wrap shell commands THEN Pyra SHALL preserve the host permission model and avoid silent permission escalation.
- [REQ-1206] WHEN command output is distilled THEN Pyra SHALL produce a compact errors-first representation with a reversible path to the original output.
- [REQ-1207] WHEN distillation occurs THEN Pyra SHALL record token and estimated cost savings by command and integration source.
- [REQ-1208] WHEN plugins are packaged THEN Pyra SHALL provide equivalent skills, commands, MCP registration, and hooks for the supported Claude Code and Codex plugin surfaces.
- [REQ-1209] WHEN agent configuration is removed THEN Pyra SHALL remove only owned entries and report all retained files or settings.

### Requirement 13 — Operations, configuration, and product lifecycle

- [REQ-1301] WHEN a user requests status THEN Pyra SHALL report index revision, freshness, page/symbol counts, providers, workspace state, and active service surfaces.
- [REQ-1302] WHEN diagnostics run THEN Pyra SHALL check configuration, providers, credentials presence, database/index health, repository drift, agent registrations, ports, and repairable problems.
- [REQ-1303] WHEN repair is requested THEN Pyra SHALL preview and apply only deterministic owned-configuration repairs.
- [REQ-1304] WHEN telemetry is enabled THEN Pyra SHALL collect only documented anonymous operational fields under explicit, inspectable consent controls.
- [REQ-1305] WHEN telemetry is disabled THEN Pyra SHALL perform no telemetry network requests.
- [REQ-1306] WHEN authentication is configured THEN Pyra SHALL provide login, logout, current-identity inspection, token expiry, and secure local token storage for remote services.
- [REQ-1307] WHEN users inspect release changes THEN Pyra SHALL provide an offline-capable `what's new` view from packaged release notes.
- [REQ-1308] WHEN users estimate generation cost THEN Pyra SHALL provide provider/model estimates before paid work begins.
- [REQ-1309] WHEN Pyra-owned intelligence is uninstalled THEN Pyra SHALL remove owned data and integrations while preserving Canon and reporting everything left behind.
- [REQ-1310] WHEN deployment artifacts are built THEN Pyra SHALL provide reproducible local and containerized service startup.

### Requirement 14 — CLI and MCP parity ledger

- [REQ-1401] WHEN the integration is complete THEN every CLI capability in Annex A SHALL map to a Pyra command, subcommand, or documented equivalent workflow.
- [REQ-1402] WHEN the integration is complete THEN every MCP capability in Annex B SHALL map to a Pyra MCP tool or a documented composition of Pyra tools with equivalent observable output.
- [REQ-1403] WHEN an existing Pyra command already satisfies a parity item THEN the implementation SHALL extend or reuse that command rather than add a synonymous command.
- [REQ-1404] WHEN a parity item cannot preserve the authority boundary THEN it SHALL remain unimplemented until a revised requirement receives explicit human approval.
- [REQ-1405] WHEN a parity claim is accepted THEN an automated contract test SHALL demonstrate it against a fixed fixture.

## Success Metrics

- Every Annex A and Annex B item has a requirements/design/test trace and no unresolved parity gap.
- The same authority fixtures produce byte-identical gate output and exit status before and after enabling the intelligence plane.
- Canon operations pass with the intelligence database absent, corrupt, locked, stale, or intentionally disabled.
- Generated and inferred content is never returned as accepted Canon without existing approval and projection.
- A user can initialize, incrementally update, query, analyze, serve, visualize, and integrate a single repository or workspace using Pyra alone.
- Deterministic analysis works without an LLM or network; model-backed and remote-service capabilities are explicit opt-ins.

## Risks

- **Scope size.** This is a multi-release product expansion across Go, web, editor, persistence, and service surfaces. Design must define independently shippable slices without treating partial delivery as full parity.
- **Authority contamination.** Shared storage, types, or orchestration could accidentally let inferred data influence Canon or gate behavior. The dependency direction and failure-isolation tests are release blockers.
- **License contamination.** The reference implementation is AGPL-3.0-or-later while Pyra has a different license. Clean-room functional reimplementation and dependency review are mandatory.
- **Single-binary pressure.** Web assets can be embedded, but vector databases, model providers, editor extensions, and server transports may conflict with Pyra's current small offline binary. Design must separate core, optional, and external artifacts without splitting authority behavior.
- **Security expansion.** HTTP, authentication, credentials, telemetry, generated patches, plugins, and secret scanning materially increase the attack surface.
- **Semantic false parity.** Similar command names hide different contracts. The parity ledger and fixture-based contract tests must compare behavior, evidence, freshness, and trust labels rather than names.

## Assumptions

- “All features” means functionality implemented in the pinned reference-implementation revision, not roadmap promises or hosted systems absent from the checked-in source.
- Existing Pyra authority/control-plane behavior is the invariant; feature parity must adapt to it rather than change it.
- Requirements approval authorizes design work only. It does not authorize implementation.

## Related Requirements

- OKF-3YZWFZ1FF1C3
- OKF-9YDTJPJ59W6X
- OKF-A9A05Q5BP012
- OKF-BGBM6E7V1CPH
- OKF-DEBA7FA1Z6A5
- OKF-E6BA6PHEFK4Q
- OKF-G7NDSBZ4W37H
- OKF-SGZ2E6T4HZZM

## Related Designs

- OKF-1C77D0ZA6CYR
- OKF-3FKN7JQ8CB3K
- OKF-3VJSKN4WQ0ZF
- OKF-54A5Q9FR55GN
- OKF-8ZD4MDP2T7EC
- OKF-B0RBDAA3VGDC
- OKF-NF15F2MWMYGX
- OKF-Y0J3D76SMBHP

