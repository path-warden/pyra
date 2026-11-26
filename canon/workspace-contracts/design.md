---
schema_version: 1
id: OKF-3BPWNDRG6913
type: design
---

# Design Document — Workspace contract layer

## Context

This design implements the draft `specs/workspace-contracts/requirements.md`, Requirements 1–8. It is slice 3 of the Repowise depth-parity programme.

It fulfils OKF-1S8PK4X03JRA REQ-1002–REQ-1004 and REQ-607. It builds on the workspace federation in OKF-GFG265NFXCGS and on the parsed languages and import strategies from graph-edge-resolution.

## User Need

Maintainers of several services need to know which consumers a provider change affects, whether the dependency rules they declared are being violated, and whether an API change breaks callers. They need this before merging, and in CI.

## Design

### Overview

A new package, `internal/contracts`, extracts provider and consumer contracts per member and links them. `internal/workspace` turns the links and manifest dependencies into repository-level edges, persists them, and feeds them into the existing `Analyze` (rules and cycles). The commands that use the edges are `workspace status` and `workspace rules` (which no longer call `Analyze(nil)`), `workspace check`, `workspace breaking`, `workspace scan`, and `workspace diagnostics`. Workspace MCP tools gain a `repo` argument, routed by `workspace.CallTool` for both MCP transports.

### Architecture

```mermaid
flowchart LR
  subgraph Member["each workspace member"]
    Snap["codeintel.WalkFiles\n(gitignore-aware file list)"] --> Ext["contracts extractors\nopenapi · go · python · js/ts · spring\nconsumers: fetch · axios · requests · httpx · go · spring"]
    Man["manifests\ngo.mod · package.json · pyproject · requirements · Cargo · pom"]
  end
  Ext --> Link["contracts.LinkAll\nexact | candidate | unmatched"]
  Man --> Pkg["package edges"]
  Link --> Edges["workspace.BuildEdges\n.pyra/intelligence/workspace/{contracts,edges}.json"]
  Pkg --> Edges
  Edges --> Analyze["Manifest.Analyze(edges)\nrules + cycles"]
  Analyze --> Status["workspace status"]
  Analyze --> Check["workspace check (exit 1)"]
  Edges --> Blast["cross-repo blast radius"]
  Edges --> Breaking["workspace breaking\nCompareOpenAPI(base, head)"]
  Blast & Analyze --> MCP["MCP get_blast_radius / get_conformance / get_architecture (repo=…)"]
```

### Components and Interfaces

**`internal/contracts` (new)**

```go
type Contract struct {
    ID            string `json:"id"`   // http::GET::/users/{}
    Role          string `json:"role"` // provider|consumer
    Repo          string `json:"repo"`
    File          string `json:"file"`
    Line          int    `json:"line"`
    Framework     string `json:"framework"`
    Method        string `json:"method"`
    Path          string `json:"path"`
    PrefixUnknown bool   `json:"prefix_unknown,omitempty"`
    Unmatched     string `json:"unmatched,omitempty"` // dynamic_url|unknown_base|computed_method
    Detail        string `json:"detail,omitempty"`    // the unresolved URL, holes shown as …
}
type Link struct {
    Provider Contract `json:"provider"`
    Consumer Contract `json:"consumer"`
    Match    string   `json:"match"` // exact|candidate
}
type Extractor interface {
    Name() string
    Extract(repo string, ops *codeintel.Ops, files []string) ([]Contract, error)
}
func Normalize(method, path string) string
func ID(method, path string) string
func NewProvider(repo, file string, line int, framework, method, path string) Contract
func ExtractMember(ctx context.Context, repo, root string) (Result, error) // contracts, packages, dependencies, diagnostics
func LinkAll(providers, consumers []Contract, serviceBases map[string][]string) []Link
func CompareOpenAPI(base, head []byte) Comparison
```

The package reads source through a small read-only tree API added to `internal/codeintel` (`Ops.Parse`, `ParsedFile.Query`, and `Node`), so it never depends on the tree-sitter runtime directly.

