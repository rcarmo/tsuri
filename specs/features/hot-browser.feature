Feature: The ordinary browser client consumes complete hot-postings closures
  @TSURI-006 @TSURI-012 @SC-028 @browser @hot-postings
  Scenario: Hot-block searches preserve complete results and recover after late faults
    Given a public v3 fixture with a hot key spanning at least three document blocks
    When the ordinary browser client searches its exact key, prefix and phrase
    Then the complete hot results match handwritten URL sets and native scores
    And hot searches fetch all matching blocks but no unrelated postings or fragments
    And successful hot searches reuse verified blocks without worker fetches
    When the final hot block is missing or corrupt during fresh browser searches
    Then every failed hot search rejects without partial results or pending-cache promotion
    And restoring the final block lets the same worker return complete results
