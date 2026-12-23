# Scenario inventory

- `features/`: standalone executable Gherkin scenarios (`SC-001`–`SC-083`) run in strict mode by `make bdd` and `make check-browser`.
- `external/consumer-integration.feature`: external consumer contract (`SC-015`), excluded from standalone release gates.
- `tooling/refcorpus.feature`: maintainer corpus generator checks (`SC-076`–`SC-078`).
- `tsuri-traceability-seed.json`: reciprocal requirement-to-scenario index checked by `make spec-check`.
