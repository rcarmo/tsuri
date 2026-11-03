@SC-005 @SC-010 @SC-021 @SC-026
Feature: Snapshot-bound lazy result data
  Compact query results defer display loading to an owned continuation.

  Scenario: A-SC005-100 Lazy values, statistics and fragments
    Given compact field matches and positive filter-only results
    When native and suspended data operations resolve their references
    Then exact field lengths and document identity are checked before owned display data is returned
    And reference-only resolution does not fetch a fragment

  Scenario: A-SC010-100 Snapshot expiry and stale coordinates
    Given a reference pinned to a published snapshot
    When expired metadata changes or refresh fails
    Then stale coordinates fail and a failed refresh preserves the pinned snapshot

  Scenario: A-SC021-100 Field displays and weighted excerpts
    Given matched body, title and metadata coordinates
    When owned field displays and weighted excerpts are made
    Then plain text, field lengths, exact weighted windows and Unicode highlights agree
    And heading sections retain local windows and escaped anchor URLs

  Scenario: A-SC026-100 Suspended lazy-data ownership
    Given a lazy data operation suspended at each dependency kind
    When input arrays change or work fails, is cancelled or is replaced
    Then copied coordinates survive and failed operations return no partial data or pending admission
