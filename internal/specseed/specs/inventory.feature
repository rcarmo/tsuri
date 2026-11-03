@SC-017 @TSURI-014
Feature: Complete release inventory
  Scenario: Feature tags cannot conceal an unindexed scenario
    When a release feature marks an unindexed scenario seed-exempt
    Then inventory validation rejects the unindexed scenario

  Scenario: Named Go failures belong to the independent assertion catalogue
    Given a release driver declaring a named assertion failure
    When the driver failure inventory is checked
    Then unindexed failures cannot contribute release evidence
