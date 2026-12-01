---
schema_version: 1
id: OKF-7A7VSFGH6Q3B
type: design
---

# Design Document — Intelligence engine parity

## Context

This design implements the draft `specs/intel-engine-parity/requirements.md`, Requirements 1–7. It is slice 1 of the depth-parity programme and builds on the approved repository-intelligence integration requirement OKF-1S8PK4X03JRA and design OKF-GFG265NFXCGS.

Governing Canon:

- OKF-1S8PK4X03JRA REQ-101–REQ-110 (authority isolation), REQ-603/REQ-604/REQ-606 (path, flows, blast radius), REQ-702/REQ-704 (risk signals), REQ-1105 (freshness metadata), and REQ-1404/REQ-1405 (honest ledger).
- OKF-3YZWFZ1FF1C3 REQ-205, REQ-403, and REQ-504 (change-risk degradation and gate stability).
- OKF-SGZ2E6T4HZZM (the code graph that the traversals now use).

## User Need

Agents already call `get_change_risk`, `get_risk`, and `get_blast_radius` because the ledger says they are implemented. Today those tools return size-ranked or name-matched output that looks authoritative. Agents need the same analysis the CLI gives, with parameters they can discover and a freshness signal on every result. Maintainers need a ledger whose `implemented` status is backed by a test.

## Design

### Overview

A new package, `internal/intelengine`, adapts the existing engines (`changerisk`, `gitint`, `codegraph`, `codehealth`) to an `Analyzer` interface defined in `internal/intelligence`. The CLI, MCP, and HTTP construction sites inject it. `Repository.Query` dispatches the risk, change-risk, blast-radius, dependency-path, and execution-flow modes to the analyzer and deletes the placeholder code.

The MCP face replaces its generic `text`/`query` registration loop with a typed tool-spec table and wraps every intelligence result in a `_meta` envelope. The parity manifest gains a `partial` status and fixture enforcement.

### Architecture

```mermaid
flowchart LR
  CLI["CLI"] --> Repo
  MCP["internal/mcp + internal/httpapi /mcp\n(register intelligence.ToolSpecs)"] --> Tools
  Tools["internal/intelligence/tools.go\nToolSpec table + CallTool {result, _meta}"] --> Repo
  HTTP["internal/httpapi /v1"] --> Repo
  Repo["internal/intelligence\nRepository.Query"] -- "Analyzer interface" --> IE["internal/intelengine"]
  IE --> CR["internal/changerisk.Assess + test-convention map"]
  IE --> GI["internal/gitint.History"]
  IE --> CG["internal/codegraph.Graph + PageRank"]
  Gate["pyra gate --risk"] --> CR
```

`internal/intelligence` does not import the engines. It depends only on the interface, so there is no import cycle, and snapshot-only tests can run without git. The gate keeps calling `changerisk.Assess` directly and does not go through `intelengine`, so gate output cannot change (REQ-703).

### Components and Interfaces

**`internal/intelligence` (analyzer seam, REQ-101–REQ-306, REQ-405, REQ-406)**

```go
// An Analyzer is bound to one repository root when it is constructed.
type Analyzer interface {
    ChangeRisk(ctx context.Context, sel ChangeSelector) (json.RawMessage, error)
    TargetRisk(ctx context.Context, targets []string) ([]TargetRisk, error)
    BlastRadius(ctx context.Context, req BlastRequest) (BlastResult, error)
    DependencyPath(ctx context.Context, from, to string) (PathResult, error)
    ExecutionFlows(ctx context.Context, entries []string, depth int) (FlowsResult, error)
}

type ChangeSelector struct{ Mode, Ref, Base, Head string } // Mode: staged|commit|range; "" = staged
type TargetRisk struct {
    Target           string      `json:"target"`
    Resolved         bool        `json:"resolved"`
    UnresolvedReason string      `json:"unresolved_reason,omitempty"`
    Files            int         `json:"files,omitempty"`
    Signals          *RiskSignal `json:"signals,omitempty"` // nil when unresolved (REQ-205)
}
type RiskSignal struct {
    Hotspot    float64   `json:"hotspot"`
    Owner      string    `json:"owner"`
    OwnerShare float64   `json:"owner_share"`
    BusFactor  int       `json:"bus_factor"`
    Dependents int       `json:"dependents"`
    CoChange   []Partner `json:"co_change"`
    PriorFixes int       `json:"prior_fixes"`
    TestGap    string    `json:"test_gap"` // tested|untested|unknown
}
type BlastRequest struct{ Target string; Depth int }
type Hop struct {
    ID      string   `json:"id"`
    File    string   `json:"file"`
    Hops    int      `json:"hops"`
    MinConf *float64 `json:"min_confidence,omitempty"` // present only once edges carry confidence (REQ-303)
}
type Termination string // reached_target|leaf|depth_limit|confidence_floor|external|cycle
```

