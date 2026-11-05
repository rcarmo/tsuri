# Test and evidence contract

Scenarios, assertion maps and evidence records are rewritten from the specification in phase M9 of the [implementation plan](../docs/IMPLEMENTATION.md). This page states the rules they follow.

## Scenario runs

`tests/bdd` runs `specs/features` through Godog in strict mode, behind the `bdd` build tag. Undefined, pending and skipped steps fail the run, and so does a tag expression that selects no scenario. Godog separates alternative tags with commas:

```sh
make bdd BDD_TAGS=@SC-005,@SC-026
```

`tests/clidriver` owns the shared SC-014, SC-019 and SC-020 callbacks registered by the root suite. Its focused runner executes those same root scenarios without compiling unrelated BDD drivers:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/clidriver TEST_RUN=.
```

`tests/publishdriver` shares the root SC-007/008/012/013/018 callbacks. The incremental fixture has a descriptor-routed unchanged leaf owned by `b`; the edit preserves its bytes and IDs with no upload or host write. Presentation-only input yields an unchanged plan and a successful, receipt-free publication with zero host calls and no private/hosted byte changes. The separate application checkpoint requires verification. Twenty-three untagged sensitivity cases use actual durable observations, including zero byte, pointer and object write counters.

Native SC-007/SC-026 posting-delta continuations prepare 400 documents with canonically chunked repeated body terms and then change one title. They require the identical body root and reused posting descriptors, reject canonical stale-weight/wrong-field trees after valid envelope/private proof, and reject a missing reachable reused chunk before host I/O. Repair completes on the same store. Orphan posting objects, missing additions and erased releases pass contextual prerequisites but fail exact global delta checks. Every rejected publication returns no receipt, invokes no host method and preserves private bytes. Existing canonical private/public/native forgery matrices remain mandatory.

The protocol scenarios verify failed-upload retry ordering, guarded uncertain head reconciliation, blocking foreign-head conflicts and receipt rejection. A smoke failure survives store reopening; recovery discards the in-memory plan and returns a verified receipt without promotion. Commit is separate. Rollback changes only the guarded head, preserves private objects and refuses a foreign head. Thirty untagged synthetic sensitivity cases check the same observation predicates as the durable scenarios.

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/publishdriver TEST_RUN=.
```

