---
schema_version: 1
id: OKF-G6B8GPBPBHSW
type: design
---

# Design Document — Graph edge resolution and language breadth

## Context

This design implements the draft `specs/graph-edge-resolution/requirements.md`, Requirements 1–7. It is slice 2 of the Repowise depth-parity programme.

It refines the code-graph requirement OKF-SGZ2E6T4HZZM and design OKF-54A5Q9FR55GN under conflict resolution C2. The refinement is additive: REQ-103 edges are retained. It extends code intelligence (OKF-A9A05Q5BP012, OKF-1C77D0ZA6CYR) within its pure-Go, embedded-grammar constraints (REQ-301–REQ-305, REQ-501–REQ-506). Dead code (OKF-G7NDSBZ4W37H) must not gain candidates.

## User Need

Analyses built on the graph need to know how far to trust each link. Polyglot repositories need Pyra to parse the languages they actually contain. Existing users need `pyra graph`, dead code, and the gate to behave exactly as before.

## Design

### Overview

The graph keeps its existing `Out []string` adjacency, which every current analysis iterates. It adds a parallel `Edges []Edge` list carrying kind, origin, and confidence. `codeintel` supplies the resolution inputs (`Ops.Facts` and `ImportResolver`), and a third build pass in `internal/codegraph/resolve.go` runs the origin-ordered strategy chain over each reference produced by the existing name-match pass. It never adds or removes targets, only labels them. External package nodes live in a separate map that current analyses do not iterate. C, C++, and Kotlin join the embedded registry with clean-room queries, which makes the default language set C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, and TypeScript (with TSX).

### Architecture

```mermaid
flowchart LR
  Tags["codeintel tags / locals / imports / types (per language)"] --> NM["existing name→definition index\n(OKF-SGZ2E6T4HZZM REQ-103)"]
  NM --> Out["SymbolNode.Out (unchanged)"]
  Tags --> Facts["codeintel.Facts + ImportResolver\n(sites, receivers, imports, types, owners)"]
  Facts --> Res["codegraph pass 3 (resolve.go)\nlocal → import → receiver → file → package → unique"]
  Out --> Stamp["stamp each Out target:\nselected → origin, others → name_ambiguous"]
  Res --> Stamp
  Stamp --> Edges["SymbolNode.Edges"]
  Imports["unresolved imports"] --> Ext["Graph.External"]
  Out --> Analyses["PageRank · communities · SCC · reachability · deadcode (unchanged)"]
  Edges --> Consumers["intelengine blast radius · paths · flows\n(min_confidence, default floor)"]
```

`internal/changerisk` keeps its private name-based `codeGraph`, so `pyra gate --risk` output is unaffected (REQ-307, REQ-702).

### Components and Interfaces

**`internal/codegraph`**

```go
// edge_constants.go — the single origin/confidence table (REQ-102, REQ-103).
const (
    OriginLocalScope     = "local_scope"     // 0.95
    OriginImportResolved = "import_resolved" // 0.90
    OriginReceiverTyped  = "receiver_typed"  // 0.85
    OriginSameFile       = "same_file"       // 0.75
    OriginSamePackage    = "same_package"    // 0.65
    OriginNameUnique     = "name_unique"     // 0.55
    OriginNameAmbiguous  = "name_ambiguous"  // 0.30
    DefaultMinConfidence = 0.50               // excludes name_ambiguous (REQ-303)
)

type Edge struct {
    To         string  `json:"to"`
    Kind       string  `json:"kind"`   // calls|references|imports|extends|implements|type_use
    Origin     string  `json:"origin"`
    Confidence float64 `json:"confidence"`
}
type ExternalNode struct{ ID, Package, Ecosystem string } // ID "external:<eco>:<pkg>"

// Additive fields only (REQ-306):
//   SymbolNode.Edges   []Edge                    // one per Out target, in Out order, then imports edges to external nodes
//   Graph.External     map[string]*ExternalNode
//   Graph.FileImports  map[string][]string       // file → external nodes its imports reach
//   Graph.Diagnostics  []string                  // name-match fallbacks and manifest problems
type Hop struct {
    ID            string
    Depth         int
    MinConfidence float64 // weakest edge on the strongest shortest path
}
func (g *Graph) ReverseWithin(roots []string, depth int, minConf float64) []Hop
func (g *Graph) ForwardWithin(roots []string, depth int, minConf float64) []Hop // depth 0 = unbounded
func (g *Graph) OutEdges(id string) []Edge
func (g *Graph) InEdges(id string) []Edge
func (g *Graph) IsExternal(id string) bool
func (g *Graph) Stats(kind string) ResolutionStats // per-origin counts, ambiguity reasons, Share()
```