- `Repository` gains `WithAnalyzer(Analyzer)`. The analyzer-backed modes are dispatched before the snapshot is read, so they need no index. If no analyzer is injected, they return `NewError("unavailable", ...)` naming `analyzer` (REQ-405). The block at `repository.go:353-357` and the name-match BFS for blast radius, paths, and flows are deleted (REQ-406).
- `QueryResult` gains an optional `data` field that carries the structured engine result. `Items` keeps a projection of it, so existing consumers (knowledge pages, `intel impacted-tests`) keep working. `QueryRequest` gains an optional `selector` and `from`/`to`.
- `get_change_risk` returns `changerisk.Report` marshalled exactly as `pyra risk --json` marshals it. Both paths use one shared `changerisk.MarshalReport` helper, so they cannot diverge (REQ-101). A missing selector maps to `ChangeStaged` (REQ-102). The history-unavailable degradation is inherited unchanged (REQ-103).

**`internal/intelengine` (new)**

- `ChangeRisk` validates every selector component before any `git` call. Selectors now arrive from MCP and HTTP callers, so a value that starts with `-`, contains whitespace or control characters, or packs a range into one field is rejected. This blocks git option injection such as `--output=<file>`.
- `TargetRisk` resolves each target against the working tree:
  - Absolute targets are resolved through symlinks before they are compared with the canonical root.
  - A file target reads `gitint.History.File` (hotspot, prior fixes, owner, bus factor), `CoChangePartners`, and the number of distinct outside-file symbols with edges into the file's symbols in `codegraph.Graph.In`. `TestGap` uses the `changerisk` test-convention map (`changerisk.TestGap`), the same map the `missing_tests` directive uses (REQ-201).
  - A directory target averages the hotspot, sums dependents and prior fixes, takes the minimum bus factor and the union of partners (top 10), and reports `Files` (REQ-202).
  - Output follows request order (REQ-203).
  - A target that matches no indexed file gets `Resolved:false`, a reason (`not_indexed`, `outside_root`, or `no_files_under_directory`), and `Signals:nil` (REQ-204, REQ-205).
- `BlastRadius` runs a breadth-first search over `codegraph.Graph.In` with depth clamped to [1, 4], default 2, sorted by (hops, id) (REQ-301, REQ-302). `MinConf` stays nil until graph-edge-resolution adds `Edges`. After that, it is populated with no change to the interface (REQ-303).
- `DependencyPath` runs a breadth-first search over forward edges. If no path exists, it returns the nearest common dependency by minimum summed hops, with a deterministic tie-break (REQ-304).
- `ExecutionFlows` works as follows:
  - Entry points come from `codegraph` entry-point detection, or from supplied IDs or names.
  - From each entry it follows the most central (PageRank) callee not yet on the path, up to the depth limit (default 6, maximum 12). It ranks flows by the summed PageRank of their members and caps the result at 20 flows (REQ-305).
  - Every path and flow carries a `Termination` value (REQ-306). `confidence_floor` and `external` stay unused until slice 2, but are declared now so the schema does not change later.
- The graph, PageRank, and history are cached in memory per repository state: HEAD plus a working-tree status digest that excludes `.pyra`. The cache is rebuilt when that state changes, so repeated MCP calls stay cheap.

**`internal/intelligence/tools.go` (REQ-401–REQ-404)**

