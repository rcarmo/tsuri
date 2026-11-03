# Scenario inventory

- [features/tsuri-acceptance.feature](features/tsuri-acceptance.feature): standalone end-to-end scenarios (`tsuri-standalone`).
- [features/extraction.feature](features/extraction.feature): SC-023, focused TSURI-002 extraction scenario.
- [features/analysis.feature](features/analysis.feature): SC-024, TSURI-003 and TSURI-004 analysis vectors.
- [features/format.feature](features/format.feature): SC-025, TSURI-005 object codec goldens.
- [features/index.feature](features/index.feature): SC-026, TSURI-006 and TSURI-009 native build, loading and ranking.
- [features/query.feature](features/query.feature): SC-027, TSURI-009 filters, negation, facets and typed sorts.
- [external/consumer-integration.feature](external/consumer-integration.feature): SC-015, `consumer-external` profile only.
- `tsuri-traceability-seed.json`: requirement and scenario mappings; all execution/evidence fields remain null.

`tsuri-release-assertions.json` separately fixes the required assertion IDs for each standalone seed scenario. The catalogue is reviewed against the specification and executable assertions, independently of execution receipts. It is checked in and is not regenerated during validation. Changes need source/spec review; the catalogue establishes neither execution nor independently reviewed expected results. See [TSURI-014](../docs/spec/TSURI-014-release-evidence.md) for the report contract.

Paths in JSON are relative to the repository root. Scenario IDs stay stable when files move. Add focused scenarios with new IDs as requirements are refined.

`make spec-check` checks seed headers, tags and mappings; it does not execute behaviour. Acceptance requires a Gherkin runner, active evidence schema and passing assertions. The external seed is checked for inventory integrity but excluded from standalone release acceptance.

SC-016 targets ratified Tsuri budgets; the current targets are unmeasured proposals.

## Complete inventory

Every feature under `specs/features/` and `specs/external/` participates in inventory checking. Tags cannot exempt unindexed scenarios. Scenario tags and reciprocal requirement mappings must agree with the seed. Maintainer-only corpus scenarios live under `specs/tooling/`.

Package-local features test implementation contracts. Their passing tests supply acceptance only through the declared release assertion witnesses and revision-linked receipts.
