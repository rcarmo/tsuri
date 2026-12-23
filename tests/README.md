# Acceptance suites and release verification

`tests/bdd` and `tests/*driver` bind the Gherkin scenarios in `specs/features/` to native Go, CLI and multi-engine Playwright (Chromium, Firefox and WebKit) drivers in strict mode (any undefined, pending or skipped step fails the build).

```sh
make check          # fast lint, spec-check and -short unit tests
make test-full      # full unit, property, fault-injection and corpus suites
make check-browser  # <tsuri-search> UI + WASM worker parity across Chromium, Firefox and WebKit
make bdd            # standalone Godog scenarios (use BDD_TAGS=@SC-083 for one scenario)
make verify         # clean-checkout gate: runs all suites, writes RELEASE_REPORT and validates cmd/release-check
```

See [../docs/spec/TSURI-014-release-evidence.md](../docs/spec/TSURI-014-release-evidence.md) for the `tsuri-release-report-v2` schema validated by `cmd/release-check`.
