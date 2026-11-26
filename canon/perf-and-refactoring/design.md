---
schema_version: 1
id: OKF-WGGF57APVVJ0
type: design
---

# Design Document — Performance detection, refactoring plans, and triage

## Context

This design implements the draft `specs/perf-and-refactoring/requirements.md`, Requirements 1–6. It is slice 5 of the Repowise depth-parity programme.

It delivers the performance follow-up deferred by the code-health requirement OKF-9YDTJPJ59W6X and design OKF-B0RBDAA3VGDC. It refines REQ-902 under C1, and realizes OKF-1S8PK4X03JRA REQ-608 and REQ-705. It consumes the confidence-stamped graph from graph-edge-resolution and the opt-in tool mechanism from agent-context-surface.

## User Need

Developers need the performance dimension to reflect real repeated I/O and queries, a concrete plan that says what to move and why it matters most, and a way to silence findings they have judged wrong. None of this can weaken the gate.

## Design

### Overview

There are three new packages and two small helpers:

- **`internal/perf`** finds loops and sinks in the AST and follows call chains through the code graph. It depends only on `codeintel` and `codegraph`. Code health adapts its findings onto the performance dimension; the adapter is `codehealth/performance.go`, and this direction avoids an import cycle.
- **`internal/refactor`** turns existing health signals into ranked plans: LCOM4 components, clone occurrences, identical functions, intra-file communities, strongly connected components, and cross-type references. It produces verified patches for mechanical plans.
- **`internal/triage`** persists finding dispositions and feeds them to code health through a hook.
- **`internal/patchcheck`** builds unified diffs and verifies them with `git apply --check`.
- **`internal/healthsession`** builds the one analysis (inputs, triage hook, refactoring inputs) that `pyra health` and the MCP health tools share, so both faces return the same findings and plans.

`codehealth` registers the perf detectors. The CLI and MCP faces expose plans, patches, and triage.

### Architecture

```mermaid
flowchart LR
  CI["codeintel AST + metrics"] --> PF["internal/perf\nLoopScan · sinks_constants · Chains"]
  CG["codegraph Edges\n(min confidence)"] --> PF
  PF -->|performance findings| CH["codehealth.Analyze\n(performance dimension)"]
  CH --> RF["internal/refactor\nplans · rank · patches"]
  CG --> RF
  GI["gitint co-change"] --> RF
  CH --> TR["internal/triage.Apply"]
  RF --> TR
  TR --> Out["pyra health · --refactoring-targets · triage\nget_health{include:[plans]} · generate_refactoring_code · set_finding_status (opt-in)"]
  Gate["pyra gate"] -. "never reads" .-> TR
```

### Components and Interfaces

**`internal/perf` (new)**

```go
type Sink struct{ Class, Kind, Library string; Batchable bool } // class: io|query|regex_compile; kind: fs|network|subprocess|query|regex
type Finding struct {
    Marker        string   // io_in_loop|query_in_loop|regex_compile_in_loop|string_concat_in_loop|sequential_await_in_loop
    File, Function, Callee, SinkCallee string
    Line, LoopLine int
    Chain         []string // symbol IDs from loop call to sink; empty for direct
    Actionability string   // actionable|expected|investigate
    Magnitude     string   // grows_with_data|bounded|unknown
    Remediation   string   // always starts with "advisory:"
}
func LoopScan(pf *codeintel.ParsedFile) []Loop
func New(ops *codeintel.Ops, g *codegraph.Graph) *Analyzer // g nil disables chains
func (a *Analyzer) Prepare(files []string)                 // sink-containing symbols, once per analysis
func (a *Analyzer) File(rel string) []Finding
func Chain(g *codegraph.Graph, from string, maxHops int, minConf float64, isSink func(string) bool) []string // shortest, ties lexical
```

- **Loop nodes** are declared per language in `profile.json` under two new keys (read through the new `ParsedFile.Profile()`):
  - `loops` lists `for`, `while`, `for…of`/`for…in`, `do`, and the Python comprehensions.
  - `loop_callbacks` lists callback methods such as `forEach`, `map`, and `for_each` whose function-literal argument runs per element.

  `LoopScan` collects the nodes each loop runs per iteration: calls, constructions, awaits, and `+=` assignments. It stops at nested loops, which report their own findings, and at nested function literals (REQ-101–REQ-105). Callees are normalized: whitespace is removed, argument lists become `()`, and constructions become `new T`. For example, Kotlin `File(x).readText()` becomes `File().readText`.
