# Architecture

Pyra is a **single Go binary** that gives AI coding agents an enforceable authority
layer over one substrate: plain Markdown plus YAML frontmatter, versioned in Git. It is
built for spec-driven development, where the specs a workflow already produces become
typed, gated **Canon** that agents are held to automatically.

Pyra holds two kinds of memory:

- **Canon**, the *authority* tier. Typed, validated, enforced normative artifacts
  (requirements, decisions, designs, roadmaps, prompts). This is the durable system of
  record: *what is true.* The authority engine is a faithful Go port of **rac-core**
  ("Requirements as Code").
- **Reference**, the *discoverability* tier. Optional ingested documentation (crawled
  sites, imported Markdown) rendered as a navigable Open Knowledge Format (OKF) bundle of
  abundant, summarized, fast-changing supporting material.

Alongside these two memory tiers, Pyra exposes a third, non-memory capability:

- **Code intelligence**, a *live view of source*. Not stored memory — a read-only,
  structural read of the repository's code via a pure-Go tree-sitter runtime
  (`internal/codeintel`). It answers "what does the code actually do?" (outline, symbols,
  source, callers, map, definition, check) with byte-precise, token-cheap results behind
  stable **symbol-ids**, and **grounds Canon in code**: it resolves an authoritative
  artifact to the real symbols it governs, and a symbol back to the artifacts that
  reference it. This centralizes authoritative decisions and real code search into one
  binary and one MCP server.

The guiding model:

> **Memory is Canon. Context is the budgeted projection of Canon plus Reference.
> AI lives only in the projection. The substrate is Git. Indexes are derived.**

The tool is **authority-first**: Canon leads and is enforced, and Reference supports it.
The agent-facing loop is **discover (fuzzy) → ground (in Canon, with a citation) →
assemble (under a token budget)**.

---

## Design principles

1. **The authority path is deterministic and AI-free.** No package under
   `internal/canon/...` may import the summarizer, an HTTP client, or an on-device LLM
   bridge, a constraint enforced by a build-failing architecture test
   (`internal/canon/archcheck_test.go`). Classification, validation, relationship
   integrity, and the gate are pure functions of repository state.
2. **Authority and discoverability are orthogonal.** Relevance (search) is upstream of
   truth (grounding). The agent always lands on an authoritative, status-checked artifact,
   not a similar-looking chunk.
3. **Indexes are derived, rebuildable projections.** Full-text search, the relationship
   graph, and summaries can be deleted and regenerated from the Markdown; truth is never
   coupled to plumbing.
4. **Type-conditional strictness.** Canon *blocks* (the gate); Reference *warns* (filing-
   cabinet health). One store holds both honestly.
5. **Additive and backward compatible.** A store with no Canon behaves exactly like the
   original Pyra; no gate is imposed on a pure-Reference store.
6. **Writes happen outside the serve path.** All mutation is via CLI / Git PR review; the
   MCP server is read-only.
7. **Code intelligence is read-only, pure-Go, and outside the authority path.**
   `internal/codeintel` only reads source (never mutates), honors `.gitignore`, and
   confines traversal to the working root. It uses a **pure-Go, cgo-free** tree-sitter
   runtime with embedded grammars, so it adds no native toolchain and the binary still
   cross-compiles with plain `go build`. It lives outside `internal/canon/...` and a
   dedicated boundary test proves the authority path never depends on it, so the gate stays
   deterministic and offline.
8. **The gate evaluates change, not just Canon.** By default `pyra gate` checks that
   *Canon* is well-formed; in change-aware mode (`--diff` / `--since` / `--changed`) it
   also reports which Accepted Canon governs each changed file and flags drift on touched
   code. This mapping needs `store` + `codeintel`, so it lives in `internal/changegate`,
   **outside** `internal/canon/...` — the same quarantine as code intelligence, enforced by
   the same boundary test. It stays a pure structural function of repository state (no LLM,
   no network): it surfaces and cites governed change, it never renders a semantic verdict.

---

## High-level structure

```mermaid
flowchart TB
    subgraph CLI["cmd/pyra (Cobra)"]
        ingest["crawl, import, update"]
        author["new, promote"]
        check["validate, gate, relationships, inspect"]
        ops["serve, rebuild, export, demo"]
    end

    subgraph Store["internal/store: unified composition seam"]
        load["Load(): Canon[] + Reference[]"]
        idx["derived: search index, graph, relationships"]
    end

    subgraph Canon["internal/canon/*: AUTHORITY (deterministic, AI-free)"]
        parse["parse → Product AST"]
        classify["classify (type inference)"]
        validate["validate (type rules + standards)"]
        relate["relate (typed edge graph)"]
        gate["gate (→ SARIF, exit code)"]
    end

    subgraph Ref["internal/*: REFERENCE + PROJECTION (AI allowed)"]
        crawl["crawler, importer, normalize, writer"]
        search["search (Bleve)"]
        retrieval["retrieval (discover→ground→assemble)"]
        summarize["summarize (extractive / Apple FM / Ollama / API)"]
        scale["scale (RAG graduation)"]
    end

    subgraph Code["internal/codeintel: CODE INTELLIGENCE (pure-Go, read-only, offline)"]
        engine["engine (tree-sitter extract / check / resolve)"]
        codeops["ops (outline, symbols, source, callers, map, definition)"]
        reg["registry (//go:embed grammars + .scm queries)"]
    end

    subgraph CGate["internal/changegate: CHANGE-AWARE GATE (outside authority path)"]
        csrc["source (git staged / --since / --changed)"]
        cgov["govern (changed files → governing Canon)"]
        cdrift["drift (touched symbol no longer resolves)"]
    end

    subgraph MCP["internal/mcp: read-only server"]
        tools["Canon + discovery tools"]
        codetools["code tools + grounding (code_for_artifact / artifacts_for_symbol)"]
    end

    CLI --> Store
    CLI --> codeops
    CLI --> CGate
    Store --> Canon
    Store --> Ref
    MCP --> Store
    MCP --> codeops
    codetools --> Store
    codetools --> codeops
    codeops --> engine
    engine --> reg
    cgov --> Store
    cdrift --> codeops
    CGate --> gate
    retrieval --> search
    retrieval --> relate
    gate --> CLI
    gate -. no dependency .-> Code
    gate -. no dependency .-> CGate
```

