---
schema_version: 1
id: OKF-GFG265NFXCGS
type: design
---

# Design Document — Repository-intelligence feature integration

## Context

The integration expands Pyra's repository-intelligence product surface while retaining its existing authority/control plane as the invariant.

## User Need

Pyra already has the hard part the reference implementation lacks: an explicit authority lifecycle for accepted Canon, deterministic relationship integrity, and a blocking gate. It also has native code intelligence, code graph, git intelligence, health, dead-code, grounding, Reference search, MCP, and agent setup. The reference implementation adds a broader product surface around persistent indexing, generated repository knowledge, hybrid retrieval and answers, coverage, impacted tests, security scanning, multi-repository workspaces, HTTP and UI clients, more agent targets, and operational lifecycle commands.

The unsafe design would merge these concerns into `internal/canon`, share a mutable database between inferred facts and accepted artifacts, or let new risk/health findings alter `pyra gate`. This design does none of those things. It adds an intelligence plane whose only authority-facing capability is read-only retrieval of public Canon/Reference data through existing store interfaces. No intelligence result can write Canon or participate in gate evaluation.

The target is functional parity with the implemented features in the pinned reference-implementation revision documented by OKF-1S8PK4X03JRA, not source compatibility and not unimplemented reference-implementation roadmap or hosted products.

## Design

```mermaid
flowchart TB
  subgraph Authority["Authority/control plane — existing and unchanged"]
    Canon["internal/canon"]
    Store["internal/store\nCanon + Reference"]
    Gate["pyra gate"]
    AuthorityMCP["existing authority MCP tools"]
    Canon --> Store
    Gate --> Canon
    AuthorityMCP --> Store
  end

  subgraph Intelligence["Intelligence plane"]
    Facade["internal/intelligence\nRepository interface"]
    Ingest["internal/indexing\nplanner + snapshot writer"]
    Index[".pyra/intelligence\nversioned snapshots"]
    Query["internal/retrieval\nhybrid retrieval + answers"]
    Analyses["existing analyzers + coverage + security"]
    Knowledge["internal/knowledge\npages + corrections + exports"]
    Workspace["internal/workspace\nrepository federation"]
    Providers["provider adapters\nembeddings + prose"]
    Facade --> Ingest
    Ingest --> Index
    Facade --> Query
    Query --> Index
    Facade --> Analyses
    Analyses --> Index
    Facade --> Knowledge
    Knowledge --> Index
    Query --> Providers
    Knowledge --> Providers
    Workspace --> Facade
  end

  subgraph Faces["Thin faces"]
    CLI["Cobra CLI"]
    MCP["MCP registry"]
    HTTP["authenticated HTTP server"]
    Web["embedded web dashboard"]
    VSCode["VS Code extension"]
    Agents["agent/plugin installers"]
  end

  CLI --> Facade
  MCP --> Facade
  HTTP --> Facade
  Web --> HTTP
  VSCode --> HTTP
  Agents --> MCP
  Query -. "read-only authority evidence" .-> Store
  Facade -. "never imported" .-> Canon
```

The diagram's last edge is intentionally impossible in code: `internal/canon` does not import `internal/intelligence` or any descendant. Intelligence may read accepted artifacts through the existing `store.Store` interface. Authority never reads an intelligence index. The authority store and intelligence index have distinct roots, schemas, locking, rebuilding, and deletion paths (REQ-101–REQ-109, REQ-307).

### Dependency enforcement

A repository architecture test scans Go imports and fails if:

- any package under `internal/canon` imports `internal/intelligence`, `internal/indexing`, `internal/retrieval`, `internal/knowledge`, `internal/workspace`, HTTP/UI, provider, telemetry, or authentication packages;
- the gate command imports or constructs an intelligence module;
- an intelligence package writes beneath `canon/` or invokes projection/approval operations.

A second black-box fixture runs all authority commands with intelligence disabled, healthy, stale, locked, missing, and corrupt. `gate`, `relationships`, artifact lookup, projection, rebuild, and grounding outputs must remain identical except for nondeterministic elapsed-time fields that are already excluded from contracts (REQ-103–REQ-105, REQ-110).

## Constraints

1. Preserve byte-for-byte authority behavior for fixed inputs, including gate findings, order, severity, exit status, and SARIF (REQ-101–REQ-110).
2. Reuse the existing code intelligence, graph, git, health, dead-code, search, MCP, and agent modules rather than creating synonymous implementations (REQ-1403).
3. Put persistent, generated, model-backed, networked, workspace, and UI behavior behind a small intelligence interface with explicit adapters.
4. Keep deterministic structural analysis available offline; make embeddings, prose generation, remote authentication, telemetry, and network transports explicit opt-ins.
5. Represent source freshness and trust as data carried through every interface, not presentation-only decoration.
6. Make each parity claim fixture-verifiable and prevent a partially delivered slice from claiming complete parity (REQ-1405).

## Rationale

TODO

## Alternatives

TODO

## Accessibility

TODO

## Style Guidance

TODO

## Open Questions

None block approval. Provider brands, concrete UI framework, and exact snapshot segment encoding are implementation choices constrained by the interfaces, security model, reproducibility, existing dependencies, and benchmark contracts above. Any choice that changes authority behavior or introduces incompatible licensed material requires new approval rather than a design exception.

## Related Requirements

- OKF-1S8PK4X03JRA

