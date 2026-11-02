@TSURI-007.9 @TSURI-006.12 @SC-073
Feature: Public deltas follow independently verified contributions
  Scenario: Candidate public roots equal the contextual edit result
    Given initial incremental and complete public transitions
    When their public collections are independently derived
    Then valid profiles and totals match their candidate manifests

  Scenario: Canonical public forgeries fail contextual derivation
    Given an envelope and private transition that pass verification
    When a values row reused child or manifest total is forged
    Then public transition verification rejects the candidate

  Scenario: Sparse public verification reads no stored fragments
    Given a published public corpus with one changed holder
    When its public collections are independently derived
    Then unchanged holders and stored fragments are not scanned
