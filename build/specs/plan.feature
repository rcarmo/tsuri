@SC-014
Feature: Persisted preparation plans
  Scenario: A separate process reopens the exact prepared candidate
    Given a prepared candidate and its immutable additions
    When its canonical plan is decoded against the matching private store
    Then the restored plan has the same output and owns its mutable data
    And reopening writes no private or public file

  Scenario: Snapshot replacement invalidates a saved plan
    Given a prepared candidate and its immutable additions
    When its parent or candidate snapshot is replaced
    Then reopening rejects the saved plan with conflict

  Scenario: Snapshot replacement retires an object during reopening
    Given a prepared candidate and its immutable additions
    When a snapshot is replaced and an old immutable read fails
    Then reopening reports conflict rather than corrupt_state

  Scenario: Persisted plan input and object bytes are checked
    Given a prepared candidate and its immutable additions
    When malformed plan JSON or damaged additions are supplied
    Then malformed input is invalid_plan and damaged additions are corrupt_state

  Scenario: A saved handoff cannot consume a newer preparation
    Given a prepared candidate and its immutable additions
    When its handoff is saved replaced and conditionally consumed
    Then only a matching snapshot can save or consume the handoff

  Scenario: Filesystem failures leave a complete handoff
    Given a prepared candidate and its immutable additions
    When saving fails at each filesystem durability boundary
    Then reopening sees either the complete previous or complete next handoff
