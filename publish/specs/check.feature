@SC-073 @TSURI-007.9 @TSURI-008.4
Feature: Exact global delta and interval verification
  Scenario: Prepared plans have exact verified global deltas
    Given valid shared private roots and changed public collections
    When the complete plan is independently verified
    Then its additions releases and intervals match without mutation

  Scenario: Valid extra bytes do not authorise a different delta
    Given an envelope and contextual roots that pass verification
    When objects releases or interval bookkeeping are forged
    Then the complete plan is rejected before publication
