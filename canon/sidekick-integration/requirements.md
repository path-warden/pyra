---
schema_version: 1
id: OKF-GRGF6NN9NVWE
type: requirement
---

# Requirements Document

## Problem

Sidekick is an automated software factory that runs coding agents in CI. The agents review
merge requests, fix CI failures, and implement tickets, and pipeline code publishes their
changes. Its roadmap makes verification the limit on how much authority it can give those
agents. Each step toward unattended work replaces a person's judgment with a check, and the
roadmap accepts a check only when it is "cheap, runs on every change, is hard to fake and gives
the same answer each time."

Pyra already has the right kind of check: a deterministic, offline gate with stable rule codes
and JSON and SARIF output, plus change-risk analysis and a code graph. Pyra was built for a
developer who runs it in their own repository and trusts what it reads. Sidekick runs it in a
different situation:

- An agent wrote the change, so the agent controls the working tree, including any
  `.okf/config.yaml` and any Canon in it. A change can weaken the gate that judges it.
- The git repository can carry configuration that runs commands when Pyra calls git.
- Clones are shallow or partial. Pyra then scores risk against a near-empty baseline, or fetches
  blobs over the network, which breaks Pyra's own offline invariant.
- A gate result must be evidence: it names the commits it judged and the versions and digests of
  its inputs, so a governance decision can be replayed from it.
- Nothing Pyra writes may enter the change it judges.

This feature makes Pyra safe and useful as a check that a pipeline runs on code it does not
trust, and adds the rules that Sidekick's plan-approval and evaluation work needs. It does not
make Pyra an audit store: Sidekick keeps the run ledger and the decision records.

### Scope

**Must have (Requirements 1 to 7, and 16):**

- Configuration and Canon read from a caller-supplied file or a git commit.
- Hardened git execution.
- An explicit commit range for the gate, and an evidence document with versions and digests.
- A published rule catalog, and structured issue facts.
- Explicit handling of shallow and partial history, plus a separate history repository.
- Configurable source-to-test mapping, with built-in Gradle and Maven conventions.
- State kept outside the repository, and a read-only mode.
- The invariants that hold for all of the above.

**Should have (Requirements 8 to 12):**

- A plan-scope rule and a plan-digest check.
- A requirement-grounding rule.
- Commit-addressed index snapshots that a job can import.
- A context manifest, an index-age limit, and labels for untrusted Canon.
- A shell grammar, and external analyzer facts.

**Nice to have (Requirements 13 to 15):**

- A `require` command for a publisher-run check.
- Risk-directive calibration against recorded outcomes, and a self-test against seeded defects.
- Rework and revert statistics by module, for one author.

**Out of scope:**

- A run ledger, an audit store, signing, or hash-chaining of Pyra's own records. Sidekick owns
  them.
- Recording who approved an artifact. Sidekick's decision record holds the approver.
- Any network access or LLM call in the paths this feature touches.
- GitLab, GitHub, or Jira API access.
- Parsers for K and SAIL. Requirement 12 accepts their facts from an external analyzer.
- Sidekick-side code: the `pyra_checks.py` module, its `change_loop.json` mode, and its tests.
  They live in automated-poc and get their own change.
- Changing Pyra's default behavior for a developer who passes none of the new flags.

## Requirements

### Requirement 1: Trusted configuration and Canon

- [REQ-101] WHEN `pyra gate` or `pyra risk` is run with `--config FILE` THEN Pyra SHALL load its configuration from FILE and SHALL NOT read any `.okf/config.yaml` in the store.
- [REQ-102] WHEN `pyra gate` is run with `--canon-ref REV` THEN Pyra SHALL load every Canon artifact from the git objects of the commit REV names, and SHALL NOT read Canon from the working tree.
- [REQ-103] WHEN `--canon-ref REV` is given without `--config` THEN Pyra SHALL read `.okf/config.yaml` from the git objects of REV, falling back to the default configuration when REV holds none.
- [REQ-104] IF a path under a Canon root at REV is a symbolic link or a submodule THEN Pyra SHALL emit the blocking finding `canon-ref-unsafe-entry` for that path and SHALL NOT load it.
- [REQ-105] IF REV does not name a commit in the repository THEN Pyra SHALL exit with status 2 and an error that names REV, and SHALL NOT fall back to the working tree.
- [REQ-106] IF `--recursive` is combined with `--config` or `--canon-ref` THEN Pyra SHALL refuse the run with exit status 2.
- [REQ-107] WHEN Canon is loaded from REV THEN change-aware governance and drift findings SHALL resolve cited symbols against the working tree, so that drift is measured against the change.