The tool specs and the `_meta` envelope live in `internal/intelligence` rather than `internal/mcp`, so the stdio MCP server (`internal/mcp`) and the HTTP MCP transport (`internal/httpapi` `/mcp`) register and parse the same definitions.

- `ToolSpec{Name, Mode, Description, Basis, Primary string; Params []ToolParam}` has one entry for each of the 14 intelligence tools. For example:
  - `get_change_risk{mode, ref, base, head}`
  - `get_risk{targets[]}`
  - `get_blast_radius{target, depth}`
  - `get_dependency_path{from, to}`
  - `get_execution_flows{entries[], depth}`
  - the search and answer tools `{query, limit}`

  `text` and `query` are declared on every tool as aliases for the primary argument (REQ-402). `ToolSpec.Request` maps typed arguments to a `QueryRequest`.
- `ToolMeta` and `ToolEnvelope` define the envelope, and `CallTool` builds it:

  ```go
  type Meta struct {
      IndexedRevision  string   `json:"indexed_revision"`
      LiveHead         string   `json:"live_head"`
      Stale            bool     `json:"stale"`
      IndexAgeSeconds  int64    `json:"index_age_seconds"`
      TimingMS         int64    `json:"timing_ms"`
      EvidenceBasis    string   `json:"evidence_basis"` // snapshot|live_git|live_graph|mixed
      IgnoredArguments []string `json:"ignored_arguments,omitempty"`
  }
  ```

  Every intelligence tool result is `{"result": ..., "_meta": ToolMeta}` on both MCP transports (REQ-403). `LiveHead` comes from one `git rev-parse HEAD` per call, and is `""` outside git with `Stale:false`. `Stale` mirrors the repository status, whose working-tree digest excludes Pyra's own `.pyra` directory, so publishing a snapshot never makes it stale.
- Undeclared argument keys are collected in sorted order into `IgnoredArguments`, and the call proceeds (REQ-404).

**`internal/intelligence` parity ledger (REQ-501–REQ-506)**

- Adds `ParityStatusPartial = "partial"`. `validateEntries` requires `Notes` for partial entries (REQ-502).
- Each `implemented` entry registers its contract test in the ledger as `contract_test: "<package dir>.<TestName>"`, and validation rejects an implemented entry without one. `TestParityFixtures` (under `go test`) parses the named package's test files. It fails when the test function does not exist, or when an entry names a route smoke test instead of a behavioral contract (REQ-503, REQ-504). An in-process `RegisterFixture` was rejected because each Go package's tests run in a separate binary. Production loading does not check fixtures, so the binary does not depend on test code.
- Adds entries for the post-v0.47 capabilities, and extends `expectedCLI`/`expectedMCP` (REQ-505). The manifest `schema_version` becomes 2.
- Re-audits all 58 existing entries. Placeholder-backed routes are marked `partial` with notes. The five rewired tools become `implemented` with fixtures (REQ-501, REQ-506).

**Documentation (REQ-601–REQ-609)**

- A `Makefile` target, `parity-docs`, runs `go run ./cmd/paritydocs > docs/capability-inventory.md`, generating the inventory from `RenderParityMarkdown()` on demand (REQ-601). The file is not committed (`docs/` is ignored), so no test compares a committed copy; REQ-602 was withdrawn.
- `internal/cli/docs_flags_test.go` parses fenced `bash` blocks in README.md. For each `pyra <cmd...> --flag`, it resolves the Cobra command from the root command and asserts the flag exists (REQ-604).
- `managedInstructions` in `internal/agents/agents.go` gains one sentence on `_meta.stale`, and its golden tests are updated (REQ-606).
- Release notes: `internal/lifecycle/release-notes/<version>.txt` (REQ-608).
- A clean-room record entry (REQ-609).

### Data Models

| Model | Change |
|---|---|
| `parity_manifest.json` | `schema_version` 2; `status` ∈ {pending, partial, implemented, blocked}; `notes` required for `partial`; `contract_test` required for `implemented`; new post-v0.47 entries |
| MCP intelligence result | `{result, _meta}` envelope (MCP only; see Rationale) |
| HTTP `/v1/query` result | unchanged `QueryResult`, plus an optional `data` field for analyzer-backed modes |
| `docs/capability-inventory.md` | new committed, generated file |

