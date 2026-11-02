@TSURI-006 @SC-027
Feature: Incremental typed sort assembly
  These scenarios cover collection edits, not query ordering or pagination.

  @SC-073 @TSURI-007.7
  Scenario: Changed sort rows equal a complete rebuild
    Given ordered published typed sort roots
    When changed IDs replace add and remove canonical sort values
    Then roots and exact object releases equal a complete rebuild

  @SC-073 @TSURI-007.7
  Scenario: Sort type changes require all previous holders
    Given a numeric sort field with multiple live holders
    When a replacement changes the field to a string type
    Then unchanged holders block the change but replacing every holder succeeds

  @SC-073 @TSURI-007.7
  Scenario: One sort edit remains local
    Given ten thousand published sort rows
    When one distant row changes its numeric value
    Then unrelated sort leaves are neither fetched nor rewritten