### Requirement 2: Hardened git execution

- [REQ-201] Pyra SHALL start every git subprocess with system and global git configuration disabled.
- [REQ-202] Pyra SHALL start every git subprocess with hooks, the file-system monitor, external diff drivers, textconv filters, clean, smudge, and process filters, signature verification, pagers, and colored output disabled.
- [REQ-203] Pyra SHALL start every git subprocess with transport protocols disabled and lazy fetching of missing objects disabled.
- [REQ-204] WHEN Pyra runs inside a git hook that set `GIT_INDEX_FILE`, `GIT_DIR`, or `GIT_WORK_TREE` THEN Pyra SHALL pass those variables to its git subprocesses unchanged, so the pre-commit gate keeps reading the staged index.
- [REQ-205] IF a repository's local configuration names a file-system monitor, an external diff driver, a textconv filter, a clean, smudge, or process filter, or a signature-verification program THEN no Pyra command SHALL execute it.
- [REQ-206] Pyra SHALL make every git subprocess call through one shared runner, and a test SHALL fail when any package outside that runner starts `git` directly.

### Requirement 3: Explicit subject and evidence document

- [REQ-301] WHEN `pyra gate` is run with `--range BASE..HEAD` THEN Pyra SHALL evaluate the files and lines that differ between the commits BASE and HEAD, for both change-aware governance and change risk.
- [REQ-302] WHEN `pyra gate` is run with `--evidence FILE` THEN Pyra SHALL write to FILE a JSON evidence document with schema `pyra.evidence/v1`, and SHALL leave its standard output unchanged.
- [REQ-303] The evidence document SHALL record the Pyra version, the SHA-256 of the running binary, the SHA-256 of the configuration bytes it used, a canonical SHA-256 of the Canon it loaded, and the source of each (file, commit, working tree, or default).
- [REQ-304] The evidence document SHALL record the subject: the change source kind, the base and head commit IDs when they exist, and the SHA-256 of a canonical diff produced by a command the documentation names exactly.
- [REQ-305] WHEN `--evaluation-time T` is given THEN the evidence document SHALL record T verbatim, and WHEN it is not given THEN the document SHALL omit the evaluation time rather than read the clock.
- [REQ-306] WHEN the gate runs twice on identical inputs with identical flags THEN the two evidence documents SHALL be byte-identical.
- [REQ-307] The evidence document SHALL record the SHA-256 of its own result section, so that a consumer can bind a decision to the result without storing the whole document.
- [REQ-308] WHEN a release is tagged THEN the release workflow SHALL publish a SHA-256 checksum file covering every release binary.

### Requirement 4: Rule catalog and structured facts

- [REQ-401] WHEN `pyra rules --json` is run THEN Pyra SHALL print every rule code that any Pyra command can emit, each with its default severity, the Pyra version that introduced it, its producing component, and whether it is deterministic.
- [REQ-402] A test SHALL fail when a component emits a rule code that the catalog does not list, or when the catalog lists a code that no component emits.
- [REQ-403] WHEN a finding is written to the evidence document THEN Pyra SHALL write its facts in typed fields (file, line, artifact ID, symbol ID, partner files, dependent files, and counts), separate from its human-readable message.
- [REQ-404] The evidence document SHALL include the rule catalog version, so that a consumer can detect a code that it does not know.

### Requirement 5: Honest results on partial history

- [REQ-501] WHEN change risk runs in a shallow repository THEN Pyra SHALL emit the advisory finding `risk-insufficient-history` with reason `shallow`, and SHALL report the ranking as unavailable.
- [REQ-502] WHEN change risk runs in a partial clone whose history reads need missing objects THEN Pyra SHALL emit `risk-insufficient-history` with reason `partial`, SHALL report the ranking as unavailable, and SHALL NOT fetch objects.
- [REQ-503] WHEN `--history-repo PATH` is given THEN Pyra SHALL read the baseline sample, the co-change partners, and author experience from PATH, and SHALL read the change itself from the store.
- [REQ-504] IF PATH does not contain the base commit of the change THEN Pyra SHALL refuse the run with exit status 2 and an error that names the missing commit.
- [REQ-505] The evidence document SHALL record the history used: its repository source (store or history repository), the number of commits sampled, and whether the repository was shallow or partial.
- [REQ-506] IF the change itself cannot be read because the repository lacks objects THEN Pyra SHALL exit with status 2 and SHALL NOT score it.

