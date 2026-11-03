@SC-005 @TSURI-006.11 @TSURI-006.12 @TSURI-006.16
Feature: Admit decoded objects only after their owning request succeeds
  Scenario: Successful requests admit bounded decoded objects
    Given a public generation and several immutable records
    When staged object requests complete under several cache budgets
    Then pending and resident accounting never exceeds the budget
    And retained records are reused only after successful request completion

  Scenario: Defective or abandoned object work admits nothing
    Given a public generation and several immutable records
    When bad bytes conflicting descriptors or context checks fail
    Then no newly loaded object survives the failed request
    And cancelled replaced and foreign supplies cannot complete it

  Scenario: Snapshot identity controls suspended object requests
    Given a public generation and several immutable records
    When refresh observes unchanged changed or invalid metadata
    Then unchanged and failed refresh preserve object request identity
    And changed metadata discards pending resident and descriptor state