The dashed edges are load-bearing: `internal/codeintel` and `internal/changegate` both sit
outside `internal/canon/...`, so the gate's dependency graph — and therefore its
deterministic, offline behavior — is unaffected by either. The change-aware gate *consumes*
the corpus gate's classifier (`gate.ApplyPolicy`) and merges its findings; the corpus gate
never depends on it.

---

## Package map

### Authority engine: `internal/canon/...` (ported from rac-core)

| Package | Responsibility | rac-core origin |
|---|---|---|
| `canon` | Corpus loader: walk Canon roots, parse, harden frontmatter, classify, resolve identity → `Artifact` | `core/corpus.py` |
| `canon/model` | The "Product AST": `Product`, `Requirement`, `MalformedRequirement`, `Issue`, `Frontmatter` | `core/models.py` |
| `canon/parse` | Markdown → `Product` via **goldmark** (fence-aware section + requirement extraction) | `core/markdown.py` |
| `canon/artifacts` | The five typed `ArtifactSpec`s: required/recommended/optional sections, synonyms, metadata enums, retired-status | `core/artifacts.py` |
| `canon/classify` | Type inference by section scoring (`required + 0.5·recommended` over a ceiling; unknown below 0.5 / no required match) | `core/classification.py` |
| `canon/frontmatter` | Strict YAML envelope: unknown/duplicate-key rejection, alias/depth/size bomb guards, schema-version migration | `core/frontmatter.py` |
| `canon/identity` | Mint opaque IDs (`<repo-key>-<12-char Crockford base32>`); resolve canonical ID + legacy aliases | `core/identity.py` |
| `canon/validate` | Type-conditional validation + requirement-quality standards (BCP-14/RFC 8174, ISO/IEC/IEEE 29148, EARS), metadata enums, ticket format-lint | `core/validation.py` |
| `canon/relate` | Typed relationship graph + integrity (referential, range, edge-legality, status-consistency, acyclicity) and the display/traversal/portfolio views | `core/relationship_types.py`, `services/relationships.py` |
| `canon/recency` | Git-derived modification times (mtime fallback) | `services/recency.py` |
| `canon/gate` | Orchestrate validate + relate + load issues; apply enforcement policy; aggregate result | `services/gate.py` |

### Composition, retrieval, output, and serving

| Package | Responsibility |
|---|---|
| `internal/config` | `.okf/config.yaml`: `repository_key`, `canon_roots`, `spec_roots`, `code_roots`, `ticketing.provider`, `enforcement` policy |
| `internal/store` | The seam: load both tiers into one `Item`, build the unified search index, relationship graph, and resolved relationships; `Rebuild()` regenerates all derived state. `LoadCanon` loads only the Canon tier (no Reference, no search index) for latency-bound readers such as the context hooks |
| `internal/retrieval` | The agent loop: `Assemble` = discover (both tiers) → ground (Canon: status, edges, citation; resolve superseded → successor) → pack under a token budget (Canon-first; `[REQ-NNN]` text kept verbatim; overflow → follow-up) |
| `internal/sarif` | SARIF 2.1.0 emitter for CI |
| `internal/strictjson` | Decodes a document a caller outside Pyra writes (an analyzer-facts document, a `pyra require` payload) against an exact shape: no unknown, repeated, or differently cased key, every required field present and typed, no `null`, and nothing after the document. |
| `internal/changegate` | The **change-aware gate** (outside `internal/canon/...`): given a changed-file set (git staged / `--since` / explicit), resolve which Accepted Canon artifacts govern each file (literal path or symbol-id citation, deterministic full-corpus scan) and report drift on touched code. Emits ordinary `model.Issue`s classified by the shared `gate.ApplyPolicy` and merged into the corpus result. Depends on `store` + `codeintel`, so it is quarantined here and a boundary test forbids `internal/canon/...` from importing it. |
| `internal/changerisk` | **Change-risk** (outside `internal/canon/...`): score a change (staged / commit / range) for defect risk from Kamei JIT diff metrics, lead with a repo-relative ranking, and emit PR directives (`risk-missing-tests`, `risk-missing-cochanges`, `risk-will-break`, `risk-governance` — the last reusing `changegate`). The scoring model + learned constants are confined to `model_constants.go` (swappable) and pinned by a parity test. Emits `model.Issue`s merged via `gate.ApplyPolicy`. Depends on `gitint` + `codeintel` + `store`. |
| `internal/deadcode` | **Dead-code detection** (outside `internal/canon/...`): a thin consumer of `codegraph.Reachability` — it takes the `Unreachable` set, tiers each symbol by confidence (high = no references · medium = has textual/dynamic references · low = test helper) via one whole-source scan, estimates cleanup impact (line count via `codeintel.Source`), and flags governed dead code (an unreachable symbol still cited by Canon, literal symbol-id match). Excludes `Test*`/`main`. Surfaced via `pyra dead-code` and `get_dead_code`. Depends on `codegraph` + `codeintel` + `store`. |
| `internal/codehealth` | The **code-health layer** (outside `internal/canon/...`): scores every file across three independently-capped signals (defect / maintainability / performance) from a ~28-marker deterministic biomarker roster over `codeintel` (a new AST-**metrics** pass: cyclomatic complexity, nesting, LCOM4 field access, error patterns), `gitint`, `codegraph`, and Canon governance, plus LCOV/Cobertura coverage ingestion and a Rabin–Karp clone detector. The scoring **kernel + calibrated constants** are confined to `kernel_constants.go` and pinned by a parity test. Surfaced via `pyra health` and `get_health`. Governance markers (`ungoverned_hotspot`/`stale_governance`/`contradictory_decision`) are the authority tie-in. The performance dimension is scored from the loop-scoped markers of `internal/perf`, which are performance-only (`dimensions`) under a 2.0 category cap. `expected` findings are not scored and are hidden unless `--all` is given. The REQ-902 `suggestion` label is computed over non-performance findings, so it is unchanged. `Inputs.Triage` (supplied by `internal/triage`) fingerprints findings; `false_positive` and still-`resolved` findings are neither scored nor listed unless `IncludeTriaged` is set. `CloneOccurrences` keeps clone spans, including same-file clones, for plans without changing the `dry_violation` finding. Depends on `codeintel` + `gitint` + `codegraph` + `store` + `changegate` + `perf`. |
| `internal/perf` | **Performance detection** (outside `internal/canon/...`):
  - `LoopScan` finds the loop statements and loop callbacks declared per language under `profile.json` `loops` and `loop_callbacks`.
  - `sinks_constants.go` maps normalized callees to I/O, query, and regex-compile sinks, citing library documentation per entry.
  - The same scan detects string `+=` accumulation and sequential awaits.
  - `Chain` follows `calls` edges at or above `DefaultMinConfidence` for up to three hops, to repository functions that contain a sink.
  - Each finding is labelled with actionability, magnitude, and an `advisory:` remediation.
  - Depends on `codeintel` and `codegraph` only; code health adapts its findings. |
