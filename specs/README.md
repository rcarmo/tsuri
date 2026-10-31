# Scenario inventory

- [features/tsuri-acceptance.feature](features/tsuri-acceptance.feature): 21 standalone scenario seeds (`tsuri-standalone`).
- [features/extraction.feature](features/extraction.feature): SC-023, focused TSURI-002 extraction scenario.
- [features/analysis.feature](features/analysis.feature): SC-024, TSURI-003 and TSURI-004 analysis vectors.
- [features/format.feature](features/format.feature): SC-025, TSURI-005 object codec goldens.
- [features/index.feature](features/index.feature): SC-026, TSURI-006 and TSURI-009 native build, loading and ranking.
- [features/query.feature](features/query.feature): SC-027, TSURI-009 filters, negation, facets and typed sorts.
- [external/consumer-integration.feature](external/consumer-integration.feature): SC-015, `consumer-external` profile only.
- `tsuri-traceability-seed.json`: 14 requirement groups, 27 scenario mappings; all execution/evidence fields null.

`tsuri-release-assertions.json` separately fixes the required assertion IDs for each standalone seed scenario. The initial catalogue contains 210 IDs across 29 scenarios, collated from tracked Go assertions and feature/specification declarations, not execution receipts. It is checked in and is not regenerated during validation. Changes need source/spec review; the catalogue establishes neither execution nor independently reviewed expected results. See [TSURI-014](../docs/spec/TSURI-014-release-evidence.md) for the report contract.

Paths in JSON are relative to the repository root. Scenario IDs stay stable when files move. Add focused scenarios with new IDs as requirements are refined.

`make spec-check` checks seed headers, tags and mappings; it does not execute behaviour. Acceptance requires a Gherkin runner, active evidence schema and passing assertions. The external seed is checked for inventory integrity but excluded from standalone release acceptance.

SC-016 targets ratified Tsuri budgets; the current targets are unmeasured proposals.

## Record scenarios and seed-check limitation

`private-records.feature` adds executable record-pipeline checks SC-040–059.
SC-040 has two scenarios under a shared feature tag; later scenarios are tagged
individually. These checks run through Godog and package fixtures. The planning
seed still contains the earlier 27 mappings and is not a record-pipeline release
inventory.

`make spec-check` currently rejects `private-records.feature` with
`scenario missing SC tag or title`. Its seed parser requires scenario-local tags
and unique IDs, while this feature uses a shared SC-040 tag. Parser/seed inventory
reconciliation requires a separate change. Focused BDD passes do not make this
gate pass or supply scenario receipts.
