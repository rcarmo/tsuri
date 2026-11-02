Feature: Native publication verification and expiring readers

  @SC-074 @SC-073 @A-SC074-N001
  Scenario: Native verification survives recovery without a plan
    Given a stored candidate published with the native verifier
    When recovery verifies the visible generation again
    Then its original receipt can commit the candidate

  @SC-073 @A-SC073-N001
  Scenario: Sparse verification follows only changed public contexts
    Given a chunked published generation and a one-document edit
    When the native verifier checks the candidate
    Then unchanged fragments are not fetched
    And changed rows are checked through candidate statistics

  @SC-010 @SC-074 @A-SC010-N001
  Scenario: Expired readers refresh before a collected generation is used
    Given a reader opened before a replacement publication
    When its snapshot expires and obsolete objects are collected
    Then its next query refreshes to the current generation
    And failed refresh leaves its prior metadata intact
