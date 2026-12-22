# Scenario inventory

- [features/tsuri-acceptance.feature](features/tsuri-acceptance.feature): standalone end-to-end scenarios (`tsuri-standalone`).
- [features/extraction.feature](features/extraction.feature): SC-023, focused TSURI-002 extraction scenario.
- [features/analysis.feature](features/analysis.feature): SC-024, TSURI-003 and TSURI-004 analysis vectors.
- [features/format.feature](features/format.feature): SC-025, TSURI-005 object codec goldens.
- [features/index.feature](features/index.feature): SC-026, TSURI-006 and TSURI-009 native build, loading and ranking.
- [features/query.feature](features/query.feature): SC-027, TSURI-009 filters, negation, facets and typed sorts.
- [features/index-layout.feature](features/index-layout.feature): SC-070–SC-075 layout and routing scenarios.
- [external/consumer-integration.feature](external/consumer-integration.feature): SC-015, `consumer-external` profile only.
- `tsuri-traceability-seed.json`: requirement and scenario mappings; planning fields remain null.

Paths in JSON are relative to the repository root. Scenario IDs stay stable when files move. Add focused scenarios with new IDs as requirements are refined.

`make spec-check` checks seed headers, tags and reciprocal requirement mappings; it does not execute behaviour. Every feature under `specs/features/` and `specs/external/` participates in inventory checking, and tags cannot exempt unindexed scenarios. Maintainer-only corpus scenarios live under `specs/tooling/`. See [TSURI-014](../docs/spec/TSURI-014-release-evidence.md) for the release report contract.
