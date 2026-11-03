# Repository guide for agents

Tsuri is a standalone Go indexing library, CLI and browser search project. Read the relevant contract before editing. Source and documentation must remain suitable for public release even while the Gitea repository is private.

## Read first

| Work | Source |
|---|---|
| Scope, invariants, architecture and acceptance | [docs/SPEC.md](docs/SPEC.md) |
| Phased rewrite plan | [docs/IMPLEMENTATION.md](docs/IMPLEMENTATION.md) |
| Detailed contracts and decisions | [docs/spec/README.md](docs/spec/README.md), [docs/decisions/README.md](docs/decisions/README.md) |
| Scenario inventory | [specs/README.md](specs/README.md), [seed mappings](specs/tsuri-traceability-seed.json) |
| Contribution and evidence rules | [CONTRIBUTING.md](CONTRIBUTING.md), [tests/README.md](tests/README.md) |
| All documentation, comments and commit messages | [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) |
| Upstream reuse | [NOTICE](NOTICE), [testdata/README.md](testdata/README.md) |

## Spec → Gherkin → tests → evidence

For every vertical slice:

1. Refine `TSURI-*` requirements in the spec: observable outcomes, examples, failure behaviour and measurable criteria. Mark proposals explicitly. Resolve contradictions before code.
2. Add or refine Gherkin with stable `SC-*` IDs and requirement tags. Preserve existing IDs when splitting files; assign new IDs to focused cases. Include negative cases and concrete expected results.
3. Bind to executable CLI/library/browser drivers. Run the case red before implementing the behaviour; preserve why it failed. Missing runner code or undefined steps are blockers, not meaningful behavioural red evidence. Kept analysis and extraction code may use explicitly labelled replays under the [regression-evidence decision](docs/decisions/inherited-regression-evidence.md) until phase M9 replaces it; everything else is red-first.
4. Implement the smallest complete slice, then run the same case green. Add unit, regression, property and fuzz coverage as relevant. Independently reviewed golden vectors are required; cross-runtime agreement alone can reproduce a shared bug.
5. Record exact source revision, command, environment/toolchain/runtime versions, fixture hashes, assertion IDs and pass/fail/skip counts. Update the active traceability report. Compilation, registered steps and scenario text cannot satisfy behavioural acceptance.

Seed checking is development tooling only. Introduce a versioned traceability schema and checker when executable evidence starts. Do not mark seeds verified or weaken validation to turn CI green. `make verify` must reject missing, undefined, pending, skipped or unlinked release-required behaviour and missing runtime evidence. Implemented slices can pass while the complete release gate remains red.

The external consumer profile (`TSURI-011`, `SC-015`) is excluded from standalone release gates. Test the generic consumer contract using public synthetic fixtures; consumers own their adapter tests.

## Package boundaries and reuse

- Search existing packages before adding a helper, parser or utility. Extend the owning package rather than copying logic or creating a catch-all utility package.
- Keep analysis and query semantics shared where possible; the query dependency graph excludes filesystem/network operations, HTML parsing, database drivers and hosting adapters.
- Backwards compatibility is not a requirement. Maintain one current architecture, without dual asyncify/reactor runtimes, compatibility shims or legacy-format fallbacks. Replace obsolete paths; reject unsupported versions explicitly. Preserve required search semantics, integrity and publication safety; interfaces may change freely. This does not authorise destructive deletion of stored user data or a production deployment.
- `analysis`, `format`, `tree`, `index`, `state`, `build`, `publish` and `search` reserve responsibilities, not frozen public APIs. Every public and private collection is built with the shared `tree` code; do not add a second writer or layout. Prefer narrow explicit interfaces over speculative abstraction.
- Ordinary index generation must build with `CGO_ENABLED=0`. Do not introduce runtime Pagefind/Rust/Node subprocesses, Cgo or FFI.
- The browser runs the same Go core as the CLI ([browser runtime](docs/decisions/browser-runtime.md)). Any other runtime needs a decision record and the same independent expected results. Do not add a Rust query fork.
- Keep canonical display spans, retrieval keys, surface occurrences, weights and positions distinct. English/Portuguese fixtures come first; unsupported languages must be explicit.
- Use mature dependencies where suitable; pin versions and licences. Commit generated stemmers with provenance; regeneration tooling must stay out of ordinary Go builds.

## Index and publication safety

- Manifests contain only live data. Never publish tombstones, deletion deltas or empty deletion objects.
- Persist stable source identities and document IDs; a released ID is quarantined while any retained generation can reference it. An incremental update must be byte-identical to a full rebuild of the same live set. Reuse unaffected immutable objects; no-op changes must not rewrite the head.
- Infer directory removals only after an explicitly complete successful scan. Reject unsafe paths, source/state/output overlap, and partial-scan deletion.
- Upload/verify dependencies, then immutable manifest, then conditionally switch the mutable head. Keep a durable private journal and reconcile uncertain responses.
- A visible but unverified candidate blocks further publication until verified promotion or reconciled rollback. Search-head rollback does not restore mutable site pages.
- Full export must materialise and verify the whole live closure at an empty destination. An incremental bundle is not a full export.
- State, credentials, source fingerprints, receipts, deletion inventories and GC plans are private. Validate decoding limits and untrusted HTML/URLs. GC requires retained-manifest reachability and retention checks.
- Obtain explicit approval before production deployment, public release, credential changes or destructive cleanup.

## Reproducible caches and temporary files

