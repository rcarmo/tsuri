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

  @SC-073 @TSURI-007.7
  Scenario: Changed memberships equal a complete rebuild
    Given a published filter collection and previous sets for changed IDs
    When replacements and removals edit the affected field-value pairs
    Then filter roots and descriptor releases equal a complete rebuild

  @SC-073 @TSURI-007.7
  Scenario: Member edits cross the exact inline boundary
    Given published members at the inline byte limit
    When one member is added and removed incrementally
    Then both member representation transitions equal a complete rebuild

  @SC-073 @TSURI-007.7
  Scenario: A common membership update remains bounded
    Given a large published common member set
    When a distant assigned member is removed
    Then unrelated member chunks are neither fetched nor rewritten
