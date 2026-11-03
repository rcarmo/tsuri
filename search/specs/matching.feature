@SC-005 @SC-021 @SC-026 @TSURI-009.5 @TSURI-009.8 @TSURI-009.10 @TSURI-006.16
Feature: Staged field matching
  These scenarios exercise clause matching without query coordination or browser acceptance.

  Scenario: Exact and prefix occurrences retain their factors
    Given a reviewed field fixture with stems, variants and compound parts
    When native and staged exact and prefix clauses consume its routed postings
    Then the reviewed documents, positions and effective weights agree across cache budgets
    And compact matching fetches no values or fragments

  Scenario: Phrases use consecutive field-local positions
    Given a reviewed field fixture with repeated and incomplete phrase words
    When its phrase clauses consume inline and chunked postings
    Then only complete and overlapping phrase positions contribute units
    And document views own disjoint capacity-limited occurrence storage

  Scenario: Matching owns its suspended work
    Given a suspended field matcher with pending objects
    When dependencies fail, lengths conflict or the request ends
    Then no partial units or pending objects survive
    And foreign and repeated supplies cannot resume stale matching