All maintainer scratch, generated diagnostics and reproducible caches belong under `<base>/tsuri/worktrees/<stable-key>/`, never project-local `.artifacts/`, `.cache/` or ad-hoc trees. `tools/workpaths.sh` chooses base in this order: explicit `WORKSPACE_TMP_BASE`; in CI, `RUNNER_TEMP`, inherited `TMPDIR`, then system `/tmp`; locally, usable `/workspace/tmp`, then inherited `TMPDIR`, then system `/tmp`. CI flags unset, empty, `0` or `false` select local mode. The worktree key is POSIX `cksum` of the absolute checkout path. Capture inherited `TMPDIR` in `TSURI_INHERITED_TMPDIR` before exporting redirected paths to avoid recursive nesting. Make and direct client/BDD tooling share the resolver; `make cache-policy-test` checks fallbacks. Stable subdirectories are `cache/` (Go build/module, TinyGo, XDG and Bun caches), `build/` (executables/profiles), `tests/` (`TMPDIR`, Go test/Chromium temporary data), `logs/` and `runs/` (unique diagnostic runs/reports). Use Make targets, which create these directories and export `GOCACHE`, `GOMODCACHE`, `TINYGOCACHE`, `XDG_CACHE_HOME`, `BUN_INSTALL_CACHE_DIR`, `TMPDIR`, `TSURI_BUILD_DIR` and `TSURI_TMP_ROOT`. Direct commands must use the same environment. Explicit `PROFILE_DIR`/`BENCH_REPORT` overrides must remain under this root.

`tools/run-harness.sh` owns predictable `build/harness-<name>-<slot>` or `tests/harness-<name>-<slot>` scratch. It holds `runs/locks/<name>-<slot>.lock` across the command and its descendants. Normal/failing/signal exits remove only that slot; the next invocation reclaims a stale slot only after acquiring its lock. Concurrent diagnostics use bounded alternate slots; client builds, profiles and benchmark report writers reject concurrent invocation instead of overwriting shared outputs. Make wraps native tests, BDD/browser suites, profiles and client builds; direct BDD/client invocations re-enter the same harness. Profile executables and raw captures are disposable: delete both after analysis; retain concise findings and measured results. `make harness-cleanup-test` checks success, failure, TERM, SIGKILL stale recovery, repeat-path reuse, concurrent ownership and preservation of caches/reports. Never delete a lock file while it may be held. Keep concise analysed results, non-profiling checkpoints and bounded useful logs; delete analysed raw captures, duplicate binaries and full disposable run copies. Abrupt termination may leave one locked slot until its descendants exit; do not reclaim it while in use.

The normal `make client` build requires TinyGo 0.44.0 (Go 1.27.1, LLVM 22.1.4) and Binaryen 131. `TINYGO` and `WASM_OPT` select installed executables; keep those installations outside disposable caches. Compiler output uses the client harness and `TINYGOCACHE` follows the scoped cache policy. Native builds use ordinary Go. `make client-browser-check` runs the focused browser scenarios and three-engine checks; complete root BDD and release gates are separate.

The optional `wasm-toolchain-build`, `wasm-toolchain-fixture` and `wasm-toolchain-benchmark` targets use `build/tinygo/` and `logs/tinygo-benchmark.json` under this root. `TOOLCHAIN_BUILD` and `TOOLCHAIN_REPORT` overrides must stay scoped here; `TINYGO` and `WASM_OPT` select installed executables, not scratch destinations. `TINYGOCACHE` follows the same cache policy. Compiler experiments never replace `client/dist` or constitute budget acceptance. See `client/README.md` for runtime and measurement caveats.

Installed browsers at `/workspace/bin/pw-browsers` when available (CI/absent-workspace installs use the scoped `cache/playwright` or an explicit runner-provided browser path), published client assets, immutable index generations, private journals and checked-in evidence are persistent outputs, not scratch. Destination-local temporary files used for atomic renames are publication transaction state, not maintainer scratch; keep them on the destination filesystem. Preserve existing active `.artifacts/` and their recorded paths/hashes until their consumers are checked; do not delete or blindly move them. New diagnostic runs must use the root above.

## Build and tests

Use Make targets. Minimum Go is 1.27.1 from `go.mod`; prefer a compatible patched toolchain. Check disk capacity before `GOTOOLCHAIN` downloads. Use Bun for maintainer TypeScript/browser tooling when needed; do not make it an end-user indexing dependency.

```sh
make check         # scaffold/available unit checks only
make spec-check    # planning-seed integrity only
make verify        # full acceptance gate; initially fails intentionally
```

Audit new and changed code and tests twice before execution. Profile CPU and allocations during pre-release testing, using representative repeated workloads and separating fixture setup from measured work. Use the findings to remove avoidable allocations while preserving ownership and correctness, then re-measure. Routine development tests do not collect profiles. Stable-fixture allocation assertions may run without raw captures. Record concise findings, commands, source identities and measured changes, then delete raw profiles and disposable analysis binaries after analysis.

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

## Profiling and tuning policy

- Profile and tune during pre-release testing, using representative workloads. Routine development tests run without profiling; do not attach CPU, heap, allocation or trace capture to every test run.
- During pre-release analysis, compare equivalent workloads, fix measured bottlenecks, and re-measure without weakening correctness or test coverage.
- After analysis, retain concise findings, commands, source/toolchain identities and measured before/after results. Delete raw profiling captures and their disposable analysis binaries once analysis is complete; do not retain raw captures indefinitely or treat them as permanent checkpoints.
- Keep profiling data in the project's documented disposable workspace paths, with the existing portable CI/absent-workspace fallback. Restrict cleanup to owned files and wait for processes using them to finish. Preserve source, user data and non-profiling evidence.
- If a Make target or harness forces profiling for ordinary tests, correct it before using it for routine development.