- **`Normalize`** upper-cases the method (an empty method, `*`, or `all` is `ANY`), lower-cases literal path segments, maps `{id}`, `:id`, `<int:id>`, and regex groups to `{}`, drops the query and fragment, collapses duplicate slashes, and strips the trailing slash (REQ-106).
- **The OpenAPI extractor** matches candidate filenames `openapi*.{json,yaml,yml}` and `swagger*.{json,yaml,yml}`, plus files whose top-level key is `openapi: 3.*`. It reads `servers[0].url` path, `paths`, and `components.schemas` with the existing YAML dependency (REQ-101).
- **Framework provider extractors** are tree-sitter queries under `internal/contracts/queries/<lang>/providers.scm`, which locate candidate call, decorator, and annotation sites, together with Go post-processors per framework family (`go_http.go`, `python_http.go`, `js_http.go`, `spring.go`) that apply the framework rules. A file is considered for a framework only when it mentions that framework's import:
  - Go: `http.HandleFunc`/`Handle` (including Go 1.22 `"GET /path"` patterns), `mux.Handle`, chi `Get`/`Post`/…/`Method`/`Handle`, `r.Route` closures and `Mount` prefixes, gin and echo verbs, `Any`, `Handle`/`Add`, and `Group` prefixes. A router constructed in the file is at the root unless it is mounted there; a router passed in as a parameter, held in a field, or returned to a caller that mounts it elsewhere has an unknown prefix.
  - Python: `@app.get`/`@router.post`/`api_route` with the `APIRouter(prefix=)` prefix and `include_router(prefix=)`, `@app.route(methods=)`, Flask `Blueprint(url_prefix=)` with `register_blueprint(url_prefix=)`, and Django `path()`/`re_path()`/`url()` in `urls.py`. A separate Django extractor propagates `include()` prefixes across the member's `urls.py` files from the root URL configurations (those no other file includes).
  - JS/TS: `app.get`/`router.post`/`all`, `app.route('/p').get()`, `app.use('/p', router)` prefixes, and NestJS `@Controller('p')` + `@Get('q')`-family decorators. A receiver that is neither `express()` nor a same-file `Router()` counts only when its name looks like a router (`app`, `router`, `api`, `server`), and then has an unknown prefix.
  - Spring (Java and Kotlin): class-level `@RequestMapping` plus method-level `@GetMapping`/`@PostMapping`/`@PutMapping`/`@PatchMapping`/`@DeleteMapping`/`@RequestMapping(method=)`, with `value`/`path` arrays.

  A prefix defined outside the file sets `PrefixUnknown` (REQ-102–REQ-105, REQ-107).
- **Consumer extractors** (`queries/<lang>/consumers.scm`) capture the call sites: fetch and axios (with same-file `axios.create({baseURL})` instances; an instance imported from a member file that calls `axios.create` has an unknown base), requests and httpx (with `Session`/`Client(base_url=)` instances), Go `http.Get`/`Post`/`Head`/`PostForm`/`NewRequest[WithContext]`, and Java RestTemplate and WebClient (with `WebClient.create`/`baseUrl` bases). Kotlin client calls are not extracted.
- **The literal evaluator** folds string literals, `+` concatenation, template literals, f-strings, and Go `fmt.Sprintf`, reading identifiers only from bindings to literals in the same file. It yields text with holes for anything unknown. A hole that fills a whole path segment (`/users/${id}`) becomes a path parameter `{}`; a hole inside a segment is `dynamic_url`; a hole before the path (a base variable, environment value, or host) is `unknown_base`; a non-literal method is `computed_method` (REQ-201–REQ-204).
- **`LinkAll`** matches each resolved consumer against every provider. An `ANY` route matches every method. An equal path on a provider without an unknown prefix is labelled `exact`. A consumer path that ends with the path of a provider whose prefix is unknown, or that equals the provider's path after stripping one of the provider repository's configured `service_bases`, is labelled `candidate`. A consumer with an exact link reports no candidates. Output is sorted by `(provider.ID, consumer.Repo, consumer.File, consumer.Line)`, then provider location (REQ-301–REQ-303, REQ-804).
- **`CompareOpenAPI`** walks both documents' operations. It reports:
  - `removed_operation`
  - `removed_response_property` (response `200`/`201`/`default` schemas, following local `$ref`s)
  - `request_property_now_required`
  - `property_type_changed`

  Property paths are flattened (`a.b`, `items[].c`) through local `$ref`s and `allOf`. A missing or unparsable side, or a document that is not OpenAPI 3.x, returns `Comparison{Status:"uncertain"}` with no findings (REQ-601–REQ-604, REQ-606).

**`internal/contracts/manifests.go`**

This file reads declared names and dependencies from each manifest:

| Manifest | Name | Dependencies |
|---|---|---|
| go.mod | `module` | `require` |
| package.json | `name` | `dependencies`, `devDependencies`, `peerDependencies` |
| pyproject.toml | `project.name` | `project.dependencies`, plus Poetry sections |
| requirements.txt | — | package names |
| Cargo.toml | `package.name` | `dependencies` |
| pom.xml | `groupId:artifactId`, with the parent's groupId inherited from a local parent pom | `dependencies` |