- `build.go` reads `codeintel.Ops.Facts` instead of `Ops.Map`. Facts entries are built by the same function as Map entries, so passes 1 and 2 are unchanged up to the point where `Out` is final. A new pass 3 (`resolve.go`) classifies every reference site. For each target in `Out`, it emits one `Edge`. A target selected by the resolver gets the resolver's origin; every other target gets `name_ambiguous` (REQ-203, REQ-204). If a site has several references to the same target, the strongest origin wins.
- The edge kind comes from the tag capture name (`@reference.call` → `calls`, `@reference.class` with heritage context → `extends`/`implements`, type-annotation captures → `type_use`, and so on) (REQ-104).
- PageRank, communities, SCC, reachability, and `deadcode` keep iterating `Out` and ignore `External`, so their outputs are unchanged (REQ-301, REQ-304, REQ-305).
- `intelengine` traversals switch from `In`/`Out` to `ReverseWithin`/`ForwardWithin` and `OutEdges` with `DefaultMinConfidence` when no value is supplied, and populate `Hop.MinConfidence` and the result's `min_confidence` (REQ-302, REQ-303). Termination `confidence_floor` fires when the only onward edges fall below the floor, and `external` fires when they lead only to external nodes. The `intelligence.Analyzer` interface takes `BlastRequest`, `PathRequest{From, To, MinConfidence}`, and `FlowsRequest{Entries, Depth, MinConfidence}`; `QueryRequest.MinConfidence` carries the tool argument.
- `pyra graph --edges` (with `--min-confidence`) prints the labelled edges, external nodes, and per-kind resolution counts; its JSON carries the `edges` field (REQ-603). The existing subviews' text and JSON are unchanged byte for byte.

**`internal/codeintel`** supplies the resolution inputs; the strategy chain lives in `codegraph`, so every origin comes from `edge_constants.go`.

```go
type RefSite struct{ Name, Kind, Field, Receiver string; Line, Col, Offset int; Bound bool; BoundLine, BoundCol int }
type DefFact struct{ ID, Name, Kind, Parent, Owner string; Line, Col, StartByte, EndByte, NameOffset int; Sites []RefSite }
type ImportFact struct{ Name, Source, Module, Kind string; System bool; Line int } // Kind: named|namespace|default|wildcard
type ReExport struct{ Name, Source, Module string; All bool }
type TypeBinding struct{ Var, Type, Call, Alias, Qualifier, Container string; Field bool; Index, ScopeStart, ScopeEnd, Offset int }
type ReturnType struct{ Func, Type, Qualifier, Owner string; Index int }
type FileFacts struct{ File, Lang string; Entries []MapEntry; Defs []DefFact; Imports []ImportFact; ReExports []ReExport; Types []TypeBinding; Returns []ReturnType; SelfNames []string; ImplicitThis bool; Diagnostic string }

func (o *Ops) Facts(dir string) ([]FileFacts, error)       // Entries equal Map's
func NewImportResolver(root string, facts []FileFacts) *ImportResolver
func (r *ImportResolver) Resolve(from *FileFacts, im ImportFact) ImportTarget // Files | Namespace | External
func ManifestDiagnostics(root string) []string
func CoverageTier(lang string) string                      // full|partial|unparsed
func (o *Ops) LanguageCoverage(ctx context.Context) ([]LanguageCoverage, error)
```

Reference receivers come from per-language `receivers` (node kind, field) pairs in `profile.json`; `self_names` and `implicit_this` describe implicit receivers.

Strategies run in origin order for each reference site. The first strategy that selects a candidate wins.