| `internal/refactor` | **Refactoring plans** (outside `internal/canon/...`):
  - `Plans` builds Extract Class (LCOM4 components), Extract Helper (clone pairs and identical free functions), Split File (label propagation over a `god_file`'s symbols), Break Cycle (a subset-DP minimum-confidence cut for cross-file SCCs of at most 12 symbols), and Move Method.
  - Each plan gets a blast radius, effort, benefit, and stable ID, ranked by benefit × (1 + PageRank) / effort.
  - `Patch` produces a verified delegation diff for identical free functions (Go, Python, JavaScript, TypeScript), and `DeletePatch` one for unreferenced, non-entry-point functions. Every other plan returns its steps with a reason. |
| `internal/patchcheck` | `UnifiedDiff`, a line-LCS diff with three lines of context, and `Verify`, which runs `git apply --check` on a temporary patch file with a temporary `GIT_INDEX_FILE`. The working tree and index never change. Used by `internal/refactor` and the snapshot deletion proposals. |
| `internal/triage` | **Finding triage** (outside `internal/canon/...`):
  - `Fingerprint` hashes the marker, file, function, and normalized source line.
  - `Store` persists `{status, reason, marker, file, file_sha, recorded_at}` atomically in `.pyra/intelligence/triage.json`. It refuses to write under a Canon root and leaves a corrupt file untouched.
  - `Hook` feeds statuses to code health, reopening `resolved` findings when the file content changes.
  - Nothing on the gate path imports it. |
| `internal/healthsession` | Builds the shared code-health session (inputs, triage hook, and refactoring inputs), so `pyra health`, `get_health`, `set_finding_status`, and `generate_refactoring_code{plan_id}` return the same findings and plans. |
| `internal/codegraph` | The **code dependency graph** (outside `internal/canon/...`): from one `codeintel.Facts` walk of the code roots (whose entries equal `codeintel.Map`'s) it builds two-tier file+symbol nodes with containment, reference (name-resolved, edge-to-all-matches `Out`), and derived file→file edges, then runs standard self-contained analyses — PageRank centrality, deterministic label-propagation communities, Tarjan SCC cycles, and entry-point reachability (whose unreachable set feeds dead-code, #5). A third build pass (`resolve.go`) labels every `Out` target with a kind, resolution origin, and fixed confidence (the single table in `edge_constants.go`) and adds external package nodes; `ReverseWithin`/`ForwardWithin` traverse labelled edges above a confidence floor. Surfaced via `pyra graph` (including `--edges`) and the `get_graph_centrality`/`get_communities`/`get_cycles` MCP tools (lazily built + cached on the server). No external graph library, no learned constants; betweenness + Leiden deferred. Depends on `codeintel` + `config`. |
| `internal/gitint` | The **git-intelligence layer** (outside `internal/canon/...`): from one bounded `git log --numstat` walk it derives per-file metrics (commit windows, churn, age, temporal hotspot score, ownership %, recent owner, contributor count, bus factor, co-change), a repo-relative hotspot ranking (top-quartile churn + activity floors), and top-level-module rollups — all anchored to HEAD's commit time for byte-identical reruns. Pure git (no `codeintel` import; the "co-change minus import edges" join lives in `changerisk`). Surfaced via `pyra hotspots` / `pyra ownership` and the `get_hotspots` / `get_ownership` MCP tools; the `Churn`/`CoChangePartners`/`AuthorCommits` API is preserved for `changerisk`. `ReworkByModule` (`rework.go`, behind `pyra hotspots --by module`) runs its own walk that also reads author emails, author times, and message bodies, so the hotspot walk is unchanged. |
| `internal/mcp` | Read-only MCP server exposing Canon + discovery tools, the code-intelligence tools, the two Canon↔code grounding tools, and the repository-intelligence tools. Intelligence tools are registered from the typed `intelligence.ToolSpec` table and return the `{result, _meta}` envelope. `budget.go` keeps each intelligence result within the token budget by shedding whole list entries in the spec's `ShedOrder`, then eliding the longest strings, and records `_meta.omitted` with retry arguments. Legacy tools keep `--max-result-chars` truncation. `toolsurface.go` applies the `default`/`lean`/`all` tool profile, from `mcp.tools` or `--tools`, after every tool is registered, so authority tools are never filtered. |
| `internal/hooks` | Hook installers for git, Claude Code, Codex, the Kiro IDE, and the Kiro CLI. Gate entries carry the `pyra-managed` marker. The opt-in context entries (`ContextInstaller`: Claude Code, Codex, and Kiro CLI) carry `pyra-managed:context`, and install touches only those, so gate entries stay byte-identical. Uninstall removes both. |
| `internal/hookctx` | The **agent context hooks** behind the hidden `pyra hooks run <event> --host <host>`. `Parse` and `Render` confine the host payload and output formats (Claude Code, Codex, Kiro CLI; pinned by fixtures under `testdata/`). `Run` builds the session-start briefing (index freshness, Accepted Canon count, governing Canon for working-tree changes) and the pre-edit notice (with per-session de-duplication under `.pyra/intelligence/hooks/`). Governance is `changegate.Governing` over `store.LoadCanon`, which reads only the Canon tier. `Invoke` enforces the 2-second deadline and `recover()`, and fails silently. The boundary test forbids `internal/canon/...` and the gate command from importing it. |
| `internal/intelengine` | The **engine adapter** (outside `internal/canon/...`): implements `intelligence.Analyzer` over `changerisk`, `gitint`, `codegraph`, and the `changerisk` test-convention map, so `get_change_risk`, `get_risk`, `get_blast_radius`, `get_dependency_path`, and `get_execution_flows` return the same analysis as the CLI. Caches the graph, PageRank, and history per repository state (HEAD plus a working-tree status digest). Reads Canon only through `store` read APIs; the boundary test forbids `internal/canon/...` from importing it. |
| `internal/contracts` | **Cross-repository contracts** (outside `internal/canon/...`; a boundary test forbids Canon from importing it): per workspace member, extracts HTTP providers from OpenAPI 3.x documents and Go (net/http, chi, gin, echo), Python (FastAPI, Flask, Django), JS/TS (Express, NestJS), and Spring (Java, Kotlin) routes, and HTTP consumers from fetch, axios, requests, httpx, Go net/http, RestTemplate, and WebClient calls. Embedded queries under `queries/<lang>/` locate call sites; Go post-processors resolve same-file mount prefixes, and a literal evaluator folds literals, `+`, templates, f-strings, and `fmt.Sprintf`. `LinkAll` labels links `exact`/`candidate`, and dynamic consumers stay unmatched with a reason. It also reads package manifests (go.mod, package.json, pyproject.toml, requirements, Cargo.toml, pom.xml), and `CompareOpenAPI` reports breaking changes. Depends on `codeintel` only. |
| `internal/workspace` | **Multi-repository workspaces**: the confined membership manifest (with `rules` and `service_bases`), bounded-concurrency `Federation` queries, `BuildEdges` (contracts → `http` edges, manifest dependencies → `package` edges, persisted atomically to `.pyra/intelligence/workspace/{contracts,edges}.json`), `Analyze` (rules and cycles), `CrossRepoBlast`, and `CallTool`, which routes the workspace-capable MCP tools' `repo` argument for both the stdio and HTTP MCP faces. An unavailable member becomes a `Failure` entry and never blocks the others. |

### Code intelligence: `internal/codeintel` (pure-Go, read-only, offline)

A native Go re-implementation of structural code search/navigation over a **pure-Go,
cgo-free** tree-sitter runtime (`github.com/odvcencio/gotreesitter`). The `symbol-id`
scheme, output shapes, and extraction semantics mirror grove for parity.

| File | Responsibility |
|---|---|
| `codeintel.go` | Package doc + the output types (`Symbol`, `Defect`, `SourceResult`, `CallSite`, `FileMap`/`MapEntry`, `DefinitionResult`). |
| `symbolid.go` | The `symbol-id` scheme `<lang>:<relpath>#<name>@<line>` (1-based): `FormatID`, and the two distinct parsers `ParseID` and `ParsePos`. |
| `registry.go` + `registry/<lang>/` | `//go:embed`-ed per-language `tags.scm`/`locals.scm`/`imports.scm`/`types.scm` + `profile.json` (function kinds, containers, receiver fields, self names, import strategies); resolves a file to its grammar (via gotreesitter) and query set, reports `CoverageTier` (`full`/`partial`/`unparsed`). Default set: Bash, C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, TypeScript, TSX. Every query file was authored for Pyra from grammar node types. |
| `engine.go`, `resolve.go` | Parse-on-demand extraction (tags query → `Symbol`s, parent via `containers`, receiver of member references, overlap dedup), `Check` (ERROR/MISSING), and scope-aware `definition --at` resolution. |
| `ops.go`, `opshelpers.go`, `imports.go`, `ignore.go` | The seven operations, `.gitignore`-aware/root-confined directory walks, and import-edge resolution for `definition --at` (`dotted_package` / `relative_path`). |
| `facts.go`, `importres.go`, `manifests.go`, `coverage.go` | Graph-resolution inputs: per-file `Facts` (Map entries plus reference sites with receivers and local bindings, import bindings, re-exports, type bindings, return types, method owners); `ImportResolver` with the `dotted_package`, `py_init_reexport`, `relative_path`, `tsconfig_paths`, `package_workspaces`, `js_barrel`, `go_module`, `jvm_package_dir`, `c_include`, and `rust_module` strategies, reading each manifest once; `LanguageCoverage` for `pyra doctor`/`pyra intel status`. |
| `metrics.go`, `metricsprofiles.go` | Per-function AST metrics for code health, with a profile per default language. |

Grammars are embedded at build time via gotreesitter's `grammar_subset` build tags (set in
the Makefile), so no operation performs any network access and the release binary stays
lean. Both faces — CLI subcommands (`internal/cli/codeintel.go`) and MCP tools
(`internal/mcp/codeintel.go`) — call the same `Ops`, so their results are equivalent.

### Reference engine: existing Pyra packages (unchanged half)

`crawler`, `importer`, `reader`, `normalize`, `writer` (ingestion → OKF bundle);
`graph` (untyped backlinks); `search` (in-memory Bleve over both tiers); `context`
(legacy Reference-only assembly); `compress`, `tokens` (budgeting); `scale` (ceiling
detection + RAG guidance); `summarize` (+ `summarize/llm`: extractive `sumer`, Apple
Foundation Models, Ollama, OpenAI-compatible); `changelog`, `differ`, `updater` (live
update); `embed` (demo bundle); `util`, `types`.

---

## Data flow

### Ingestion (Reference)

```
crawl/import → RawDocument → normalize → NormalizedDocument
  → writer: assign paths, rewrite links, compute backlinks, generate summary
            (extractive or LLM), inject "> [!summary]" callout, write frontmatter
  → bundle on disk (concepts + index.md + changelog.txt)
```

### Authoring (Canon)

```
pyra new <type> <path>      → scaffold typed artifact, mint ID  (CLI only)
pyra promote <concept>      → seed a Canon draft from a Reference concept
human edits + Git PR review     → the trust boundary
pyra gate                   → CI check; blocks bad Canon (exit 1 + SARIF)
```

### The gate pipeline (`canon/gate`)

```mermaid
flowchart LR
    A[LoadCorpus] --> B[validate each artifact]
    A --> C[relate.Build → integrity]
    A --> L[load issues: frontmatter, identity]
    B --> D[apply enforcement policy]
    C --> D
    L --> D
    D --> E{any blocking?}
    E -->|yes| F[exit 1 + SARIF]
    E -->|no| G[exit 0]
```

`Policy` (from `.okf/config.yaml` `enforcement`) classifies each finding code as
blocking / advisory / disabled; otherwise the finding's intrinsic severity decides
(error → blocking).

### The change-aware gate (`internal/changegate`)

```mermaid
flowchart LR
    A["--diff / --since / --changed"] --> B["ChangedFiles: git or explicit → store-root-relative paths"]
    B --> C["govern: scan every Canon body<br/>(literal path / symbol-id citation)"]
    C --> D["superseded → live successor;<br/>skip dead authority"]
    B --> E["drift: cited symbol on a changed<br/>file no longer resolves (codeintel)"]
    D --> F["findings → model.Issue (severity warning)"]
    E --> F
    F --> G["gate.ApplyPolicy (shared classifier)"]
    G --> H["Result.Merge into the corpus result → one exit code"]
```

The change set is resolved from the git staged index (default), a `--since <ref>` range,
or an explicit `--changed` list (which bypasses git and works in a non-git tree). Paths are
normalized to store-root-relative slash form; anything outside the store root is dropped.
Governance is matched at **file granularity** by iterating the full Canon corpus in load
order (never the fuzzy search index) so results are complete and deterministic, and only
from **literal** references — a file path or a symbol-id whose path is that file — never
fuzzy matching. Two stable finding codes are emitted, both advisory by default and
escalatable via `enforcement`:

| Code | Meaning |
|---|---|
| `canon-governed-change` | a changed file is governed by an Accepted artifact (path or symbol-id citation) |
| `governed-symbol-unresolved` | a governing artifact cites a symbol on a changed file that no longer resolves (renamed / moved / deleted) |

Because the findings are ordinary `model.Issue`s classified by the same `gate.ApplyPolicy`
and merged with `Result.Merge`, every existing renderer (text / JSON / SARIF) and the single
exit code cover them with no new plumbing. With no change flag, the gate is byte-identical to
before.

### Trusted inputs and evidence (`internal/trusted`, `internal/evidence`)

For a pipeline that runs the gate on a change it does not trust, the gate takes its inputs from a
source the change cannot edit, and can write a record of the run. Every addition is behind a flag,
so the gate's default output is unchanged.

- **Git** runs only through `internal/gitexec`. It ignores system and global configuration,
  overrides every filter driver the repository defines, and never fetches. A guard test fails on
  any other git invocation. `gitexec.SetProcessContext` binds every later git command to one
  deadline, which `pyra require --timeout` sets, so no call site needs a context.
- **Writes** go only through `internal/statepath`. `PYRA_STATE_DIR` moves state out of the
  repository, and `--read-only` refuses every write except named outputs and temporary files.
  Both guards are source scans, like the one for git.
- **Configuration and Canon** come from `trusted.Resolve`: from `--config` and from `--canon-ref`,
  whose Canon is copied from git objects into a private temporary directory and loaded with
  `store.LoadIsolated`, which does not search the directories above it. The change and its code
  still come from the working tree.
- **The subject** comes from `changegate.DescribeSubject`: the source kind, the commit IDs, and
  the SHA-256 of a canonical diff whose options pin every setting configuration could change.
- **Change risk** reports `HistoryStatus`, which says whether the history was shallow or partial
  and where it was read (`--history-repo`).
- **`evidence.Build`** combines these with the gate's result and the typed `model.Facts` of each
  finding into `pyra.evidence/v1`, in canonical JSON: sorted keys, no clock, and a
  `result_sha256` over the compact result section. The codes are held to `internal/rulecatalog`,
  whose test scans the linked packages for every code they can emit.
- **Coverage**: `coverage.unparsed` lists the changed files that no grammar parses and no
  `--analyzer-facts` document describes, so a consumer can see what the code checks did not read.
- **Exit status 2** means the gate could not evaluate the change as asked, distinct from status 1,
  a gate that ran and blocked.
- **`pyra require`** (`internal/cli/require.go`) takes the same inputs from a strict
  `pyra.require/v1` payload, with full commit IDs only, forces read-only mode, calls
  `computeGateRun`, and prints only a verdict, whose `result_sha256` comes from
  `evidence.ResultSHA256`, the function `evidence.Build` uses.

### Retrieval (`internal/retrieval`)

```mermaid
sequenceDiagram
    participant Agent
    participant MCP
    participant Store
    Agent->>MCP: get_context(query, token_budget)
    MCP->>Store: Discover(query)  (Bleve over both tiers)
    Store-->>MCP: candidates (tier, score)
    MCP->>Store: ground Canon hits (status, edges, citation)
    Note over MCP: superseded → resolve to successor
    MCP->>MCP: assemble: Canon first; compress Reference;<br/>preserve [REQ-NNN] verbatim; overflow → follow-up
    MCP-->>Agent: budgeted context + citations
```

### Repository-intelligence engines (`internal/intelligence` ↔ `internal/intelengine`)

`internal/intelligence` owns the `Repository` seam and the snapshot. It never imports the
analysis engines, except the code graph's edge-origin table used to label snapshot edges. Instead it defines an `Analyzer` interface, and each face injects the
`internal/intelengine` implementation when it opens a repository
(`intelligence.NewRepository(root).WithAnalyzer(intelengine.New(root))`):

```
MCP / HTTP /mcp tool call
  → intelligence.ToolSpec.Request: typed arguments → QueryRequest (text/query alias the
    primary argument; undeclared arguments → ignored_arguments)
  → Repository.Query
      analyzer modes (risk, change risk, blast radius, dependency path, flows)
        → Analyzer (intelengine) → changerisk.Assess / gitint / codegraph
        → QueryResult{Data: structured engine result, Items: projection}
        (no analyzer → typed "unavailable" error, never placeholder scoring)
      all other modes → the intelligence snapshot
  → intelligence.CallTool: {result, _meta}
      _meta = indexed_revision, live_head, stale, index_age_seconds, timing_ms,
              evidence_basis, ignored_arguments
```

`get_change_risk` marshals its report with `changerisk.MarshalReport`, the same function
`pyra risk --json` uses, so the two outputs are identical by construction. The gate keeps
calling `changerisk.Assess` directly, so nothing in this path can change gate output.

The `_meta` envelope is MCP-only; HTTP `/v1/` keeps the `QueryResult` shape the TypeScript
client and VS Code extension consume.

### Contract linking (`internal/contracts` ↔ `internal/workspace`)

```
workspace manifest (members, rules, service_bases)
  → BuildEdges: per member, bounded concurrency (a missing member → Failure)
      contracts.ExtractMember(member root)
        codeintel.WalkFiles (gitignore-aware) → OpenAPI documents, source files, manifests
        providers: OpenAPI operations · framework routes (+ same-file prefixes; else prefix_unknown)
        consumers: client calls → literal evaluator → method + normalized path
                   (or unmatched: dynamic_url | unknown_base | computed_method)
        packages: declared names and dependencies
  → contracts.LinkAll: exact (same METHOD + path, known prefix)
                       candidate (after an unknown prefix or a service base)
  → edges: consumer repo → provider repo (http), dependent → owner (package), with evidence
  → .pyra/intelligence/workspace/{contracts,edges}.json (atomic; never a Canon root)
consumers of the edges:
  Manifest.Analyze(edges) → workspace status / rules / check (exit 1, SARIF) · get_conformance, get_architecture (repo=all)
  CrossRepoBlast → member blast radius (intelengine) + linked consumers in other members → get_blast_radius (repo=all)
  workspace breaking → git show base:spec vs head → CompareOpenAPI → findings + LinkAll consumers
```

IDs are `http::<METHOD>::<normalized path>`, and `grpc::` and `topic::` are reserved. Output is sorted at every step, so two runs on identical workspace state write byte-identical files. Nothing here feeds `pyra gate`.

### Hook context (`internal/hookctx`), budgeting, and profiles

```
agent host event (Claude Code / Codex SessionStart·PreToolUse, Kiro CLI agentSpawn; Kiro CLI ignores preToolUse stdout)
  → pyra hooks run <session-start|pre-edit> --host <host>   (stdin JSON; 2 s deadline; recover)
      hookctx.Parse(host) → {session_id, cwd, target paths}   (Codex: apply_patch file headers)
      FindRoot(cwd) → store.LoadCanon (Canon tier only) → changegate.Governing (the gate's resolution)
      session-start: manifest revision vs HEAD(+dirty) · Accepted Canon count
                     · governing Canon for `git diff --name-only HEAD` → trim whole entries to briefing_max_chars
      pre-edit:      governing Canon for the target − artifacts cited this session
                     → .pyra/intelligence/hooks/<session>.json (atomic; pruned after 7 days)
      hookctx.Render(host) → hookSpecificOutput.additionalContext JSON | plain text
  → exit 0 always; any error, timeout, or panic → no output (PYRA_HOOK_DEBUG=1 → stderr)
```

Hooks never emit a permission decision or a modified tool input, and they never write Canon.

MCP intelligence results pass through `budget.go` after `intelligence.CallTool`. A result within `--max-result-chars` (converted to the offline token estimator's tokens at the result's own characters-per-token ratio) is returned unchanged. Otherwise `Shed` drops tail entries of each `ShedOrder` list by binary search, keeps at least one item, and then elides the longest string fields. It records `{class, count, retry}` in `_meta.omitted`. `retry` is the original arguments plus `offset` and `limit`, sized by the measured per-entry cost so that the retried page fits. `CallTool` honours `offset` by asking the backend for `offset+limit` and windowing `items` and the spec's `data` lists. The server registers every tool, and then `toolsurface.go` deletes the profile-filterable tools that the resolved profile, plus `add` and minus `remove`, does not enable.

### Performance, plans, and triage (`internal/perf` → `internal/codehealth` → `internal/refactor`)

```
codeintel.Parse (per file) ─ LoopScan(profile loops, loop_callbacks) ─ per-iteration nodes
   ├─ direct: callee → sinks_constants (io | query | regex_compile) · string += · await
   └─ chain:  loop call → calls edge (≥ 0.50) → Chain ≤ 3 hops → symbol containing a sink
        → classify (actionable | expected | investigate · grows_with_data | bounded | unknown)
codehealth.Analyze
   detectors (+ performance) → Triage hook (fingerprint; false_positive / resolved → unscored)
   → ScoreFile (performance markers deduct only from performance) → topMarker(non-performance)
   → listing (expected hidden unless --all; triaged hidden unless --include-triaged)
refactor.Plans(report, graph, git)
   Extract Class · Extract Helper · Split File · Break Cycle · Move Method
   → blast radius, effort, benefit, rank = benefit × (1 + PageRank) / effort, stable ID
generate_refactoring_code{plan_id} → Patch / DeletePatch → patchcheck.UnifiedDiff → git apply --check (temporary index)
pyra health triage / set_finding_status (opt-in) → .pyra/intelligence/triage.json
pyra gate  ── never reads any of this
```

### Edge resolution (`internal/codegraph` pass 3)

```
codeintel.Facts (per file)
  entries ──────────────▶ pass 1 nodes + name index ─▶ pass 2 Out (every name match; unchanged)
  sites, imports,                                                   │
  types, owners ──▶ ImportResolver (manifests read once) ─┐         ▼
                                                          └─▶ pass 3: per reference site, first
                                                              strategy that selects a candidate:
                                                              local_scope → import_resolved →
                                                              receiver_typed → same_file →
                                                              same_package → name_unique
                                                              unselected candidates → name_ambiguous
                                                              strongest origin per target wins
                                                                    │
                           SymbolNode.Edges (one per Out target, then imports edges to
                           Graph.External "external:<ecosystem>:<package>")
```

- **Kinds.** `calls`, `references`, `imports`, `extends`, `implements`, `type_use`, from the tags
  capture (`@reference.call`, `@reference.class`, `@reference.extends`, …).
- **Origins and confidence** are fixed in `edge_constants.go`: `local_scope` 0.95,
  `import_resolved` 0.90, `receiver_typed` 0.85, `same_file` 0.75, `same_package` 0.65,
  `name_unique` 0.55, `name_ambiguous` 0.30. A candidate matches only within the reference's
  language family, and a bare call in a language without implicit receivers never selects a
  method. A receiver whose type is external (for example `testing.T`), or a name bound to an
  external import or shadowed by a local, selects nothing, so its matches stay `name_ambiguous`.
- **External nodes** key unresolvable imports by normalized package (npm scope/name, Go module
  path, Python top-level package, JVM package, Rust crate, C/C++ header). They live in
  `Graph.External`, outside `Symbols`, so centrality, communities, cycles, and reachability
  never see them.
- **Default floor.** `DefaultMinConfidence` (0.50) excludes `name_ambiguous`. `intelengine` blast
  radius, dependency paths, and flows use it unless a `min_confidence` is supplied, and report
  `confidence_floor` / `external` terminations. Dead code and the whole-graph analyses keep
  iterating `Out`, so any edge counts as a use and their output is unchanged.
- **Fallback.** A file whose facts or resolution fail (a recovered panic) is stamped by candidate
  count alone (`name_unique`/`name_ambiguous`) and recorded in `Graph.Diagnostics`.
- **Snapshots.** Schema 2 persists `kind`, `origin`, and `confidence` on every snapshot edge.
  Schema-1 snapshots are still read; their edges count as `name_unique` and tool results report
  `evidence_basis: legacy_snapshot`.
- `changerisk` keeps its private name-based graph, so `pyra gate --risk` is unaffected.
  `--analyzer-facts` (`changerisk/facts.go`) merges an external analyzer's symbols and edges into
  that graph by name, after strict validation. Their origin and clamped confidence do not reach
  it.
- `changerisk/replay.go` runs `Assess` on each commit of an outcomes file, with
  `Options.CoChangeFrom` set to the commit's parent so that later history does not count, and
  tabulates each directive code against the outcomes (`pyra risk replay`).
- `changerisk/selftest.go` judges a fixture's fired codes against its `expect.json`;
  `internal/cli/risk_selftest.go` unpacks the fixture's bundle with `git bundle unbundle` (hardened
  git refuses the file transport that cloning a bundle needs), applies the patch with
  `git apply --index`, and assesses the staged change (`pyra risk selftest`).

