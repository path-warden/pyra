---
schema_version: 1
id: OKF-N3GWW3KZRC56
type: requirement
---

# Requirements Document — Graph edge resolution and language breadth

## Problem

Every edge in Pyra's code graph comes from literal name matching (OKF-SGZ2E6T4HZZM REQ-103). An edge carries no record of how it was resolved. When three definitions share a name, a reference produces three indistinguishable edges. Blast radius, dead code, execution flows, and change-risk `will_break` directives all inherit those guesses, and a consumer has no way to tell a proven link from a coincidental one.

Code intelligence also parses only Go, Java, JavaScript, Python, Rust, TypeScript, and TSX. Import resolution uses two strategies (`dotted_package`, `relative_path`) and ignores build manifests, path aliases, and re-export barrels. In a polyglot repository, graph, health, and risk signals are therefore blind to most of the code.

This slice records a resolution origin and confidence on every edge, adds receiver typing, typed edge kinds, and external package nodes, and extends import resolution. It also sets the default language set to C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, and TypeScript (including TSX), which adds C, C++, and Kotlin. It is additive. Every edge required by OKF-SGZ2E6T4HZZM REQ-103 is still created.

## Requirements

### Requirement 1 — Edge metadata

- [REQ-101] WHEN the code graph creates a reference edge THEN Pyra SHALL record the edge's kind, resolution origin, and confidence.
- [REQ-102] The code graph SHALL define every resolution origin and its fixed confidence value in a single constants file.
- [REQ-103] The resolution origins SHALL be, in descending confidence order: `local_scope`, `import_resolved`, `receiver_typed`, `same_file`, `same_package`, `name_unique`, and `name_ambiguous`.
- [REQ-104] WHEN an edge is created THEN its kind SHALL be one of `calls`, `references`, `imports`, `extends`, `implements`, or `type_use`.
- [REQ-105] WHEN a code graph is persisted in an intelligence snapshot THEN each edge SHALL carry its kind, origin, and confidence.
- [REQ-106] IF a snapshot written before this slice is read THEN Pyra SHALL treat each of its edges as origin `name_unique` and mark results derived from it with evidence basis `legacy_snapshot`.

### Requirement 2 — Resolution

- [REQ-201] WHEN a referenced name is bound in the referencing scope THEN Pyra SHALL resolve the edge with origin `local_scope`.
- [REQ-202] WHEN a referenced name is bound by an import that resolves to a repository file THEN Pyra SHALL resolve the edge to the definition in that file with origin `import_resolved`.
- [REQ-203] WHEN a referenced name matches more than one definition THEN Pyra SHALL create an edge to every matching definition, as OKF-SGZ2E6T4HZZM REQ-103 requires.
- [REQ-204] WHEN a stronger origin selects one of several matching definitions THEN Pyra SHALL stamp each unselected definition's edge with origin `name_ambiguous`.
- [REQ-205] WHEN a call's receiver type is determinable from a local declaration, a parameter or field type annotation, a constructor expression, or a Go method receiver THEN Pyra SHALL resolve the call to that type's method with origin `receiver_typed`.
- [REQ-206] WHEN no import, scope, or receiver resolution applies and exactly one definition matches in the referencing file THEN Pyra SHALL resolve the edge with origin `same_file`.
- [REQ-207] WHEN no stronger origin applies and exactly one definition matches in the referencing file's package or directory THEN Pyra SHALL resolve the edge with origin `same_package`.
- [REQ-208] WHEN no stronger origin applies and exactly one definition matches repository-wide THEN Pyra SHALL resolve the edge with origin `name_unique`.
- [REQ-209] IF resolution fails for a file THEN Pyra SHALL fall back to name matching for that file's edges without failing the graph build.
- [REQ-210] WHEN an import names a module that no repository file defines THEN Pyra SHALL create an external node keyed by the normalized package name, with an `imports` edge to it.

### Requirement 3 — Consumers and compatibility

- [REQ-301] WHEN centrality, communities, cycles, or reachability are computed THEN Pyra SHALL exclude external nodes from the node set.
- [REQ-302] WHEN blast radius, dependency paths, or execution flows traverse edges THEN they SHALL accept a minimum-confidence parameter.
- [REQ-303] IF no minimum confidence is supplied to a traversal THEN Pyra SHALL apply a documented default floor that excludes `name_ambiguous` edges.
- [REQ-304] WHEN dead-code reachability is computed THEN Pyra SHALL count an incoming edge of any confidence as a use.
- [REQ-305] WHEN `pyra graph` subviews run on identical repository state THEN their text output SHALL equal the output produced before this slice.
- [REQ-306] WHEN `pyra graph --json` runs on identical repository state THEN its output SHALL differ from the pre-slice output only by added fields.
- [REQ-307] WHEN `pyra gate --risk` runs on identical repository state THEN its `will_break` directives SHALL equal those produced before this slice.

### Requirement 4 — Import resolution