A dependency that names another member's declared name in the same ecosystem, or a name in the manifest's existing `mappings`, becomes a package edge (REQ-304). Manifests are found anywhere in the member, TOML is read with the existing go-toml/v2 dependency, and Python names are normalized per PEP 503.

**`internal/workspace`**

- `BuildEdges(ctx, manifest, concurrency) (BuildResult, error)`:
  - It runs `contracts.ExtractMember` per member with bounded concurrency, walking the member's files with the gitignore-aware `codeintel.WalkFiles` (so a member needs no snapshot) and a `codeintel.Ops` rooted at the member.
  - It links contracts and maps package dependencies to members.
  - It converts `Link` and package dependencies into the existing `Edge` type, one edge per `(from, to, kind)`: contract edges run consumer repository → provider repository with kind `http`, package edges run dependent → owner with kind `package`. Each edge gains `kind`, `match` (`exact` when any supporting link is exact, else `candidate`), and `evidence` (repository, file, line, detail). Same-repository links make no edge.
  - It writes `contracts.json` and `edges.json` atomically under `<workspace>/.pyra/intelligence/workspace/` (REQ-305, REQ-306).
  - Per-member errors become `Failure` entries (REQ-504).
- `EnsureEdges` loads the persisted edges, or builds and saves them when they are absent, corrupt (with a warning), or a rebuild is requested. `workspace status` and `workspace rules` call it and then `Analyze(edges)` (REQ-401).
- `Manifest.Validate` keeps a member whose directory no longer exists, confined lexically to the root, so an unavailable member never stops the manifest loading (OKF-1S8PK4X03JRA REQ-1004).
- The new `pyra workspace check [--json|--sarif] [--rebuild] [--strict]` exits 1 on any violation (including edges supported only by candidate links) or cycle, and 0 otherwise; `--strict` also fails on an unavailable member. SARIF uses rule IDs `workspace-forbidden-edge`, `workspace-cycle`, and `workspace-member-unavailable`, with locations at the first evidence line, made workspace-relative (REQ-402–REQ-404).
- The new `pyra workspace breaking --repo <member> --base <rev> [--head <rev>] [--spec <path>] [--strict]` validates both revisions (no leading `-`, ranges, or whitespace) and reads each document with `git show <rev>:<path>`. The default head is the working tree. Without `--spec` it compares every OpenAPI document the member has at head or at base. It attaches the consumers linked to each affected operation by linking a provider synthesized from the base operation against the current consumers, so a removed operation still finds its callers. It exits 1 on a breaking change, or with `--strict` on an uncertain comparison (REQ-601–REQ-606).
- The new `pyra workspace scan` rebuilds the data and summarizes providers, consumers, links, unmatched reasons, and edges, and `pyra workspace diagnostics` lists unavailable members, extraction diagnostics, and unmatched consumers.
- `CrossRepoBlast(ctx, manifest, target, req, open)` resolves a target given as `member:path`, a member-relative file or directory, or an `http::` contract ID. It runs the member's own `get_blast_radius` (through `intelengine`), and joins that result with links whose provider file is the target or one of its dependents' files. It returns the consumers in other members, attributed to their repository (REQ-501).

**MCP**

The tool specs for `get_blast_radius`, `get_conformance`, `get_architecture`, `list_repos`, and `search_codebase` are marked `Workspace` and gain `repo`. `workspace.CallTool` routes them for both the stdio MCP server and HTTP `/mcp`, opening members through an injected opener (`newIntelRepository`, so members get the analysis engines):

- An omitted `repo`, or the served repository's own name without a workspace, runs the tool on the served repository.
- A member name runs the tool on that member.
- `all` computes the cross-repository result: `CrossRepoBlast`, `Analyze` violations and cycles (`get_conformance`), the edges with evidence (`get_architecture`), member availability (`list_repos`), or a `Federation` search (`search_codebase`). The `_meta.evidence_basis` is `workspace`.

`QueryItem` gains `repository`, and every item of a workspace-capable tool carries it. Member failures are reported with the other members' results (REQ-502–REQ-504, REQ-405).

**Documentation (REQ-701–REQ-706)**

The documentation updates are:

- README: rewrite the Multi-repository workspaces section with the extraction matrix, link semantics, `check` with a GitHub Actions step, and `breaking`.
- ARCHITECTURE: an `internal/contracts` row, the updated `internal/workspace` row, and a "Contract linking" data-flow subsection.
- The ledger updates and a regenerated `docs/repowise-parity.md`.
- Release notes.
- A clean-room entry.

