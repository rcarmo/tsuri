# TSURI-014 release evidence

SC-017 checks that release claims fail closed. `make release-check` reads `tests/release-report.json` by default, with an explicit `RELEASE_REPORT` override for a candidate report. The report records a full release commit, a clean source tree, every standalone scenario and the required suite outcomes. The planning seed defines the inventory only; its null execution fields and planning status never establish acceptance.

## Report contract

`tsuri-release-report-v1` contains `revision`, `clean`, `scenarios` and `suites`. Each scenario entry names its ID, repository-relative evidence file and complete required assertion IDs. No standalone scenario may be missing, duplicated or extra. External consumer scenarios are excluded. Assertion IDs belong to that scenario and must all pass in the latest successful linked evidence run. Both that run and every suite receipt must name the report revision and a clean tree. Evidence validation also checks fixture digests and the existing behavioural red/green rules.

Required assertion IDs come from the separate, versioned `specs/tsuri-release-assertions.json` catalogue (`tsuri-release-assertions-v1`), not from reports or receipts. Its `scenarios` array contains one `{id, assertions}` entry per standalone seed scenario. Each assertion list must be non-empty, unique and scoped to that scenario. Missing, extra or duplicate scenarios, invalid IDs, unknown fields and trailing data reject the catalogue. The report and latest passing evidence must each match the catalogue exactly; removing the same assertion from both cannot make an incomplete report pass. Catalogue changes require source/spec review, not regeneration from test outcomes. An ID inventory does not prove that an assertion ran or that its expected result was independently reviewed.

For inherited behaviour present at `e39c1d1`, the [approved chronology exception](../decisions/inherited-regression-evidence.md) permits explicitly labelled regression replays with actual failed assertions and clean candidate greens. These are not original preimplementation reds. New or changed behaviour remains red-first. Replay provenance, assertion coverage, fixture/runtime identities and independent review remain required; the checker does not establish chronology from run order alone.

Required suites are `check`, `bdd`, `browser`, `differential`, `fuzz`, `cross-build`, `assets` and `bench-browser`. Each receipt includes the exact command, environment, exit code and step counts; exit zero without successful assertions/steps is insufficient. Undefined, pending, skipped or failed steps reject the report. Cross-build receipts establish compilation coverage; platform execution requires its own scenario runtime records.

An evidence run's optional `runtimes` array records `{name, version, client_build_id, client_sources}`. Release checking requires a `native` runtime with a version for scenarios tagged `native`, and a `browser` runtime with a browser version, 16-digit client build ID and 64-digit source digest for scenarios tagged `browser`. Other recorded scenarios still require command and environment data. Runtime labels without the linked successful assertions cannot establish acceptance. Diagnostic candidate clients and compile-only browser runs are not release runtime evidence.

Unknown JSON fields, trailing data, unsafe evidence paths, invalid identities and duplicate receipts fail. An absent report fails; it is not generated from the existence of features or test functions. The checker validates recorded evidence, not the truth of externally supplied receipts; maintainers must preserve execution logs and review the report. Current missing suites, stale fixture evidence and unagreed performance budgets keep the complete release gate red.

## Assertion execution capture

`tests/assertion-execution.json` declares execution requirements for every independent catalogue ID. Each BDD driver identifies its registered expression and line, the source-file SHA-256, and byte-range SHA-256 pins for the reviewed callback body. Cross-file callbacks include separate source/body pins. Native drivers identify source/body pins, package and exact top-level test names. Subprocess steps also require their independently observed named-native or suite witnesses.

`tools/capture-release.ts` validates clean, exact-revision metadata and logs for all eight gates before writing an archive. `tools/assertion-witness.ts` requires the declared BDD steps in the successful Godog trace, or ordered Go JSON run/pass events for named native tests. Missing selections, skipped required tests or subtests, stale source/body pins, missing suite witnesses and seed-only fuzz observations reject capture. An assertion label, registered function or aggregate suite pass cannot supply a missing witness. Reviewed pins identify code; execution logs supply outcomes.

Run capture from the frozen source with `bun tools/capture-release.ts REVISION SOURCE WORK ASSETS PRIOR_ARCHIVE ORDINARY_REPLAY HOT_REPLAY`. All paths must be absolute. `WORK` contains the exact-revision gate metadata and logs; the archive is written under its `runs/final-<12-digit-revision>/archive/` directory. Both replay directories contain preserved bundles, patches and logs. Capture rejects tooling that differs from the frozen source.

The archive includes `tests/release-support/assertion-witness.json`, linking every ID to observed units and source identities. These witnesses supplement the existing evidence schema and independent review. They do not change historical receipts or authorise publication.

The gate runner must record the exact overlay bytes and all five resolved distribution-file hashes before and after every gate. The overlay may replace only those five files in the frozen checkout, with files from the supplied asset directory. Capture validates asset sizes/digests and the derived build ID, requires identical per-gate input records, and compares the benchmark runtime provenance with those assets. The assets gate must independently execute `TestDistIsCurrent`, which checks the provenance source digest and assembled JavaScript against the frozen source. Missing input records, changed assets or overlay, a different benchmark build, or an unexecuted source-currentness test reject capture. Capture archives the validated in-memory bytes and the input record.

`bun tools/run-release-gates.ts REVISION SOURCE WORK ASSETS` runs the eight gates with these input records. Paths must be absolute; `WORK` must be the source checkout's resolver-managed root. Existing successful gates are reused only at the same clean revision with identical inputs. Failed or incomplete attempts stop the runner for investigation; it does not overwrite them. This runner does not create scenario receipts or authorise release.

## Active fuzz gate

`make fuzz` runs active Go fuzzing of public record decoding and plain-text analysis, not only their seed cases. `FUZZ_TIME` defaults to 10 seconds per target and can be extended for pre-release runs. Stored and decoded mutation inputs are bounded to 64 KiB in the decoder harness; the production decoder retains its separate format limits. Accepted records must re-encode and decode to the same typed value. Text inputs up to 64 KiB must preserve deterministic analysis and valid byte coordinates; malformed UTF-8 must return no partial output. The harness checks valid seeds and malformed inputs and uses the scoped Go fuzz cache. These targets do not cover publication interruption or replace independently reviewed relevance vectors.

## Differential, cross-build and asset gates

`make differential` runs native ranking fixtures and focused field-ranking, phrase and tie-order regressions, then ordinary and searchable-field parity/recovery checks in Chromium, Firefox and WebKit. Shared-runtime agreement supplements the native hand-counted vectors; it is not independent relevance approval.

`make cross-build` compiles the CGO-free CLI with `-trimpath` for Linux amd64/arm64, Darwin amd64/arm64 and Windows amd64. Outputs stay in the harness build directory and are removed on exit. This establishes compilation only, not execution on those platforms. The normal WASI client build and browser execution are separate gates.

`make assets` validates existing client provenance, current source assembly, bootstrap bounds and the absence of HTTP/TLS dependencies from the browser query core. It does not rebuild assets to hide stale or corrupt output. Generated assets must first be supplied by an explicit normal client build. These three targets fail on unsuccessful constituent commands and do not generate release approval or a release report.

## Behavioural acceptance

- `A-SC017-001`: reject missing/duplicate scenarios, undefined/pending/skipped/failed runs, wrong revision, stale fixtures and absent required runtimes or suites, and coordinated omission of a required assertion from both report and evidence.
- `A-SC017-002`: planning-only inventory and registered functions cannot produce a passing release report.
- `A-SC017-003`: an independently constructed complete synthetic report passes, preserving exact revision, fixture hashes, environment, commands, assertions and runtime identities; the real repository is not represented by this fixture.