- [REQ-401] WHEN a TypeScript or JavaScript import matches a `tsconfig` or `jsconfig` path alias THEN Pyra SHALL resolve it through that alias.
- [REQ-402] WHEN an import names a package declared in a package.json workspace THEN Pyra SHALL resolve it to that workspace package's entry file.
- [REQ-403] WHEN a Go import path begins with the module path declared in go.mod THEN Pyra SHALL resolve it to the corresponding repository directory.
- [REQ-404] WHEN a JavaScript or TypeScript module re-exports a name with `export ... from` THEN Pyra SHALL resolve imports of that name through the re-export to the defining file.
- [REQ-405] WHEN a Python package `__init__` module re-exports a name THEN Pyra SHALL resolve imports of that name through the package to the defining module.
- [REQ-406] WHEN a Java or Kotlin import names a package THEN Pyra SHALL resolve it to the source directory matching that package path.
- [REQ-407] WHEN a C or C++ file contains a quoted `#include` that names a repository file relative to the including file or the repository root THEN Pyra SHALL resolve the include to that file.
- [REQ-408] WHEN a C or C++ file contains an angle-bracket `#include` that names no repository file THEN Pyra SHALL record it as an external node.
- [REQ-409] WHEN a readable `compile_commands.json` exists at the repository root or in a top-level subdirectory THEN Pyra SHALL also resolve C and C++ includes against the include directories its compile commands declare inside the repository.

### Requirement 5 — Language breadth

- [REQ-501] WHEN Pyra is built with `make build` THEN code intelligence SHALL parse exactly the default language set: C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, and TypeScript, including TSX.
- [REQ-502] WHEN a language joins the default set THEN its registry entry SHALL provide definition and reference tags, import extraction, a code-health metrics profile, and a receiver-type query when the language has method receivers.
- [REQ-503] WHEN a language is added THEN the per-language extraction parity tests SHALL cover it.
- [REQ-504] WHEN `pyra doctor` or `pyra intel status` runs THEN Pyra SHALL report a coverage tier of `full`, `partial`, or `unparsed` and a file count for each language present in the repository.
- [REQ-505] IF a registered language has no matching `grammar_subset` build tag in the Makefile THEN the build-verification test SHALL fail.
- [REQ-506] IF the `make build` binary exceeds the committed size baseline by more than 35 percent THEN the size-budget test SHALL fail.
- [REQ-507] IF a file's language is unparsed THEN Pyra SHALL include the file in git-intelligence signals without failing the index or graph build.

### Requirement 6 — Documentation

- [REQ-601] WHEN this slice is complete THEN README.md SHALL list every parsed language, define the coverage tiers, and name the Makefile grammar tags.
- [REQ-602] WHEN this slice is complete THEN ARCHITECTURE.md SHALL describe edge kinds, resolution origins, confidence values, external nodes, and the default confidence floor.
- [REQ-603] WHEN a user runs `pyra graph --help` THEN the help text SHALL describe the edge origins, the confidence floor, and the JSON `edges` field.
- [REQ-604] WHEN this slice ships THEN the parity ledger and `docs/repowise-parity.md` SHALL reflect the changed graph capabilities.
- [REQ-605] WHEN this slice ships THEN a release-notes file under `internal/lifecycle/release-notes/` SHALL describe the default language set and edge metadata.
- [REQ-606] WHEN this slice ships THEN `compliance/repowise-clean-room-record.md` SHALL contain a contribution entry stating that every query file was authored from grammar node types, with no copied query files.

### Requirement 7 — Authority boundary and determinism

- [REQ-701] WHERE code is added by this slice THEN no file under `internal/canon/` SHALL be modified.
- [REQ-702] WHEN `pyra gate` runs with or without `--risk` on identical repository state THEN its findings, ordering, severity, exit status, JSON, and SARIF SHALL be byte-identical to the output before this slice.
- [REQ-703] WHEN the graph is built twice on identical repository state THEN Pyra SHALL produce byte-identical edges, origins, and confidence values.
- [REQ-704] WHEN graph building or resolution runs THEN Pyra SHALL perform no network access and invoke no LLM.
- [REQ-705] WHEN query files or heuristics are written THEN contributors SHALL author them from grammar node types and public documentation, without including Repowise or third-party query files.

## Success Metrics

- On the Pyra repository, at least 80 percent of `calls` edges carry an origin stronger than `name_ambiguous`.
- The `Out` adjacency of every existing codegraph fixture is unchanged, and dead-code output on existing fixtures is unchanged.
- C, C++, and Kotlin pass extraction parity fixtures, every default language reports the `full` coverage tier, and the size budget holds.

## Risks

- Receiver typing is language-specific and can be wrong. Mis-typed calls still produce an edge (REQ-203), so errors lower precision in `receiver_typed` without removing links.
- Grammar size increases the binary. The size budget test catches regressions.
- Macro-heavy C and C++ code hides calls and types from the parser, so much of it resolves only at `name_unique` or `name_ambiguous`. The resolution success metric is therefore measured on the Pyra repository only.

## Assumptions

- The tree-sitter runtime in use (`gotreesitter` v0.20.7) provides `CLanguage`, `CppLanguage`, and `KotlinLanguage`. This was confirmed by inspecting its `grammars` package.
- intel-engine-parity has shipped the analyzer seam that consumes the confidence floor.

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-3YZWFZ1FF1C3
- OKF-A9A05Q5BP012
- OKF-G7NDSBZ4W37H
- OKF-SGZ2E6T4HZZM

## Related Designs

- OKF-1C77D0ZA6CYR
- OKF-3VJSKN4WQ0ZF
- OKF-54A5Q9FR55GN
- OKF-GFG265NFXCGS