- **`sinks_constants.go`** holds one table per default language (C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, TypeScript) that maps call shapes to a `Sink`. Every entry cites the library documentation it came from:
  - **io:**
    - Go: `os.ReadFile`, `http.Get`, `exec.Command`.
    - Python: `open()`, `requests.*`, `subprocess.*`.
    - JavaScript/TypeScript: `fs.*Sync`, `fetch`.
    - Java/Kotlin: `Files.read*`, `ProcessBuilder`, and `readText` on Kotlin `File`.
    - Rust: `std::fs::*`, `std::process::Command`, `reqwest::*`.
    - C/C++: `fopen`/`fread`, `system`, `popen`, and `std::ifstream`.
  - **query:**
    - Go: `database/sql` `Query*`/`Exec*`, gorm, sqlx.
    - Python: SQLAlchemy `session.execute`/`query`, Django `.objects.*`.
    - Java/Kotlin: JDBC `execute*`, JPA `find`/`createQuery`, Kotlin Exposed.
    - JavaScript/TypeScript: Prisma, TypeORM, Knex, pg.
    - Rust: sqlx and diesel.
    - C/C++: `sqlite3_exec`/`sqlite3_step`.
  - **regex_compile:** `regexp.MustCompile`, `re.compile`, `new RegExp`, `Pattern.compile`, Kotlin `Regex(...)`, Rust `Regex::new`, and C++ `std::regex` construction.
  - **string_concat:** `+=` on a string accumulator in Go, Java, Kotlin, Python, and JavaScript/TypeScript. The accumulator counts as a string when the right side is a string literal, or when the enclosing function declares or initializes the target as a string.
  - **await:** `await` expressions inside sequential loops in JavaScript/TypeScript and Python, and `.await` in Rust.
- **Rule matching.** Receiver-based query rules match receiver names such as `db`, `tx`, `cursor`, `session`, `stmt`, and `repository`, because receiver types are not resolved. Python's `re.compile` counts as compilation; `re.match` and similar calls use the module cache and are not flagged.
- **`Chain`** runs a forward BFS over `calls` edges whose confidence is at or above `DefaultMinConfidence`, bounded to 3 hops, and returns the shortest path. `Prepare` precomputes the repository functions that directly contain an I/O, query, or regex-compile sink.
  - The first hop is resolved through the enclosing function's graph symbol: its outgoing `calls` edges whose target name equals the callee's last identifier. A function node maps to its graph symbol by the name line within its header.
  - Without a graph, only direct findings are reported (REQ-106).
- **Classification.**
  - **Actionability** (REQ-107, REQ-109), checked in this order:
    - `expected` when the loop header iterates chunks, batches, or pages (as a whole identifier segment, so `homepage` does not count), a constant-step range or slice, or `step_by`.
    - `expected` for fs or subprocess sinks, which have no batch form.
    - `actionable` for batchable sinks: network, query, regex compile, string accumulation, and sequential await.
    - `investigate` otherwise.
  - **Magnitude** (REQ-108): `bounded` for literal ranges and constant collections, `grows_with_data` when iterating a parameter, a `self`/`this` field, a receiver field, or a query result, and `unknown` otherwise.
  - The remediation text always starts with `advisory:` (REQ-111).
- **`codehealth` integration.**
  - The five markers are performance-only in `dimensions`, under the category `performance` with a cap of 2.0, below the maintainability structural cap until weights are calibrated. The defect and maintainability tables are untouched (REQ-112).
  - Severity is `high` for actionable findings that grow with data, `medium` for actionable findings or findings that grow with data, and `low` otherwise. `expected` findings carry a zero deduction.
  - `topMarker` runs over non-performance findings, so the REQ-902 label is byte-identical (REQ-206). A golden captured before any change pins it.
  - The default listing drops `expected` findings and reports `expected_hidden: N`, and `--all` shows them (REQ-110).
  - The text and MCP listings also show files that lost points only on performance.

**`internal/refactor` (new)**