### Code intelligence (parse on demand)

```
outline/symbols/source/callers/map/definition/check
  → registry.ForFile: detect language, load embedded grammar + tags/locals/imports queries
  → engine.Extract: parse once (tree-sitter), run tags query → []Symbol (each with a symbol-id)
  → op-specific shaping (detail tiers, structural+textual callers, innermost-enclosing refs, …)
  → JSON (CLI --json / MCP), symbol-ids stable across calls
```

No index and no cache beyond compiled queries: every call parses the file(s) it needs, so
identical repository state yields identical results.

### Grounding: how Canon maps to code

The bridge is the **symbol-id**. A Canon artifact names the code it governs by mentioning a
symbol-id in its prose — the same literal-reference model used for `OKF-…` relationships
between artifacts (no fuzzy matching). The `internal/mcp` grounding tools (and
`pyra ground`) traverse it both ways, bridging `store.Store` and `codeintel.Ops`:

```mermaid
flowchart LR
    A["Canon artifact OKF-…<br/>body cites go:pkg/f.go#Fn@42"] -->|code_for_artifact| B[codeintel.Source per symbol-id]
    B --> C["resolved source<br/>+ unresolved[] (renamed/moved/deleted)"]
    D["symbol-id or file path"] -->|artifacts_for_symbol| E["store.Discover → Canon hits<br/>that reference it"]
```