`tests/querydriver` shares the root SC-005, SC-009, SC-010, SC-011, SC-021, SC-026, SC-027 and SC-030 callbacks. SC-005 installs seven independent malformed-object goldens, runs Query/Data with default caching and retention disabled, checks exact typed paths/codes and failure stages, and retries on the same engines. Its duplicate-membership fixture has 4,096 live holders so the canonical builder emits a real member chunk. Seven actual-golden native cases and fifteen synthetic sensitivity cases run without the BDD tag. SC-009 preserves eight reviewed before/after requests and appends 4,096 deterministic routing words to the removed document. It proves sole-owner leaf omission, shared term/filter replacement, canonical non-empty staging, live queries/data and exact public closure releases. Eighteen untagged synthetic checker sensitivity cases complement the actual durable BDD execution. SC-010 uses descriptor-derived retired paths, retained lazy reads, expiry refresh and independent public/private closure worklists. Its sixteen untagged sensitivity cases reject incorrect reads, publication observations, refresh order and GC lists; collection and completed retry execute against the durable store. SC-011 executes the unchanged five-step differential sequence with verified publication/commit, thirteen independent request vectors, live profile/field totals and durable ID/quarantine checks. Sixteen untagged sensitivity cases reject altered results, scores, statistics and registry observations. SC-021 runs the unchanged eight-page, 27-query surface/phrase/ranking corpus and validates lazy body highlights through UTF-8 and UTF-16 coordinates. SC-027 uses verified durable publication, reviewed filter/sort vectors, descriptor-route locality and incremental/full-build equality. SC-030 builds its three-document fixture through `index.BuildGeneration` and checks compact results, owned references, exact data routes and pagination. Run these scenarios, including all seven SC-005 examples, with:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver TEST_RUN=.
```

SC-026's root callbacks cover deterministic forward/reversed builds and exports, independently walked exact closure, identical-export head preservation and all ten unchanged ranking vectors. Its separate 8,192-word locality fixture has at least three term leaves: a cold query reads only its term route, while Data reads exactly one fragment through the manifest page table with retention disabled. One native actual-fixture case and twenty synthetic sensitivity cases run untagged. These five root bindings are separate from the sixteen native continuations. Request continuations bind canonical object/matcher ownership and explicit teardown, query admission preserved across fragment failure, exact data refresh checkpoints and a zero-allocation warmed lookup with two polls and one contextual check. The snapshot continuation binds the exact expiry boundary, failed-refresh object identity and monotonic supply tokens. Streamed prefix continuation uses32 handwritten positions for IDs7 and4294967295, exact canonical term routes and atomic last-leaf failure without retained work. Contextual route continuation covers independent exact/range/Unicode-prefix and sparse numeric oracles, parent metadata copies, maximum depth, range gaps and ownership/failure cleanup. Mixed-storage continuations use 2,400 documents with chunked common words and an inline rare word; exact, prefix and phrase requests check independent sparse IDs, positions, weights and complete-unit DF scores across direct/staged cache budgets. Canonical posting routes cover IDs0/7/4294967295 and exact independent interval paths. Pending and resident chunks reject wrong analyser, profile, field, key, descriptor and parent context without refetching. Late posting-chunk corruption returns no partial matching or retained work. Whole-generation verification checks missing/corrupt late chunks and a complete repaired retry. Posting assembly expands an independent occurrence oracle over 2,400 documents with IDs0/7/4294967295, duplicate input occurrences, three local surfaces and all origin/kind/variant flags. Canonical verification, reversed/concurrent exact bytes, independent edit/release comparison and retained distant chunks are required alongside inline-boundary, invalid-input and bounded-edit tests.

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver TEST_RUN=TestIndex
```

The SC-029 input/emission prefix shares thirteen root callbacks through `InitialiseFields`. It preserves handwritten Unicode/token vectors and field-local occurrences, validates canonical manifests and sparse statistics, and checks typed failures without partial output. Nine synthetic sensitivity cases and one actual native fixture run untagged. `TestFieldInputScenario` executes exactly this prefix and labels it as a partial slice; the rest of SC-029 has separate incremental, storage and allocation acceptance.

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver TEST_RUN=TestField
```

The SC-029 durable-state slice shares two callbacks through `InitialiseFieldCheckpoint`. It reopens saved plans, compares exact exports, rejects corrupt dependencies and false deltas, and checks stale candidate conflicts. Configured emission covers verified publication/Commit, zero-write no-op input, stable IDs, complete-build equivalence and complete-input selection changes. Two actual native fixtures and eight synthetic sensitivity cases run untagged. `TestFieldCheckpointScenario` executes these two root steps only.

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldCheckpoint|TestFieldSelection'
```

The field-delivery slice shares two callbacks through `InitialiseFieldDelivery`. It checks exact paged totals and facets, handwritten body/title coordinates, independent reference ownership, no eager values/fragment reads, and exact deep closure. The disposable host uses native verification and verified commit, checks every public byte against independent reachability, and resolves title/metadata results lazily. Two native fixtures and 24 synthetic sensitivity cases run untagged. `TestFieldDeliveryScenario` executes only these two root steps:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldDelivery|TestFieldPageFixture|TestFieldHostFixture'
```

The field-update slice shares four callbacks through `InitialiseFieldUpdate`. Real durable candidates preserve the committed parent, public bytes and caller input. They check Portuguese profile reuse, one-document analysis, unchanged holder fingerprints, unchanged body rows in the shared terms tree with no installed body posting chunks, independent sparse statistics and exact complete-generation manifest bytes. Four native fixtures and 35 synthetic sensitivity cases run untagged; `CheckPlan` validates every candidate. `TestFieldUpdateScenario` executes only these four root steps:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldUpdate'
```

