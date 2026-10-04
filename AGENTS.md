# Repository guide for agents

Tsuri is a standalone Go indexing library, CLI and browser search project. Read the relevant contract before editing. Source and documentation must remain suitable for public release even while the Gitea repository is private.

## Read first

| Work | Source |
|---|---|
| Scope, invariants, architecture and acceptance | [docs/SPEC.md](docs/SPEC.md) |
| Current implementation sequence and blockers | [docs/IMPLEMENTATION.md](docs/IMPLEMENTATION.md) |
| Detailed contracts and decisions | [docs/spec/README.md](docs/spec/README.md), [docs/adr/README.md](docs/adr/README.md) |
| Scenario inventory | [specs/README.md](specs/README.md), [seed mappings](specs/tsuri-traceability-seed.json) |
| Contribution and evidence rules | [CONTRIBUTING.md](CONTRIBUTING.md), [tests/README.md](tests/README.md) |
| All documentation, comments and commit messages | [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) |
| Upstream reuse | [NOTICE](NOTICE), [testdata/README.md](testdata/README.md) |

## Spec → Gherkin → tests → evidence

For every vertical slice:

1. Refine `TSURI-*` requirements in the spec: observable outcomes, examples, failure behaviour, compatibility and measurable criteria. Mark proposals explicitly. Resolve contradictions before code.
2. Add or refine Gherkin with stable `SC-*` IDs and requirement tags. Preserve existing IDs when splitting files; assign new IDs to focused cases. Include negative cases and concrete expected results.
3. Bind to executable CLI/library/browser drivers. Run the case red before implementing the behaviour; preserve why it failed. Missing runner code or undefined steps are blockers, not meaningful behavioural red evidence.
4. Implement the smallest complete slice, then run the same case green. Add unit, regression, property and fuzz coverage as relevant. Independently reviewed golden vectors are required; cross-runtime agreement alone can reproduce a shared bug.
5. Record exact source revision, command, environment/toolchain/runtime versions, fixture hashes, assertion IDs and pass/fail/skip counts. Update the active traceability report. Compilation, registered steps and scenario text cannot satisfy behavioural acceptance.

Seed checking is development tooling only. The initial checker accepts only planning seeds; introduce a versioned active traceability schema and checker when executable evidence starts, preserving the original seed history. Do not mark seeds verified or weaken validation to turn CI green. `make verify` must reject missing, undefined, pending, skipped or unlinked release-required behaviour and missing runtime evidence. Implemented slices can pass while the complete release gate remains red.

The external consumer profile (`TSURI-011`, `SC-015`) is excluded from standalone release gates. Test the generic consumer contract using public synthetic fixtures; consumers own their adapter tests.

## Package boundaries and reuse

- Search existing packages before adding a helper, parser or utility. Extend the owning package rather than copying logic or creating a catch-all utility package.
- Keep analysis and query semantics shared where possible; the query dependency graph excludes filesystem/network operations, HTML parsing, database drivers and hosting adapters.
- `analysis`, `index`, `query`, `format`, `build` and `state` reserve responsibilities, not frozen public APIs. Prefer narrow explicit interfaces over speculative abstraction.
- Ordinary index generation must build with `CGO_ENABLED=0`. Do not introduce runtime Pagefind/Rust/Node subprocesses, Cgo or FFI.
- Go/WASM is preferred only if measured browser budgets permit it. TinyGo and TypeScript need documented decisions and the same independent expected results. Do not add a Rust query fork.
- Keep canonical display spans, retrieval keys, surface occurrences, weights and positions distinct. English/Portuguese fixtures come first; unsupported languages must be explicit.
- Use mature dependencies where suitable; pin versions and licences. Commit generated stemmers with provenance; regeneration tooling must stay out of ordinary Go builds.

## Index and publication safety

- New manifests contain only live segments. Never publish tombstones, deletion-delta segments or empty deletion objects.
- Persist stable source identities/document IDs and partition rules. Reuse unaffected immutable objects; no-op search changes must not rewrite the head.
- Infer directory removals only after an explicitly complete successful scan. Reject unsafe paths, source/state/output overlap, and partial-scan deletion.
- Upload/verify dependencies, then immutable manifest, then conditionally switch the mutable head. Keep a durable private journal and reconcile uncertain responses.
- A visible but unverified candidate blocks further publication until verified promotion or reconciled rollback. Search-head rollback does not restore mutable site pages.
- Full export must materialise and verify the whole live closure at an empty destination. An incremental bundle is not a full export.
- State, credentials, source fingerprints, receipts, deletion inventories and GC plans are private. Validate decoding limits and untrusted HTML/URLs. GC requires retained-manifest reachability and retention checks.
- Obtain explicit approval before production deployment, public release, credential changes or destructive cleanup.

## Build and tests

Use Make targets. Minimum Go is 1.27.1 from `go.mod`; prefer a compatible patched toolchain. Check disk capacity before `GOTOOLCHAIN` downloads. Use Bun for maintainer TypeScript/browser tooling when needed; do not make it an end-user indexing dependency.

```sh
make check         # scaffold/available unit checks only
make spec-check    # planning-seed integrity only
make verify        # full acceptance gate; initially fails intentionally
```

Keep missing suites visibly blocked until wired to real tests. Never hide skipped scenarios, auto-regenerate goldens to match broken output, or describe cross-compilation as platform execution. Run relevant browser and HTTP fault-injection suites for client/publication changes; unit tests alone do not establish those contracts. Finish with `git diff --check` and a report distinguishing passed, failed, not run and blocked.

## Git workflow

- Work on `master` unless instructed otherwise. Inspect `git status --short` before editing or pulling.
- Pull with `git pull --no-rebase`; never rebase or force-push. Merge remote work before pushing; preserve unrelated edits.
- Commit as `Rui Carmo <rui.carmo@gmail.com>`.
- Make small commits with one observable purpose, matching tests and documentation. Record red/green evidence against identifiable revisions.
- Do not commit binaries, generated indexes, databases/WAL files, local receipts, secrets, browser caches, profiles or large corpora. Small reviewed golden fixtures are allowed with provenance.
- Do not change repository visibility or publish release tags without approval. Keep forge configuration separate from portable build/test scripts.

## Documentation and reporting

Read and follow [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) before writing documentation, comments or commit messages. Use concise factual English and British spelling. Lead with the result; distinguish specified, implemented, tested and measured. Avoid inflated claims, boilerplate and internal project history. Update contracts before implementation and document intentional semantic changes. Report blockers with exact commands, revisions and affected gates. Never print secrets or include them in URLs; use secure environment injection or credential helpers.
