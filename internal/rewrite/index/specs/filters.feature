@TSURI-006 @TSURI-009 @SC-027
Feature: Canonical filter membership assembly
  These scenarios cover collection assembly, not filter queries or facets.

  Scenario: Repeated memberships are counted once per document
    Given unordered assigned documents with overlapping filter sets
    When the filter collection is assembled
    Then keys and member deltas are canonical and counts are distinct documents
    And permutations preserve bytes without mutating caller maps

  Scenario: Member bodies change representation at the exact inline limit
    Given a member body exactly at the inline limit
    When one member is added
    Then only the larger body references a contextual members tree
    And invalid names and document IDs cannot produce a partial closure
