# Test and evidence contract

`tests/bdd` runs `specs/features` through Godog in strict mode, behind the `bdd` build tag. Undefined, pending and skipped steps fail the run, and so does a tag expression that selects no scenario. Godog separates alternative tags with commas (`@SC-005,@SC-026`). `SC-002` (pinned extraction-profile fixture), `SC-028` (ordinary-client multi-block hot closure/fault recovery), `SC-029` (field-local plain-text analysis), `SC-005` (defective objects at query time), `SC-007` and `SC-008` (TSURI-007 incremental builds), `SC-012`, `SC-013` and `SC-018` (TSURI-007 publication against a local host with injected faults), `SC-023` (TSURI-002 extraction), `SC-024` (TSURI-003 and TSURI-004 analysis), `SC-025` (TSURI-005 object codec) and `SC-026` (TSURI-006 native build and query) are bound; the full `make bdd` run and `make verify` fail until the others are bound and pass.

Planned suites: Go BDD with stable scenario IDs; browser HTTP request and safe-rendering checks; native/selected-browser and full/incremental differential tests; codec fuzz smoke; fault injection for publication/recovery; cross-builds and actual platform execution reported separately.

For each run record source commit and dirty state, command/exit status, OS/architecture, Go/browser/client versions, fixture digests, requirement/scenario/assertion IDs, pass/fail/skip/undefined counts, and relevant decoded results/request traces. Preserve failing behavioural assertions and passing results for each slice. Source-derived fixtures are distinct from runtime observations.

Keep full logs bounded under the policy-scoped `logs/` directory from `tools/workpaths.sh` or CI artefacts. Retain compact reviewed evidence and hashes. Do not treat empty/skipped suites, compilation or seed scans as successful behavioural execution. The external adapter profile is excluded from standalone gates.

## Native test timeout

`make test` and `make test-focused` use `TEST_TIMEOUT=30m` per Go package. Override it explicitly for slower storage. Record-tree durability tests install thousands of immutable files and sync directory entries; Go's default ten-minute timeout can expire during the 10,000-record case. A timeout is a failed gate, not a pass.

To rerun only that subtest without repeating its completed 1,000-record sibling:

```sh
make test-focused TEST_PKGS=./state TEST_RUN='^TestRecordTreePathLocal/10000' TEST_TIMEOUT=30m
```

Make consumes dollar signs in variable values. Use `$$` for a literal regex end anchor inside `TEST_RUN`; a run reporting `[no tests to run]` is invalid evidence.

## Diagnostic candidate browser tests

`make jspi-lifecycle TSURI_TEST_WORKER_PATH=/absolute/worker.js` tests the selected, unmodified worker source against asynchronous scalar-export fixtures. It checks queue and handle ownership while exports are suspended, asynchronous failures, terminal transitions and ordinary-error recovery. Fixture timing and handle counts do not measure real WASM allocations or browser performance.

`make jspi-parity TSURI_TEST_CLIENT_DIR=/absolute/assets BROWSER_TAGS='@SC-003,@SC-004,@SC-006'` publishes digest-verified diagnostic assets for the existing browser scenarios. The `bdd jspi` build tags select the override; normal targets still use embedded assets. Each candidate publication logs the build ID and provenance digest. These results are diagnostic, not release evidence. Scenarios that build the CLI or test embedded-client provenance still exercise those separate paths; do not attribute them to the override.

## Supplementary assertion drivers

[`assertion-drivers.json`](assertion-drivers.json) maps 23 catalogue assertions absent from historical scenario receipts and 27 field assertions delegated by BDD steps to executable native tests and BDD methods. It resolves header/helper labels to named tests and records the four source-review gaps explicitly. A mapping is not an execution receipt: record results only after the named drivers run without skips or missing selections.

