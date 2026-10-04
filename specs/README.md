# Scenario inventory

- [features/tsuri-acceptance.feature](features/tsuri-acceptance.feature): 21 standalone scenario seeds (`tsuri-standalone`).
- [features/extraction.feature](features/extraction.feature): SC-023, focused TSURI-002 extraction scenario.
- [features/analysis.feature](features/analysis.feature): SC-024, TSURI-003 and TSURI-004 analysis vectors.
- [features/format.feature](features/format.feature): SC-025, TSURI-005 object codec goldens.
- [features/index.feature](features/index.feature): SC-026, TSURI-006 and TSURI-009 native build, loading and ranking.
- [features/query.feature](features/query.feature): SC-027, TSURI-009 filters, negation, facets and typed sorts.
- [external/consumer-integration.feature](external/consumer-integration.feature): SC-015, `consumer-external` profile only.
- `tsuri-traceability-seed.json`: 14 requirement groups, 27 scenario mappings; all execution/evidence fields null.

Paths in JSON are relative to the repository root. Scenario IDs stay stable when files move. Add focused scenarios with new IDs as requirements are refined.

`make spec-check` checks seed headers, tags and mappings; it does not execute behaviour. Acceptance requires a Gherkin runner, active evidence schema and passing assertions. The external seed is checked for inventory integrity but excluded from standalone release acceptance.

SC-016 targets ratified Tsuri budgets; the current targets are unmeasured proposals.