### Data Models

| File | Schema |
|---|---|
| `.pyra/intelligence/workspace/contracts.json` | `{schema_version:1, revision_by_repo:{}, contracts:[Contract], links:[Link]}` |
| `.pyra/intelligence/workspace/edges.json` | `{schema_version:1, edges:[{from,to,kind:"http"\|"package",evidence:[…]}], failures:[…]}` |
| Workspace manifest | optional `service_bases: {provider repo: [prefix…]}`; a missing member directory is kept and reported as unavailable |
| `workspace.Edge` | adds `kind`, `match`, `evidence` (additive) |
| `intelligence.QueryItem` | adds `repository` (additive) |

### Error Handling

- **A member is missing, has no snapshot, or fails extraction.** It gets a `Failure` entry. The other members link normally, and `check` reports the failure without failing on it unless `--strict` is given (REQ-504).
- **An OpenAPI parse error.** The comparison is `uncertain` and extraction records a diagnostic (REQ-606).
- **Consumers that cannot be resolved.** They are recorded with reasons and never guessed (REQ-204).
- **A persisted-file corruption.** The files are rebuilt from source with a warning.

### Testing Strategy

- **Unit tests.**
  - Table tests for `Normalize`.
  - Per-framework provider fixtures and per-client consumer fixtures, including `baseURL` instances and each unmatched reason.
  - Manifest reader fixtures.
  - `CompareOpenAPI` cases for each finding type, `$ref` following, and `uncertain`.
- **End-to-end.** A two-member fixture, a Go chi provider with OpenAPI and a TypeScript axios consumer, is built in `TestMain`. It asserts exact and candidate links, unmatched reasons, package edges, `status` violations, `check` exit codes 1 and 0, SARIF output, cross-repository blast radius with repository attribution, `breaking` findings with linked consumers, and a member-unavailable partial result.
- **Invariants.** Gate goldens byte-compared, a double-run diff of `contracts.json`/`edges.json`, a no-network helper, a check that nothing is written under a Canon root, and a boundary test for `internal/contracts`.
- **Ledger.** `workspace`, `workspace check`, `workspace scan`, `workspace diagnostics`, and `get_conformance` each name their own contract test, and the CLI Annex B smoke test probes the new commands.

## Constraints

- Only static literals and declared schemas produce links. Nothing is guessed.
- No Maven, npm, or pip resolution, and no network access.
- `workspace check` stays independent of `pyra gate`.
- No change to `internal/canon/`.
- Clean-room extractor authorship.

## Rationale

- **Literal-only consumer resolution.** Every link can be verified by reading two lines of code, and anything dynamic is visible as unmatched rather than silently dropped.
- **Labelling `candidate` rather than refusing.** Mount prefixes defined in another file are common. Showing them as candidates keeps them useful without overstating certainty.
- **A separate `check` command rather than a gate rule.** OKF-1S8PK4X03JRA REQ-103 and REQ-109 keep new findings out of the gate. CI can still block on `check`.

## Alternatives

- **Runtime or trace-based contract discovery.** Rejected. It is not offline or deterministic.
- **Full JSON-Schema diffing of OpenAPI.** Deferred to the nice-to-have directional comparison.
- **Topic and gRPC contracts in this slice.** These are Should items and are not implemented. The `Contract` ID scheme (`grpc::`, `topic::`) is reserved so they add no schema change. Of the Should-have commands, `workspace scan` and `workspace diagnostics` are implemented and `workspace set-default` is not.
- **Reading each member's snapshot file list.** Replaced by walking the member's files, so extraction does not depend on a member having a snapshot.

## Accessibility

Text output lists findings with word labels (`exact`, `candidate`, `uncertain`). SARIF gives CI tools accessible annotations.

## Style Guidance

Extractors are one file per framework family. Queries carry provenance headers. Output is sorted with stable tie-breaks.

## Open Questions

1. Should `service_bases` also accept environment-specific hosts (for example `https://api.example.com`), stripped before matching? (Not implemented.)
2. Should `workspace check --strict` be the default in CI examples? (Undecided; the README example uses `--rebuild` without `--strict`.)

## Related Requirements

- OKF-1S8PK4X03JRA
- OKF-27TJ9XVBF6DY
- OKF-9S2QKMXCJ897
- OKF-N3GWW3KZRC56
- OKF-SGZ2E6T4HZZM

