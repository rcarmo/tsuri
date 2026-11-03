@SC-074 @TSURI-007.11 @TSURI-007.12 @TSURI-007.13 @TSURI-007.14 @TSURI-007.15
Feature: Journalled head-last publication
  Scenario: Dependencies precede the manifest and the guarded head
    Given a prepared publication candidate
    When publication uploads, verifies and switches the head
    Then assertion A-SC074-P001 returns a receipt without promoting the private root

  Scenario: Upload failures are retryable before any head switch
    Given a prepared publication candidate
    When a public upload fails and the same plan is retried
    Then assertion A-SC074-P002 publishes only after every read-back succeeds

  Scenario: Visible candidates block preparation until verification
    Given a prepared publication candidate
    When its smoke check fails after the head switch
    Then assertion A-SC074-P003 recovers from the persisted journal without the plan

  Scenario: Uncertain switches reconcile bounded retries and foreign heads
    Given a prepared publication candidate
    When guarded head switches have uncertain outcomes
    Then assertion A-SC074-P004 accepts only the candidate and never overwrites a foreign head

  Scenario: Rollback restores the guarded parent
    Given a prepared publication candidate
    When the visible candidate is rolled back
    Then assertion A-SC074-P005 restores the parent or removes the first head without private promotion

  Scenario: Rollback revokes an issued receipt before switching
    Given a prepared publication candidate
    When rollback loses the head-switch response
    Then assertion A-SC074-P006 prevents promotion with the revoked receipt

  Scenario: Durable publication interruptions have a recoverable outcome
    Given a prepared publication candidate
    When publication exits at each observed durability boundary
    Then assertion A-SC074-P007 resolves every interruption to the parent or the candidate

  Scenario: Supplied additions must still be durable in the private store
    Given a prepared publication candidate
    When a stored public or private addition is lost
    Then assertion A-SC074-P008 rejects publication before any host operation
