Feature: TSURI-007 durable private state
  The store is private, content-addressed and exclusively locked.
  A verified receipt can promote one complete candidate, never a mixture.

  @TSURI-007 @SC-074
  Scenario: Durable-step failures remain recoverable
    Given a committed pointer and a prepared candidate
    When each durable verification and commit step fails once
    Then reopening resolves to the parent or the complete candidate
    And a verified promotion is settled before another locked operation

  @TSURI-007 @SC-074
  Scenario: Private paths, immutable objects and exclusive locking
    Given a private store outside the resolved public output
    When pointers, objects and overlapping locked operations are exercised
    Then malformed or oversized state is rejected without promotion
    And objects are never silently replaced
    And cancellation and another process cannot bypass the directory lock

  @TSURI-007 @SC-074
  Scenario: Output overlap, retention dates and cancelled callbacks are rejected
    Given resolved store and output paths and a committed parent
    When output is nested in the store or retained dates run backwards
    Then validation rejects the unsafe state
    When cancellation occurs during Settle
    Then the locked callback is not invoked