The direct posting-reuse callback uses `InitialiseFieldReuse` and `index.EditTerms` on 4096 independently specified `heron` holders. It checks every local posting, exact added/released objects against a full build, preserved distant chunks and unchanged caller/parent bytes. Its native fixture and 15 synthetic sensitivity checks run untagged; `TestFieldReuseScenario` executes this one root step:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldReuse'
```

The durable posting/lexical reuse callbacks use `InitialiseFieldPrepareReuse` after native verified publication, receipt commit and store reopening. The 4096-document fixture swaps one body's `heron`/`marsh` positions and preserves at least two posting chunks per key. The lexical fixture has 8192 explicit padding words, at least three actual term leaves and at least two retained leaves. Both compare every posting against independent vectors, match the full-generation manifest and exact public closure delta, verify the actual parent-plus-delta closure, and preserve committed, hosted, parent-object and caller bytes. Two native fixtures and 50 synthetic mismatch cases run untagged. The focused runner executes these two root steps:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldPrepare'
```

The private snapshot callbacks use `InitialiseFieldSnapshot` after two verified publications and a third prepared generation. They check independently read pointer snapshots, decoded plans and private documents against 13 mutation categories, retained roots and a quarantined ID. Pointer and handoff JSON retain their exact canonical bytes; original plans and all private/public files remain unchanged. Two native fixtures and 39 synthetic mismatch cases run untagged. `TestSavedPlanRoundTrip` and `TestStateModels` supply additional native witnesses.

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/querydriver \
  TEST_RUN='TestFieldSnapshot'
```

`TestFieldRankScenario` executes three canonical ranking predicates: two-field single-clause 10,000-document ranking, sparse conjunction and sparse cross-field ranking. Native JSON admission requires each named test to run and pass. Matching fixtures are prepared outside the allocation measurement; canonical intersection, selection, scoring and owned result materialisation stay inside it. Full field acceptance and the remaining native continuations still need review.

The surface driver's seven expectation-mismatch checks require named failures for incorrect URLs, missing empty responses, totals, ordering, highlights and missing highlighted/ranked responses. These and the filter driver's seven expectation-mismatch checks also run without the `bdd` tag during `make test`. They require named failures for altered field records, URLs, totals, facets, whole-profile counts, post-update counts and complete-build roots.

`tests/formatdriver` shares all ten SC-025 assertions with the root suite. Its focused runner uses all 95 independent codec fixtures across 13 kinds, exact CBOR digests, handwritten provenance, context errors, encoder rejection and sequential/concurrent ownership checks:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/formatdriver TEST_RUN=.
```

Ten native expectation-mismatch cases and boundary/ownership checks also run without the `bdd` tag. Source binding and focused codec checks do not establish complete publication or release acceptance.

The SC-026 retained-generation continuation uses two verified chunked publications, an independent complete generation with retained IDs and exact exported bytes. Its old reader retains query and lazy-data access inside retention. Independent public/private membership closures and private inventory determine exact GC worklists under TSURI-008; collection preserves reused posting chunks and the complete current closure. The expired reader refreshes before querying and rejects its old reference without data I/O. Seven required native tests also retain complete replacement, configuration rebuild, no-op storage and profile-move checks. These focused witnesses do not create release outcomes.

`tests/releasedriver` shares the root SC-017 callbacks. Its synthetic reports exercise the release validator without asserting that this repository has release evidence:

```sh
make test-focused CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' TEST_PKGS=./tests/releasedriver TEST_RUN=.
```

Worker lifecycle component checks can run independently of the full BDD package:

```sh
PLAYWRIGHT_BROWSERS_PATH=/workspace/bin/pw-browsers make test-focused \
  GO='go -C tests/bdd' CGO_ENABLED=1 GOFLAGS='-race -tags=bdd' \
  TEST_PKGS='browser_test.go reactor_stub_test.go worker_lifecycle_test.go temp_test.go' \
  TEST_RUN=TestWorkerLifecycle
```

These 23 Chromium cases use source JS and a scalar reactor fixture. They are not real-WASM, network or performance acceptance; SC-006's real-WASM callback remains mandatory.

