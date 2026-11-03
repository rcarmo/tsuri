@tooling @TSURI-006
Feature: Deterministic reference corpus
  The measurement corpus can be regenerated without private site content.

  @SC-076
  Scenario: A corpus slice is reproducible and retains its extraction fields
    Given the r65k profile sliced to 1000 pages
    When I generate the slice twice
    Then both canonical digests equal the reviewed slice digest
    And the first 100 pages of each language retain metadata filters and typed sorts

  @SC-077
  Scenario: Mutations depend only on the seed and operation sequence
    Given the r65k profile sliced to 20 pages
    When I apply the same edits additions and removals twice
    Then both mutation streams are identical
    And removed page indices are never reused

  @SC-078
  Scenario: Measurement counts output changes and reports unavailable request traces
    Given a synthetic CLI with recorded output and a work directory
    When I measure an initial build an edit and a no-op
    Then every preparation names the same public output as its publication
    And the report contains command timings and changed object bytes
    And untraced queries have null request counts
