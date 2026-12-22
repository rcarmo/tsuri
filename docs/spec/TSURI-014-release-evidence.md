# TSURI-014 release evidence

SC-017 checks that release claims fail closed. `make release-check` reads `tests/release-report.json` by default, with an explicit `RELEASE_REPORT` override for a candidate report. The report records a full 40-hex release commit, a clean source tree, every standalone scenario and the required suite outcomes. The planning seed defines the inventory only; its null execution fields and planning status never establish acceptance. Every scenario under `specs/features/` or `specs/external/` must be indexed exactly once with reciprocal requirement mappings. Tags cannot exempt a feature from this check. Maintainer-only scenarios live under `specs/tooling/`.

## Report contract

`tsuri-release-report-v2` contains `revision`, `clean`, `scenarios` and `suites`:

- Each `scenarios` receipt records `id`, `revision`, `clean`, `command`, `environment` (`os_arch`, `go`, `runner`), `exit_code`, `steps` (`passed`, `failed`, `skipped`, `undefined`, `pending`) and optional `runtimes` (`name`, `version`, `client_build_id`, `client_sources`).
- No standalone scenario from `specs/tsuri-traceability-seed.json` may be missing, duplicated or extra; external consumer scenarios (`consumer-external`) are excluded.
- When `evidence` is set on a scenario receipt, `internal/evidence.Load` also validates the linked `tsuri-evidence-v2` run history (a meaningful failed run followed by a clean passing run at the report revision).
- Required standalone suites are `check`, `test-full`, `bdd`, `differential-native`, `fuzz`, `cross-build` and `assets`, plus `check-browser` whenever any standalone scenario requires the `browser` runtime.
- Every scenario receipt and suite receipt must match the report revision, come from a clean tree, exit zero and have `passed > 0` with zero `failed`, `skipped`, `undefined` and `pending` steps.
- Scenarios tagged `native` require a `native` runtime entry; scenarios tagged `browser` require a `browser` runtime entry with a 16-hex `client_build_id` and 64-hex `client_sources` digest.
- Evidence records revision, command, toolchain, result counts and scenario IDs without per-file fixture SHA-256 maps or source-body hash pins.
- Unknown JSON fields, trailing data, unsafe evidence paths, symlinks escaping the repository root, invalid identities and missing reports fail closed.

## Executable gates

- `make check`: formatting, `go vet`, `spec-check`, harness checks and `-short` unit tests (`< 3 min` on 2 cores).
- `make test-full`: full unit, property, fault-injection and corpus tests with per-package timeouts.
- `make bdd`: standalone Gherkin scenarios in strict mode (undefined, pending and skipped steps fail).
- `make differential-native`: native ranking oracle, field matching, phrase and independent codec golden checks.
- `make fuzz`: active Go fuzzing of record decoding and text analysis (`FUZZ_TIME` defaults to 10s per target).
- `make cross-build`: `CGO_ENABLED=0` CLI compilation for Linux amd64/arm64, Darwin amd64/arm64 and Windows amd64.
- `make assets`: client provenance, current source assembly, bootstrap bounds and HTTP-free core dependency checks.
- `make check-browser`: multi-engine browser search, field, highlight and fault-recovery checks.