```go
type Step  struct{ Action string; Symbols, Fields []string; Spans []Span; Edges [][2]string }
type Blast struct{ ExternalCallers []string; CoChange []string }
type Plan struct {
    ID             string  `json:"id"` // sha256(type|file|sorted moved ids)[:12]
    Type           string  `json:"type"`
    File           string  `json:"file"`
    Steps          []Step  `json:"steps"`
    Blast          Blast   `json:"blast_radius"`
    EffortLines    int     `json:"effort_lines"`
    Benefit        float64 `json:"benefit"`
    Rank           float64 `json:"rank"`
    PatchAvailable bool    `json:"patch_available"`
    PatchReason    string  `json:"patch_reason,omitempty"`
    CutSearch      string  `json:"cut_search,omitempty"` // exact | skipped (Break Cycle)
    Summary        string  `json:"summary"`
    Resolves       []string `json:"resolves,omitempty"`
}
type Inputs struct{ Root string; Ops *codeintel.Ops; Graph *codegraph.Graph; History *gitint.History }
func Plans(rep codehealth.Report, in Inputs) []Plan
func Patch(in Inputs, p Plan) PatchResult                 // {plan_id, patch_available, reason, diff, steps}
func DeletePatch(in Inputs, symbolID string) PatchResult  // unused-symbol deletion
```

| Plan type | Source | Steps |
|---|---|---|
| Extract Class | LCOM4 connected components (≥ 2) of a `god_class`/`low_cohesion` class | methods and fields per component to move |
| Extract Helper | identical free functions in one file (patchable); clone pairs of ≥ 5 lines and ≥ 60 tokens from `codehealth.CloneOccurrences` (at most 16 pairs per file pair), grouped per file pair | spans to replace with one helper |
| Split File | deterministic label propagation over a `god_file`'s top-level symbols; ≥ 2 groups of ≥ 2 symbols | symbol groups per suggested new file |
| Break Cycle | cross-file SCC of ≤ 12 nodes over edges at or above the confidence floor; exact minimum-total-confidence cut (subset DP over vertex orders) | edges to cut |
| Move Method | a method whose edges to another type's members exceed its edges to its own type | method and target type |

- **Plan fields** (REQ-201–REQ-204):
  - **Blast radius** is the callers outside the file (from `In`, up to 50) plus up to 10 co-change partners.
  - **Effort** is the number of lines moved. For an SCC it is the number of cut edges; a skipped SCC uses its size.
  - **Benefit** is the deduction from the markers the plan resolves. Plans that resolve no roster marker (Move Method, Break Cycle, and same-file clones) get a nominal low deduction.
  - **Rank** is `Benefit × (1 + PageRank) / max(Effort, 1)`, using the highest PageRank among the plan's symbols, with ties broken by ID.
- **Plan types.**
  - Break Cycle skips same-file recursion. An SCC over 12 symbols reports `cut_search: skipped` and no cut.
  - Move Method needs graph symbols with an enclosing type, so it produces no plans for Go methods today.
