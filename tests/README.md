# Test and evidence contract

Current executable coverage tests only `internal/specseed`. It does not execute any product acceptance scenario. `make verify` deliberately fails until real release-required suites exist.

Planned suites: Go BDD with stable scenario IDs; browser HTTP request and safe-rendering checks; native/selected-browser and full/incremental differential tests; codec fuzz smoke; fault injection for publication/recovery; cross-builds and actual platform execution reported separately.

For each run record source commit and dirty state, command/exit status, OS/architecture, Go/browser/client versions, fixture digests, requirement/scenario/assertion IDs, pass/fail/skip/undefined counts, and relevant decoded results/request traces. Preserve failing behavioural assertions and passing results for each slice. Source-derived fixtures are distinct from runtime observations.

Keep full logs bounded under ignored `.artifacts/` or CI artefacts. Retain compact reviewed evidence and hashes. Do not treat empty/skipped suites, compilation or seed scans as successful behavioural execution. The external adapter profile is excluded from standalone gates.