Both tools are **read-only** and never write Canon. An unresolvable reference is reported as
unresolved rather than matched to the wrong symbol, so the authority↔implementation link is
honest: a reviewer can see when an artifact's cited code has drifted out from under it.

---

## The Canon model in detail

- **Artifact types** (inferred from `##` sections, never declared in the body):
  Requirement, Decision, Design, Roadmap, Prompt. Each `ArtifactSpec` declares required,
  recommended, and optional sections, section synonyms, constrained metadata enums
  (e.g. a Decision's `status` *and* `category`), and the lifecycle states that mark an
  artifact retired.
- **Identity**: an opaque `<repo-key>-<12 Crockford base32>` ID, minted once at creation
  and never re-derived on read. References resolve against an alias index (canonical ID
  plus legacy aliases such as `## ID`, a filename prefix like `adr-002`, or the filename stem), so
  human-readable cross-references keep resolving.
- **Validation** (type-conditional): exactly one `# ` title; required sections present;
  well-formed `[REQ-NNN]` IDs (missing / malformed / empty / duplicate); constrained
  metadata enums; and requirement-quality standards: **BCP-14/RFC 8174** keyword casing
  (error), **ISO/IEC/IEEE 29148** singular-requirement (warning), **EARS** conformance
  and `If`/`then` clause (warning), ambiguous verbs (warning). Roadmaps add horizon and
  advancement-link checks. External `## Related Tickets` entries are format-linted against
  the configured provider, never network-resolved.
- **Relationships**: typed edges declared as `## Related <Type>` / `## Supersedes`.
  Integrity checks (stable codes, rac-core parity):
  `relationship-target-not-found`, `relationship-target-ambiguous`,
  `relationship-self-reference`, `relationship-edge-unsupported`,
  `relationship-target-type-mismatch`, `relationship-target-superseded`,
  `relationship-cycle`, `duplicate-artifact-identifier`. Plus display/traversal/portfolio
  views: outgoing/incoming references, a bounded multi-hop `Neighborhood`, and a coverage
  / orphan / broken `Summarize`.
- **Recency** is derived from Git history, never stored in frontmatter; a missing repo
  degrades to filesystem mtime with a single advisory.

---

## Conformance to rac-core

Semantic drift between the Go port and rac-core's Python is the primary risk, so the
behavior is pinned against rac-core's **real, dogfooded corpus**:

- `internal/canon/testdata/conformance/` holds verbatim rac-core artifacts; tests assert
  the engine's type inference, structural validity, and opaque-ID acceptance match.
- The issue codes and severities (validation + relationships) are ported verbatim, so the
  SARIF rule IDs line up with rac-core's.

When interoperating, the two tools meet at the Open Knowledge Format: rac-core can
`export --okf`, and Pyra speaks OKF natively.

---

## Testing strategy

- **Unit tests** per Canon package (classification boundaries, identity format, frontmatter
  bomb guards, each validation rule on/off, every relationship integrity rule, the
  traversal/summary views).
- **Architecture test**: fails the build if `internal/canon/...` ever imports the
  summarizer, `net/http`, or the Foundation Models bridge (Requirement: AI-free authority).
- **Conformance tests** against real rac-core fixtures (anti-drift).
- **Determinism test**: the gate produces byte-identical output across runs on identical
  repo state (no time/RNG dependence).
- **Backward-compatibility**: pure-Reference stores impose no gate and behave as legacy.
- **Retrieval tests**: authority-first ranking, verbatim `[REQ-NNN]` fidelity under
  compression, superseded→successor resolution, overflow → follow-up.
- **Code-intelligence tests**: per-language extraction/parity for every supported grammar,
  symbol-id round-trip and the two-parser edge cases, the seven operations, `.gitignore`
  (root + nested) and root-confinement, and grounding in both directions (including the
  `unresolved` path). Run under `-race`.
- **Code-intelligence boundary test**: fails the build if `internal/canon/...` ever depends
  on `internal/codeintel`, `internal/changegate`, `internal/changerisk`, `internal/gitint`,
  `internal/codegraph`, `internal/codehealth`, `internal/deadcode`, `internal/perf`, `internal/refactor`,
  `internal/triage`, `internal/patchcheck`, or the tree-sitter runtime, keeping the gate
  untouched by any of these features. The Makefile's `build-all` (with `CGO_ENABLED=0`) is the executable proof
  that the binary stays cgo-free and cross-compilable.
- **Performance, plan, and triage tests**:
  - Seeded direct-sink fixtures for every marker in every default language.
  - Chains of one, two, and three hops, and a four-hop negative case.
  - Actionability and magnitude tables.
  - Files without sinks score 10.0 on performance, and a pre-slice golden pins defect and maintainability scores and the REQ-902 label.
  - Each plan type, the SCC bound, and rank order with stable IDs.
  - Diffs pass `git apply --check` and leave a checksummed tree unchanged.
  - Every triage status, corrupt-file handling, the Canon-root refusal, and opt-in MCP registration.
  - Gate goldens are byte-identical with a triage file present.
  - CLI/MCP plan equivalence.
- **Code-graph tests**: build (node/containment/reference edges incl. name-collision
  edge-to-all, file-edge aggregation, unresolved→no-edge, node-cap truncation, per-language
  exported detection); PageRank (hub outranks leaf, dangling handling, determinism);
  label-propagation communities (two clusters split, reproducible); Tarjan cycles (mutual +
  self-loop reported, acyclic ignored); reachability (exported/main roots, no-entry-points →
  all unreachable); a build-and-analyze-twice + root-order-independence determinism test; and
  CLI/MCP equivalence.
- **Change-risk tests**: model parity (golden table, ±0.05) and determinism; feature extraction 
- (numstat, entropy edge cases, author experience);
  repo-relative ranking (mid-rank percentile with ties, tercile boundaries, unavailable under
  the minimum baseline); the `gitint` substrate (churn, co-change, author counts, non-git
  degrade); the four directives (convention-map missing-tests incl. Rust in-file, co-change
  minus import edges, dependents, governance reuse); and the merged gate result / exit code /
  JSON / SARIF with policy escalation.
- **Change-aware gate tests**: change sourcing (staged / `--since` / explicit / non-git →
  clear error / nested-store path normalization); governance matching (cite-by-path,
  cite-by-symbol-id, path-boundary non-matches, superseded→successor, dead-authority skip);
  drift (unresolved cited symbol reported, never mis-matched; nil-ops and deleted-file
  paths); policy classification and single merged exit code (advisory default, blocking via
  enforcement, corpus-blocking + change-advisory); JSON/SARIF field and location stability;
  determinism across runs; and a backward-compat golden proving the no-flags gate equals the
  corpus gate byte-for-byte.

---

## Spec

The full requirements, design, and task breakdown live under the spec directories.