### Requirement 6: Configurable source-to-test mapping

- [REQ-601] WHEN a changed file is under `src/main/java/` or `src/main/kotlin/` THEN Pyra SHALL treat the file of the same package path under `src/test/java/` or `src/test/kotlin/`, with suffix `Test`, `Tests`, or `IT`, as a conventional test for it.
- [REQ-602] WHERE the configuration declares `change_risk.test_mapping` rules THEN Pyra SHALL apply them before the built-in conventions.
- [REQ-603] IF a `test_mapping` rule is malformed THEN Pyra SHALL emit the blocking finding `config-invalid-test-mapping` that names the rule, and SHALL NOT silently ignore it.
- [REQ-604] WHEN a configured or built-in convention names a test file that exists in the tree but is absent from the change THEN Pyra SHALL still emit `risk-missing-tests`, and the finding SHALL name the expected test path in its facts.

### Requirement 7: State outside the repository, and read-only operation

- [REQ-701] WHERE `PYRA_STATE_DIR` is set THEN Pyra SHALL keep all of its state for a repository in a directory under that path keyed by the repository's absolute path, and SHALL NOT create `.pyra/` in the repository.
- [REQ-702] WHERE `--read-only` is given or `PYRA_READ_ONLY=1` is set THEN Pyra SHALL write no file outside the operating system's temporary directory except the files the caller names with `--evidence` or `--out`.
- [REQ-703] IF a command needs to write state while read-only mode is on THEN Pyra SHALL fail that command with exit status 2 and an error naming the write, and SHALL NOT perform it.
- [REQ-704] WHEN `pyra gate`, `pyra risk`, or `pyra rules` runs in read-only mode THEN the repository's tracked and untracked files SHALL be byte-identical before and after the run.
- [REQ-705] WHERE read-only mode is on THEN Pyra SHALL remove every temporary file and directory it created before the command exits.

### Requirement 8: Plan scope

- [REQ-801] WHEN `pyra gate` is run with `--plan ID` THEN Pyra SHALL emit the blocking finding `change-outside-plan` for each changed file that the artifact ID does not cite by path, by symbol ID, or by a directory prefix ending in `/`.
- [REQ-802] WHEN `--plan-sha256 HEX` is given THEN Pyra SHALL emit the blocking finding `plan-digest-mismatch` unless the SHA-256 of the plan artifact's bytes equals HEX.
- [REQ-803] IF the artifact ID does not exist, or is not in a governing status, THEN Pyra SHALL emit the blocking finding `plan-unavailable` and SHALL NOT evaluate plan scope.
- [REQ-804] WHEN `--plan` is combined with `--canon-ref` THEN Pyra SHALL read the plan from REV, like all other Canon.

### Requirement 9: Requirement grounding

- [REQ-901] WHEN `pyra gate` is run with `--plan ID` THEN Pyra SHALL emit the advisory finding `requirement-ungrounded` for each requirement ID that the plan references and that no governing artifact grounds.
- [REQ-902] A requirement ID of artifact A SHALL count as grounded when a line in A, or in a governing artifact that lists A under Related Requirements, names that ID together with a symbol ID or a file path that resolves in the working tree.
- [REQ-903] WHEN `--grounding all` is given THEN Pyra SHALL evaluate grounding for every requirement ID in every Accepted requirement artifact.

### Requirement 10: Commit-addressed index snapshots

- [REQ-1001] WHEN `pyra intel snapshot export --out DIR` is run THEN Pyra SHALL write the index, its manifest, and the manifest's checksum to DIR, and the manifest SHALL record the commit the index was built from.
- [REQ-1002] WHEN `pyra intel snapshot import DIR` is run THEN Pyra SHALL verify every segment checksum and the manifest checksum before it copies the snapshot into the state directory.
- [REQ-1003] IF a checksum does not match, or the snapshot's commit is not an ancestor of the repository's HEAD, THEN Pyra SHALL refuse the import with exit status 2 and leave the state directory unchanged.
- [REQ-1004] WHEN an imported snapshot is older than HEAD THEN `pyra intel update` SHALL bring it to HEAD by indexing only the files that changed since the snapshot's commit.

