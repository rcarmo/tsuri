Feature: TSURI-006 native index build and query

  Builds a generation from a fixture corpus with index.Build and queries it
  with the native search engine (TSURI-006 index, docs/spec/TSURI-006-index.md).

  @TSURI-006 @TSURI-009 @SC-026 @index @native
  Scenario: A fixture corpus builds deterministically and answers reviewed queries
    Given the index fixture corpus "testdata/fixtures/index/corpus.json"
    When I build it twice with one term per postings leaf and two document IDs per query-value bucket
    Then both builds have identical files and head
    And every file reachable from the head exists with its declared digest and no other file is written
    And the reviewed queries in "testdata/fixtures/index/expected.json" return the reviewed URLs, positions and scores
    And searching "boats" in "en" fetches one postings leaf, one query-value leaf and no fragment reference, fragment or sort leaf
    And requesting the first result's data fetches only its reference path and fragment