1. **Locals.** The `locals.scm` innermost-scope rule, precomputed per file. A bare name bound locally selects the candidate defined at the binding, or, when the binding is not a graph definition, shadows every candidate (REQ-201).
2. **Import binding.** A bare name bound by a named, default, or wildcard import, or a receiver bound by a namespace, default, or class import, selects the candidates in the import's target files. A binding to an external package selects nothing and adds an `imports` edge to the external node (REQ-202, REQ-210).
3. **Receiver typing.** Per-language `types.scm` captures variable–type bindings (`@type.var`/`@type.field` with `@type.name`, `@type.call`, or `@type.alias`, optionally `@type.qualifier`), function results (`@returns.*`), and method owners (`@owner.*`, for Go receivers, C++ out-of-line methods, and Kotlin extensions). A receiver chain `head.f1.f2` is typed from `self`/`this` (the enclosing type), a binding visible at the site, a field of the enclosing type, or a type name (a static call); further segments follow typed fields. The call selects the candidates owned by that type. In Java, Kotlin, and C++ a bare call inside a method also selects methods of the enclosing type (REQ-205).
4. **Same file** (REQ-206).
5. **Same package or directory** (REQ-207).
6. **Unique name** (REQ-208).

Matching refinements, which only change labels: a candidate matches only within the reference's language family (JavaScript/TypeScript/TSX, C/C++, Java/Kotlin); in languages without implicit receivers a bare call never selects a method; a receiver typed as something no repository file defines (a standard-library or dependency type) selects nothing. Each `name_ambiguous` stamp records why nothing was selected, for `Graph.Stats`.

A failure extracting a file's facts, or any panic while resolving a file, is recovered. That file's edges are stamped `name_unique`/`name_ambiguous` by candidate count and the failure is recorded in `Graph.Diagnostics` (REQ-209).

`importres.go` implements the following strategies, listed per language in `profile.json` `import_strategies`, alongside the existing `dotted_package` and `relative_path`. Each reads its manifest once per build (`manifests.go`), using the existing JSON and YAML dependencies plus a small `go.mod` line reader:

