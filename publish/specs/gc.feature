@SC-010 @TSURI-008.4 @TSURI-008.5 @TSURI-008.6 @TSURI-008.8
Feature: Interval garbage collection
  Scenario: Expired generations are collected while current objects remain live
    Given committed generations and an orphan private object
    When retention expires the first generation
    Then assertion A-SC010-G003 deletes exactly the expired and orphan objects

  Scenario: Worklists are recomputed before deletion
    Given committed generations and an orphan private object
    When the caller changes a deletion worklist
    Then assertion A-SC010-G004 rejects extra missing duplicate or reordered paths without deleting

  Scenario: Partial orphan deletion is retryable with exact plan identity
    Given committed generations and an orphan private object
    When private deletion fails after removing an orphan
    Then assertion A-SC010-G005 retries the original plan and rejects modified worklists

  Scenario: Candidate and manifest pins retain their objects
    Given committed generations and an orphan private object
    When a candidate and an explicit pin reference older objects
    Then assertion A-SC010-G006 preserves those objects and rejects unresolved publication

  Scenario: Host callbacks cannot alter validated worklists
    Given committed generations and an orphan private object
    When a host callback changes the caller's private deletion list
    Then assertion A-SC010-G007 preserves the live local manifest

  Scenario: Interrupted target bookkeeping installation remains retryable
    Given committed generations and an orphan private object
    When target bookkeeping is linked before the intent is durable
    Then assertion A-SC010-G008 retries the exact original plan