### Error Handling

- **No analyzer is injected, the repository has no git, or the graph build fails.** The call returns a typed `unavailable` error that names the input. It never returns placeholder numbers.
- **An individual target fails to resolve.** It is reported per target as `unresolved`. The other targets still return.
- **The engine returns an error.** It propagates as a typed `internal` error with the engine name. The `_meta` block is still returned on success paths only.
- **`git rev-parse` fails when computing `_meta`.** `LiveHead` is `""` and `Stale` is `false`, and `EvidenceBasis` says `snapshot`.

### Testing Strategy

- **Contract fixtures.** A deterministic git fixture repository is built by `engineFixture` in `internal/cli/intel_engine_contract_test.go`, with staged, commit, and range changes. It asserts:
  - `get_change_risk` equals `pyra risk --json`.
  - `get_risk` returns resolved and unresolved targets and directory aggregation.
  - `get_blast_radius` depth clamps and hop ordering.
  - `get_dependency_path` returns a direct path and a nearest-common fallback.
  - `get_execution_flows` reports its termination reasons.

  Each implemented CLI entry has its own behavioral contract in `internal/cli/cli_contracts_test.go`.
- **Selector safety.** A test sends option-shaped and multi-revision selectors, asserts they are rejected, and checks that git writes no file.
- **MCP.** Tests cover `tools/list` schemas for every intelligence tool, `text`/`query` aliases, `_meta` presence and fields, and `ignored_arguments`.
- **Ledger.** `TestParityFixtures`, a partial-entry notes test, and the expected-inventory test.
- **Invariants.**
  - Gate and `gate --risk` golden JSON and SARIF, captured before this slice, are byte-compared.
  - Each operation runs twice and the output is diffed, excluding the timing fields.
  - A failing `http.DefaultTransport` proves there is no network access.
  - The boundary test covers `internal/intelengine`.
- **Docs.** `TestReadmeFlagsExist` and the managed-instruction golden test.

## Constraints

- No file under `internal/canon/` changes. Gate output is frozen (REQ-701, REQ-703).
- The deterministic analyses make no network or LLM calls (REQ-705).
- Clean-room authorship only (REQ-706).
- `internal/intelligence` imports no engine package directly.

## Rationale

- **An injected interface, not direct imports.** This avoids a `intelligence → changerisk → store` cycle risk, keeps snapshot tests fast, and makes "no engine" an explicit error rather than a silent placeholder.
- **A shared marshaller for change risk.** This makes REQ-101 hold by construction rather than by test alone.
- **The `_meta` envelope now, budgeting later.** Freshness is the correctness issue. Shedding is an efficiency issue and belongs to agent-context-surface.
- **An envelope-shape change on MCP only.** MCP intelligence results were undocumented, ad-hoc JSON consumed by agents, so wrapping them now is cheap. The TypeScript client and the VS Code extension use HTTP `/v1/`, which keeps its shape apart from the additive `data` field.
- **One tool-spec table in `internal/intelligence`.** The stdio and HTTP MCP transports then cannot drift apart in parameters or envelope.

## Alternatives

- **Keep the placeholders and mark them `partial`.** Rejected. The tools would still return misleading numbers.
- **Put `_meta` in MCP's protocol-level `_meta` field only.** Rejected. Several hosts drop protocol metadata before the model sees it, so it goes in the result body.
- **Check fixtures at runtime.** Rejected. It would couple the binary to test assets.

## Accessibility

CLI text output is unchanged and remains the default. New JSON fields use descriptive words (`unresolved`, `depth_limit`) rather than codes.

## Style Guidance

Follow the existing package conventions: typed errors via `intelligence.NewError`, sorted iteration with stable tie-breaks, and table-driven tests.

## Open Questions

1. Should `get_risk` directory aggregation use the median instead of the mean for the hotspot score?
2. Should the TypeScript client expose `_meta` as a typed field in this slice, or pass it through untyped?

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-3YZWFZ1FF1C3
- OKF-SGZ2E6T4HZZM