- **The existing label.** `codehealth/report.go` `topMarker` is not modified. `Analyze` passes it only non-performance findings, and a golden test pins the refactoring label (REQ-206).
- **`Patch`** produces a diff only for mechanical edits (REQ-301–REQ-304):
  - **Identical free functions in one file.** Go methods (anything with a receiver) are never grouped, and sync and async functions are never grouped together. Each duplicate's body is rewritten to delegate to the first function. This is supported in Go, Python, JavaScript, and TypeScript, and only when every parameter is a plain named parameter. Generic and generator functions are not rewritten.
  - Deletions take the definition's doc comment (the comment block directly above it) with it.
  - **Unused-symbol deletion** (`DeletePatch`, with the guard in `patchcheck.DeletableFunction`, which the snapshot listing shares). It applies to a free (top-level) function with no incoming graph reference that is not an entry point. Methods, receivers, members, runtime protocol (dunder) methods, and decorated or exported definitions are refused with a reason, because runtimes, interfaces, overrides, and decorators call them without a visible reference.
  - `patchcheck.UnifiedDiff` builds a line-LCS diff with three lines of context. `patchcheck.Verify` writes it to a temporary file outside the repository and runs `git apply --check` with a temporary `GIT_INDEX_FILE`, so the working tree and index are never touched.
  - Any other case, or a failed verification, returns the steps with `patch_available:false` and a reason.
  - The existing snapshot deletion proposals are built from the working tree, matched to the definition at the symbol's line, and verified with git only for the returned page.
  - The MCP server rebuilds its health session whenever HEAD, the working-tree status, or the triage file changes (`healthsession.StateKey`: HEAD, `git status`, and each changed file's size and modification time), so plans and deletions are never checked against stale graph edges.

**`internal/triage` (new)**

```go
type Status string // false_positive|acknowledged|resolved
type Entry struct{ Status Status; Reason, Marker, File, FileSHA, RecordedAt string }
type Store struct{ root string; cfg config.Config } // .pyra/intelligence/triage.json
func Fingerprint(marker, file, symbol, snippet string) string // sha256 → 16 hex chars
func (s *Store) Load() (map[string]Entry, error)              // ErrCorrupt when unreadable
func (s *Store) Set(fp string, e Entry) error                 // atomic write
func Hook(root string, entries map[string]Entry) func(codehealth.Finding) (fp, status, reason string)
func Record(s *Store, root string, rep codehealth.Report, fp string, st Status, reason string, now time.Time) (Entry, error)
```

- **The hook.** Triage runs through the new `codehealth.Inputs.Triage` hook inside `Analyze`, before scoring, rather than as a post-filter. `triage` imports `codehealth`, not the reverse.
  - The snippet is the finding's whitespace-normalized source line. A finding without a line (`god_file`, `god_class`) uses no snippet, because its details carry counts that change with every edit.
  - `false_positive` findings are neither scored nor listed unless `IncludeTriaged` is set, in which case they are shown with their reason (REQ-402, REQ-403).
  - `acknowledged` findings are shown with a status field and still deduct (REQ-404; Open Question 2).
  - `resolved` findings are neither scored nor listed while the file's content hash is unchanged, and are reported as open when it changes (REQ-405).
  - Hidden counts are reported as `triaged_hidden`.
- **The store.**
  - `Record` finds the current finding by fingerprint and stores its file's content hash. It requires a reason.
  - `Set` refuses a corrupt file and any path under a Canon root (REQ-408).
  - A corrupt or unreadable file produces a warning, and triage is ignored for that run. The file is never modified or deleted (REQ-409).
- **The CLI.** `pyra health triage <fingerprint> --status … --reason …`, and `pyra health --include-triaged`.
- **MCP.**
  - `set_finding_status{fingerprint, status, reason}` is a legacy-handler tool listed as opt-in in the tool-surface catalog. It registers only when named in `mcp.tools.add`, even under `all`, and is annotated as neither read-only nor destructive (REQ-406).
  - `get_health` accepts `include` (`plans`, `expected`, `triaged`; any other value is an error). With `include` it returns the code-health report, and `plans` returns exactly the `--refactoring-targets` listing (REQ-205). Without `include` it keeps its existing snapshot listing.
  - `generate_refactoring_code` gains `plan_id` (a plan ID, or `proposal:<symbol-id>`), served by the stdio server. The HTTP face returns an explicit error for `plan_id` and keeps the listing behavior.
- Nothing in `internal/canon` or `pyra gate` imports `triage`, `perf`, `refactor`, or `patchcheck` (REQ-407, REQ-408). Gate goldens are compared with a triage file present.

**Documentation (REQ-501–REQ-506)**

The documentation updates are:

- README: the code-health section covering markers, labels, plans, patches, and triage.
- `pyra health --help`: replace the present-but-empty statement.
- ARCHITECTURE: the `codehealth` row, new `perf`/`refactor`/`triage` rows, a data-flow subsection, and the testing-strategy section.
- The ledger and a regenerated `docs/repowise-parity.md`.
- Release notes.
- A clean-room entry.

### Data Models

| Artifact | Location | Schema |
|---|---|---|
| Performance findings | `codehealth.Report` findings (dimension `performance`) | adds `chain`, `actionability`, `magnitude`, `remediation`; files and report add `expected_hidden` |
| Triage fields | every finding when the hook is set | `fingerprint`, `triage`, `triage_reason`; files and report add `triaged_hidden`, report adds `triage_warning` |
| Plans | CLI/MCP output only (computed) | `Plan` |
| Triage | `.pyra/intelligence/triage.json` | `{schema_version:1, entries:{fingerprint: {status, reason, marker, file, file_sha, recorded_at}}}` |
| `profile.json` | per-language registry | adds `loops`, `loop_callbacks` |
| Plan listing | CLI/MCP output | `{plans:[Plan], total}` |

### Error Handling

- **A language without `loops` in its profile.** No performance findings are produced for it and doctor records a note. This is not an error.
- **A Break Cycle search over an SCC with more than 12 nodes.** The plan is emitted with `cut_search: skipped` and no cut edges.
- **Patch verification fails, or git is unavailable.** The result is `patch_available:false` with the reason.
- **The triage file is corrupt.** Pyra warns and ignores it. A write failure returns a typed error, and the analysis output is unaffected.

### Testing Strategy

- **Performance.**
  - Seeded fixtures per language and marker, covering direct findings and one-, two-, and three-hop chains, plus a four-hop negative case.
  - Actionability and magnitude tables, and an `expected` hidden count.
  - Scoring tests: files without sinks score 10.0, and defect and maintainability scores are unchanged on every existing codehealth fixture.
- **Plans.** Fixtures per plan type, stable IDs across runs, ranking with ties, blast radius content, the SCC bound, and a golden test that the REQ-902 label is byte-identical.
- **Patches.** Diffs pass `git apply --check`, the working tree and index are unchanged afterward (checksummed), and non-mechanical plans report `patch_available:false`.
- **Triage.** Status transitions, `--include-triaged`, resolved-to-open reopening on content change, corrupt-file handling, opt-in MCP registration, and a gate golden test with triage state present.
- **Invariants.** Boundary tests for the new packages (the architecture test and the codeintel dependency test), gate and `gate --risk` goldens (also with a triage file present), a determinism double-run, and a no-network helper.

## Constraints

- Advisory only: no gate impact and no automatic edits.
- No LLM or network access.
- The REQ-902 label is unchanged (C1).
- Detectors deduct only from the performance dimension (C3, OKF-9YDTJPJ59W6X REQ-201).
- No change to `internal/canon/`.
- Clean-room sink tables and heuristics.

## Rationale

- **Loop-plus-chain detection instead of a full dataflow engine.** It covers the dominant real-world cases (I/O and queries repeated per item), stays deterministic and fast, and reuses the confidence-filtered graph.
- **Labels instead of "proven" claims.** Without a behavior-preservation proof, advisory labels avoid overstating a rewrite's safety.
- **Mechanical patches only.** Pyra's deterministic guarantee rules out model-generated code, and mechanical edits can be verified by `git apply --check`.
- **Triage before scoring.** A finding judged wrong should not keep lowering a score. Applying the hook inside `Analyze` keeps listing and scoring consistent.
- **Clone-plan thresholds and grouping.** Every identifier is folded during tokenization, so one-line structural matches dominate without thresholds: about 26,900 plans on this repository, against about 950 after applying them.

## Alternatives

- **LLM-generated refactoring code.** Rejected. It violates offline determinism and exceeds the C1 refinement.
- **A full control-flow and dataflow engine.** Deferred. The cost is high and the marginal value over loop-plus-chain is modest.
- **Storing triage in Canon.** Rejected. Triage is operational state, not authority (OKF-1S8PK4X03JRA REQ-106).

## Accessibility

Findings and plans are rendered as labelled text lists with word labels (`actionable`, `expected`, `advisory`). JSON output is available for tooling.

## Style Guidance

Sink tables live in `sinks_constants.go` with a documentation citation per entry. Plan generators are one file per plan type. Iteration is sorted.

## Open Questions

1. Resolved: the performance cap starts lower, at 2.0, until weights are calibrated.
2. Resolved: `acknowledged` findings still deduct. `false_positive` findings, and `resolved` findings on unchanged content, do not.

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-6XT62SP2VB99
- OKF-9YDTJPJ59W6X
- OKF-G7NDSBZ4W37H
- OKF-GZQ0FA2VP32F
- OKF-N3GWW3KZRC56
- OKF-SGZ2E6T4HZZM