The CLI and embedding subprocesses build with Cgo disabled and race instrumentation disabled, even when their parent tests use the race detector. Direct focused invocation re-enters the scoped harness. This focused run does not replace the complete BDD gate.

`make bdd` and `make verify` fail until every release-required scenario is bound and passes.

Suites:

- Go BDD with stable scenario IDs;
- browser request, parity and safe-rendering checks in Chromium, Firefox and WebKit;
- native/browser and incremental/full-build differential tests;
- codec fuzz smoke;
- fault injection for preparation, publication and recovery;
- cross-builds, reported separately from execution on each platform.

Set `PLAYWRIGHT_BROWSERS_PATH=/workspace/bin/pw-browsers` on this host, or the installed browser location elsewhere.

## Native tests

`make test` and `make test-focused` use `TEST_TIMEOUT=30m` per Go package; override it for slower storage. A timeout is a failed gate. Run a single subtest with:

```sh
make test-focused TEST_PKGS=./tree TEST_RUN='^TestEditMatchesRebuild$$' TEST_TIMEOUT=30m
```

Make consumes dollar signs, so use `$$` for a literal regex end anchor. A run reporting `[no tests to run]` is invalid evidence. Race checks use `CGO_ENABLED=1`; ordinary indexing remains CGO-free.

## What each run records

Source commit and dirty state, command and exit status, OS and architecture, Go, browser and client versions, fixture digests, requirement, scenario and assertion IDs, pass/fail/skip/undefined counts, and the relevant decoded results or request traces. Source-derived fixtures are kept distinct from runtime observations.

Keep full logs bounded under the `logs/` directory from `tools/workpaths.sh` or in CI artefacts. Retain compact reviewed evidence and hashes. Empty or skipped suites, compilation and seed scans are not behavioural execution. The external adapter profile is excluded from standalone gates.

## Assertion maps

[`assertion-drivers.json`](assertion-drivers.json) and [`assertion-execution.json`](assertion-execution.json) map every catalogue assertion ID to the BDD steps or named native tests that observe it. A mapping is not an execution receipt: record results only after the named drivers run without skips or missing selections. `make assertion-driver-test` guards the maps and runs inside `make check`. The capture contract is in [TSURI-014](../docs/spec/TSURI-014-release-evidence.md#assertion-execution-capture).

## Evidence records

`tests/evidence/<scenario>.json` uses schema `tsuri-evidence-v1`. Each record lists runs at full commit hashes from clean trees, with command, exit code, OS and architecture, Go and runner versions, fixture SHA-256 digests, assertion results and step counts. `internal/evidence` checks every record during `make test`:

- a failed run must precede a passed run;
- a failed run must fail a named assertion, with no undefined or pending steps;
- a passed run must have exit code 0 and only passed steps and assertions;
- the latest passed run's fixture digests must match the current files, so a changed fixture invalidates the record until the scenario runs again.

Kept analysis and extraction code may use labelled regression replays under the [regression-evidence decision](../docs/decisions/inherited-regression-evidence.md) until M9. Everything else is red-first.

Evidence records do not mark a requirement verified. `make release-check` validates a `tsuri-release-report-v1` report at `tests/release-report.json` (or `RELEASE_REPORT`) against [TSURI-014](../docs/spec/TSURI-014-release-evidence.md): complete scenario and assertion mappings, a clean current revision, fixture identities, required runtimes and eight passing suite receipts. Missing reports and stale evidence fail.

## Browser diagnostics

`make jspi-lifecycle TSURI_TEST_WORKER_PATH=/absolute/worker.js` tests a worker against asynchronous scalar-export fixtures: queue and handle ownership while exports are suspended, asynchronous failures, terminal transitions and recovery. Fixture timings do not measure real WASM allocations or browser performance.

`make jspi-parity TSURI_TEST_CLIENT_DIR=/absolute/assets BROWSER_TAGS='@SC-003,@SC-004,@SC-006'` runs the browser scenarios against digest-verified diagnostic assets instead of the embedded ones. Results are diagnostic, not release evidence.
