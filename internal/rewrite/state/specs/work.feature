@SC-073 @TSURI-007.7
Feature: Prepare measures immutable object installation
  Scenario: Existing and rejected objects are not counted as writes
    Given a locked private store and a canonical object
    When the object is installed repeated and submitted with corrupt bytes
    Then only the installed immutable file contributes stored bytes

  @TSURI-007.1 @SC-074
  Scenario: Retrying an existing immutable object seals its directory
    Given a locked private store and a canonical object
    When an already installed object is retried
    Then the object directory is synced without rewriting the object

  @TSURI-007.1 @SC-074
  Scenario: A returned error after installation preserves the write count
    Given a locked private store and a canonical object
    When installation returns an error after linking the object
    Then its installed payload remains in the operation write snapshot
