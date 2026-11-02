Feature: TSURI-006 shared content-defined trees
  Every collection uses deterministic cuts over absolute-ID rows and the
  same node structure. Edits preserve the shape of a full build.

  @TSURI-006 @SC-070
  Scenario: Canonical trees cover rows without depending on input allocation
    Given independently reviewed CDC boundary fixtures
    When a sorted collection is built with the fixed format parameters
    Then cuts match the role, level, key and canonical item byte sizes
    And every parent range, count and aggregate matches its child
    And exact lookup reports gaps without fetching another object

  @TSURI-006 @SC-071
  Scenario: Bounded edit windows resynchronise with a full build
    Given a multi-level collection and sorted upserts and deletions
    When affected chunks are re-cut with next-item look-ahead
    Then the edited root and object bytes equal a complete build
    And unchanged chunks between edit windows are not decoded
    And the structural diff omits every unchanged subtree