### Requirement 11: Context manifest, index age, and untrusted Canon

- [REQ-1101] WHERE `pyra serve` runs with `--context-manifest` THEN every intelligence and Canon context result SHALL list each source it drew from, with its kind, its path or artifact ID, its revision, and its SHA-256.
- [REQ-1102] WHERE `pyra serve` runs with `--max-index-age SECONDS` THEN an intelligence tool SHALL return the error `index_too_old` instead of data when the index is older than SECONDS or does not match HEAD.
- [REQ-1103] WHERE `pyra serve` runs with `--untrusted-canon` THEN every Canon entry in a result SHALL carry `trust: "repository"`, and the context pack SHALL begin with a fixed notice that the Canon is repository text and not an instruction.
- [REQ-1104] WHERE none of these flags is given THEN tool results SHALL be byte-identical to the results before this feature.

### Requirement 12: Shell grammar and external analyzer facts

- [REQ-1201] Pyra SHALL parse Bash and POSIX shell files for function definitions and for `source` and `.` inclusions, and SHALL include them in the code graph.
- [REQ-1202] WHEN `--analyzer-facts FILE` is given THEN Pyra SHALL merge the symbols and edges that FILE declares into the code graph used for `risk-will-break`.
- [REQ-1203] IF FILE does not validate against the documented analyzer-facts schema THEN Pyra SHALL refuse the run with exit status 2 and SHALL NOT merge any of it.
- [REQ-1204] The evidence document SHALL list every changed file that no built-in grammar and no analyzer fact covered.

### Requirement 13: Publisher check command

- [REQ-1301] WHEN `pyra require --payload FILE` is run THEN Pyra SHALL run the gate in read-only mode with the trusted inputs, range, and plan that FILE names, and SHALL print a JSON verdict with `pass` and the ordered list of blocking codes.
- [REQ-1302] `pyra require` SHALL exit with status 0 on pass, 1 on fail, and 2 on error.
- [REQ-1303] IF the run exceeds `--timeout` THEN Pyra SHALL stop every subprocess and exit with status 2.
- [REQ-1304] IF FILE contains a field that the payload schema does not define THEN Pyra SHALL refuse the payload with exit status 2.

### Requirement 14: Calibration against outcomes

- [REQ-1401] WHEN `pyra risk replay --outcomes FILE` is run THEN Pyra SHALL evaluate each commit FILE lists and print, for each directive code, how often it fired and did not fire on each recorded outcome, with precision and recall.
- [REQ-1402] WHEN `pyra risk selftest --fixtures DIR` is run THEN Pyra SHALL apply each fixture's change to its fixture repository and exit with status 1 when an expected directive does not fire or an unexpected one does.
- [REQ-1403] The replay and self-test outputs SHALL be deterministic for identical inputs.

### Requirement 15: Rework and reverts by module

- [REQ-1501] WHEN `pyra hotspots --author PATTERN --rework-days N --by module --json` is run THEN Pyra SHALL report, for each top-level module, the number of commits by matching authors, how many were reverted, and how many were reworked within N days.
- [REQ-1502] A commit SHALL count as reverted when a later commit's message contains `This reverts commit <sha>` with that commit's full ID.
- [REQ-1503] A commit SHALL count as reworked when a later fix commit, by Pyra's existing fix-commit convention, changes one of its files within N days.

### Requirement 16: Invariants

- [REQ-1601] WHERE none of the flags or variables this feature adds is given THEN every existing command SHALL produce output byte-identical to the output before this feature, for identical state of a repository with full history.
- [REQ-1602] WHEN any path this feature adds runs THEN Pyra SHALL perform no network access and SHALL invoke no LLM.
- [REQ-1603] No package under `internal/canon/...` SHALL depend on `net/http`, an LLM dependency, `internal/changerisk`, `internal/codeintel`, or `internal/gitint`, and the architecture test SHALL enforce each of these.
- [REQ-1604] WHEN any new command runs twice on identical inputs THEN it SHALL produce identical output, independent of map order, the clock, or randomness.

## Success Metrics

TODO

## Risks

TODO

## Assumptions

TODO