`TestMixedHotQuery` covers A-SC026-015 with one request combining ordinary exact, hot exact/prefix and a phrase crossing ordinary/hot keys. It compares an ordinary-only generation with a real multi-block hot closure, checks independent document/position/weight expectations, and covers disabled/tiny/default caches, cancellation and corruption rollback. Its fixture uses the inherited schema-v3 hot-root contract; current query and field schemas retain their separate schema gates. The [inherited regression policy](../docs/decisions/inherited-regression-evidence.md) applies to replay sensitivity evidence.

## Complete assertion execution map

[`assertion-execution.json`](assertion-execution.json) covers all 210 independent catalogue IDs. It replaces label inference during new release capture; the supplementary ledger above remains available for its original mappings. The complete map requires 162 IDs to have observed BDD step bindings and 64 to have named-native bindings, with overlap for subprocess assertions. Its 109 distinct top-level native requirements use a different inventory from the preserved historical 125-test witness; those counts are not interchangeable.

Run `make assertion-driver-test` for source/body pin, missing-step, zero-match, native-event, suite, fuzz and path-boundary guards. This target also runs inside `make check`. The tests use synthetic logs; current-revision acceptance still requires all eight real gates and independent review. The capture contract is in [TSURI-014](../docs/spec/TSURI-014-release-evidence.md#assertion-execution-capture).

## Evidence records

`tests/evidence/<scenario>.json` uses schema `tsuri-evidence-v1`. Each record lists runs at full commit hashes from clean trees, with command, exit code, OS/architecture, Go and runner versions, fixture SHA-256 digests, assertion results and step counts. `internal/evidence` checks every record during `make test`:

- a failed run must precede a passed run;
- a failed run must fail a named assertion, with no undefined or pending steps;
- a passed run must have exit code 0 and only passed steps and assertions;
- the latest passed run's fixture digests must match the current files, so a changed fixture invalidates the record until the scenario runs again.

For behaviour inherited at `e39c1d1`, an [approved chronology exception](../docs/decisions/inherited-regression-evidence.md) permits explicitly labelled regression replays. Their failed run's `note` must identify the replay classification and decision, with preserved source/fault provenance and actual candidate greens. They are not original development reds. New or changed behaviour remains red-first; the checker still requires meaningful failed assertions and does not verify historical chronology merely from record order.

The planning seed keeps `executable_test` and `evidence` null. Evidence records do not mark a requirement verified; release verification still requires every release-required scenario to pass.

`make release-check` validates a `tsuri-release-report-v1` report at `tests/release-report.json` (or `RELEASE_REPORT`). The [TSURI-014 contract](../docs/spec/TSURI-014-release-evidence.md) requires complete standalone scenario/assertion mappings, current clean revision, fixture identities, required runtimes and eight passing suite receipts. Missing reports and stale evidence fail. SC-017 exercises negative claims and a synthetic complete report; it does not certify the actual repository release. Historical evidence may omit the new optional runtime fields, but cannot satisfy required release runtimes without them.

## Record-pipeline verification

```sh
make test-focused TEST_PKGS='./build ./index ./publish ./cmd/tsuri' TEST_RUN=.
make bdd BDD_TAGS=@SC-054,@SC-055,@SC-056
```

SC-054 verifies private registry deltas plus a native publication sequence with
profile moves, removals and no-ops. SC-055 exercises scanned-site metadata selection
and CLI field-local displays. SC-056 rejects forged no-ops, arbitrary staging
paths and manifest drift during preparation/publication/recovery. Race checks
use `CGO_ENABLED=1`; ordinary indexing remains CGO-free.

`make spec-check` currently fails on the shared SC-040 feature tag; see
[scenario inventory](../specs/README.md). No current-revision full release report
has been generated. Historical fixture receipts remain historical.

SC-057 verifies staged prepare/publish/search and field-selection flag guards.
SC-058/059 use `TestFieldDemoBrowser` and `tools/field-demo-check.ts` to verify
actual published EN/PT records through Chromium and the interactive preview.
Set `PLAYWRIGHT_BROWSERS_PATH=/workspace/bin/pw-browsers` on this host (or the
installed browser location elsewhere). The fixture uses bundled assets; it does
not redeploy the LAN prototype or provide a clean-source release receipt.
