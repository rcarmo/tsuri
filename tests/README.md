# Test and evidence contract

`tests/bdd` runs `specs/features` through Godog in strict mode, behind the `bdd` build tag. Undefined, pending and skipped steps fail the run. `SC-023` (TSURI-002 extraction) is the only bound scenario; the full `make bdd` run and `make verify` fail until the others are bound and pass.

Planned suites: Go BDD with stable scenario IDs; browser HTTP request and safe-rendering checks; native/selected-browser and full/incremental differential tests; codec fuzz smoke; fault injection for publication/recovery; cross-builds and actual platform execution reported separately.

For each run record source commit and dirty state, command/exit status, OS/architecture, Go/browser/client versions, fixture digests, requirement/scenario/assertion IDs, pass/fail/skip/undefined counts, and relevant decoded results/request traces. Preserve failing behavioural assertions and passing results for each slice. Source-derived fixtures are distinct from runtime observations.

Keep full logs bounded under ignored `.artifacts/` or CI artefacts. Retain compact reviewed evidence and hashes. Do not treat empty/skipped suites, compilation or seed scans as successful behavioural execution. The external adapter profile is excluded from standalone gates.