- `tsconfig_paths` (REQ-401)
- `package_workspaces` (REQ-402)
- `go_module` (REQ-403)
- `js_barrel`, which follows `export … from` up to 5 levels deep (REQ-404)
- `py_init_reexport` (REQ-405)
- `jvm_package_dir`, which covers both Java and Kotlin (REQ-406)
- `rust_module`, which resolves `mod x;` and `crate::`/`self::`/`super::` paths to module files; other paths are external crates. It is not required by Requirement 4 but gives Rust import extraction for the `full` tier.
- `c_include` (REQ-407–REQ-409). It resolves `#include` paths as follows:
  - Quoted includes are tried against the including file's directory, then the compile-database include directories, then the repository root.
  - Angle-bracket includes are tried against the compile-database include directories only.
  - Anything still unresolved becomes an external node keyed by the header path.
  - A found header also yields its same-stem implementation file (`.c`, `.cc`, `.cpp`, `.cxx`), in the same directory or, when exactly one exists, anywhere in the repository.

  The compile database is optional, and no build tool is invoked:
  - Pyra reads every `compile_commands.json` at the repository root and in top-level subdirectories such as `build/` or `out/`, in sorted path order.
  - From each entry's `arguments` or `command`, it collects the directories given with `-I`, `-iquote`, and `-isystem`, resolving relative ones against the entry's `directory` (itself resolved against the database's directory when relative).
  - It keeps only the directories inside the repository, de-duplicates them, and preserves first-seen order, so resolution is deterministic.
  - Directories outside the repository are ignored. A header found only through them therefore stays external.

Unresolvable non-relative imports produce `ExternalNode`s. The package name is normalized per ecosystem: npm scope/name, the Go module path, the Python top-level package, Maven `group:artifact` when it can be derived, the Rust crate name, the C/C++ header path, and so on (REQ-210).

**Default language set (REQ-501–REQ-503, REQ-505–REQ-507)**

The default set is C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, TypeScript, and TSX. TSX keeps its own grammar and registry directory, but it is documented as part of TypeScript.

- `.h` headers are C unless their content carries a C++-only construct (`class `, `namespace `, `template<`, access specifiers, `std::`, `virtual `), so the choice is a function of the file rather than of grammar registration order.
- Go, Java, and Rust gain `imports.scm`, every language with method receivers gains `types.scm`, and Java, Rust, C, C++, and Kotlin gain code-health metrics profiles, so every default language reaches `full`.
- The new directories `registry/{c,cpp,kotlin}/` each hold `tags.scm`, `imports.scm`, `locals.scm`, and `profile.json`. `types.scm` is added for C++ (class-typed locals, fields, and `new` expressions) and Kotlin (declarations, constructor calls, and property types). C has no method receivers, so it needs no `types.scm` (REQ-502). Each query file starts with a provenance header stating it was authored from the grammar's node types (REQ-705).
- `grammarLoaders` adds `grammars.CLanguage`, `grammars.CppLanguage`, and `grammars.KotlinLanguage`.
- `Makefile` `CODEINTEL_TAGS` adds the three `grammar_subset_*` tags. The exact names are confirmed against gotreesitter (Open Question 1).
- `TestDefaultLanguageSet` asserts that the registry under `make build` tags contains exactly the default set (REQ-501). `TestRegistryMatchesBuildTags` parses the Makefile variable and compares it with the registry directories (REQ-505).
- `TestBinarySizeBudget` (build tag `sizecheck`, run in CI) builds with `make build` flags and compares against `internal/codeintel/testdata/size_baseline.txt` (REQ-506).
- `CoverageTier`:
  - `full` = tags + imports + profile, plus types when the language has method receivers.
  - `partial` = tags + profile.
  - `unparsed` = no registry entry.

  Every default language reports `full`. `pyra doctor`, `pyra status`, and a new `pyra intel status` report each language present with its tier and file count (`StatusResult.Languages`); unparsed languages are named from a fixed extension table. `pyra doctor` also lists `ManifestDiagnostics` (REQ-504). Unparsed files are still handed to `gitint`, which never consulted the registry (REQ-507).

**Snapshots (REQ-105, REQ-106)**

`indexing` writes `edges[].{kind,origin,confidence}` and bumps the snapshot schema version to 2; schema 1 is still read and flagged `Legacy`. The snapshot keeps its name-based edges (kind `references`); `intelligence` labels each from the code graph's origin table (`same_file`, `same_package`, `name_unique`, else `name_ambiguous`) and, on a collision, targets the single same-file or same-directory candidate when there is one. This is the only use of `codegraph` in `intelligence`; it runs no graph build. The reader maps legacy edges to `name_unique`/0.55, and results served from them report provenance source and `_meta.evidence_basis` `legacy_snapshot`. An incremental refresh of a legacy snapshot rebuilds every edge.

**Documentation (REQ-601–REQ-606)**

The documentation updates are:

- README: the Code intelligence section and the "Additional Language Grammar Inclusions" section.
- ARCHITECTURE: the `codeintel` and `codegraph` package-map rows, plus a new "Edge resolution" data-flow subsection.
- `pyra graph --help`.
- The ledger notes for `get_architecture`, `get_dependency_path`, and `get_execution_flows`, and the regenerated `docs/repowise-parity.md`.
- Release notes.
- A clean-room entry.

### Data Models

| Model | Change |
|---|---|
| `SymbolNode` | adds `edges[]` (additive) |
| `Graph` | adds `external{}`, `file_imports{}`, `diagnostics[]` (additive) |
| Snapshot edge | adds `kind`, `origin`, `confidence`; schema version +1 |
| Registry | three new language directories (`c`, `cpp`, `kotlin`); `imports.scm` for Go, Java, and Rust; `types.scm` per language with method receivers; `profile.json` gains `import_strategies`, `receivers`, `self_names`, `method_receivers`, and `implicit_this` |
| `StatusResult` | adds `languages[]` and `diagnostics[]` |
| Traversal requests and results | `min_confidence` on blast radius, path, and flows requests and results |

### Error Handling

- **Resolver failure for a file.** Pyra falls back to name-match stamping for that file and records a diagnostic in `pyra doctor`. The build continues (REQ-209).
- **A manifest parse error** (`tsconfig`, `package.json`, `go.mod`, or `compile_commands.json`). That strategy is skipped for the manifest and a doctor diagnostic is recorded. The other strategies still run. Without a usable compile database, C/C++ includes fall back to directory-relative and root-relative resolution.
- **A grammar fails to load.** The language reports `unparsed` in doctor output, and its files flow only into git intelligence (REQ-507).
- **A legacy snapshot is read.** It is labelled `legacy_snapshot` and never rejected.

### Testing Strategy

- **Compatibility.**
  - A test captures `Out` for every existing codegraph fixture before the change and asserts equality afterward.
  - `pyra graph` text golden output is compared.
  - Dead-code golden output is unchanged.
  - Gate and `gate --risk` goldens are byte-compared (REQ-305–REQ-307, REQ-702).
- **Resolution.** Per-language golden edge tables assert origin and confidence for scoped, imported, receiver-typed, same-file, same-package, unique, and ambiguous cases. A resolver-panic fixture proves the fallback.
- **Imports.** One fixture per strategy, including a 3-level barrel chain and a C/C++ fixture with a `build/compile_commands.json`. The C/C++ fixture covers `-I`, `-iquote`, and `-isystem` directories, relative `directory` resolution, an out-of-repository include directory that stays external, and a malformed compile database that falls back.
- **Languages.** Extraction parity fixtures for C, C++, and Kotlin, `TestDefaultLanguageSet`, `TestRegistryMatchesBuildTags`, `TestBinarySizeBudget`, and coverage-tier output showing `full` for every default language.
- **Determinism and offline operation.** The graph is built twice and diffed, and a failing HTTP transport proves no network access (REQ-703, REQ-704).
- **Metric.** `BenchmarkResolutionShare` reports the share of `calls` edges above `name_ambiguous` on the Pyra repository, and the share among edges the resolver could decide (excluding name matches it proved coincidental). It is non-blocking, and its result is recorded in the release notes.
- **Size.** `make size-check` runs the `sizecheck`-tagged `TestBinarySizeBudget` against `internal/codeintel/testdata/size_baseline.txt` (44,588,386 bytes, darwin/arm64, recorded before this slice).

## Constraints

- REQ-103 edges must be preserved. Stamping only labels them (C2).
- The binary stays pure-Go and embeds its grammars (OKF-A9A05Q5BP012).
- No fuzzy or LLM matching (OKF-SGZ2E6T4HZZM).
- No change to gate output or `internal/canon/`.
- Clean-room query authorship.

## Rationale

- **A parallel `Edges` list instead of replacing `Out`.** This guarantees byte-stable legacy analyses and dead-code conservatism, while consumers opt in to trust filtering.
- **Fixed per-origin confidence instead of learned scores.** It is deterministic, explainable, and swappable in one file, matching the `*_constants.go` convention already used by `changerisk` and `codehealth`.
- **Leaving `changerisk`'s private graph untouched.** This keeps OKF-3YZWFZ1FF1C3 gate goldens stable. Improving `will_break` can be proposed separately.

## Alternatives

- **Drop ambiguous edges.** Rejected. It supersedes REQ-103 and creates dead-code false positives.
- **Integrate a language server or type checker.** Rejected. It breaks the single offline binary and determinism.
- **Fetch grammars at runtime.** Rejected for this slice. The embedded subset keeps offline behavior, and the runtime already ships the C, C++, and Kotlin grammars.

## Accessibility

Text output is unchanged. New JSON fields use descriptive origin names rather than numeric codes.

## Style Guidance

Each query file opens with a provenance comment. Constants live in `edge_constants.go`. Iteration is in sorted symbol-ID order.

## Open Questions

1. Resolved: the tags are `grammar_subset_c`, `grammar_subset_cpp`, and `grammar_subset_kotlin`; the size baseline is recorded.
2. Should `DefaultMinConfidence` be configurable in `.okf/config.yaml`?
3. Should the compile-database search also accept an explicit path in `.okf/config.yaml`, for builds that write it deeper than one directory level?

## Related Requirements

- OKF-27TJ9XVBF6DY
- OKF-3YZWFZ1FF1C3
- OKF-A9A05Q5BP012
- OKF-G7NDSBZ4W37H
- OKF-N3GWW3KZRC56
- OKF-SGZ2E6T4HZZM

