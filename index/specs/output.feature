@SC-011 @TSURI-006.8
Feature: Export a complete generation to a local directory
  This staged driver covers local output, not remote publication.

  Scenario: Dependencies are immutable and the head is written last
    Given a complete generation and a separate local output directory
    When its public objects assets and manifest are exported
    Then the head resolves to every required immutable file
    And repeating the export preserves file identities and modification times
    And corrupt existing files and unsafe entries are rejected without replacement

  @SC-074
  Scenario: Failures preserve a readable old or complete candidate head
    Given a previously exported generation
    When faults or cancellation interrupt the next local export
    Then a visible head references only complete installed files
    And owned temporary files are removed after returned errors

  Scenario: Output snapshots admit only complete public closures
    Given a generation with public objects and declared client assets
    When construction sees incomplete private surplus or mismatching files
    Then construction rejects it without filesystem writes
    And accepted output bytes remain independent of caller mutation
