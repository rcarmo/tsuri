@SC-073 @TSURI-007.7
Feature: Prepare observes actual tree work and shared references
  Scenario: Counters include repeated reads and discarded recuts
    Given a chunked private lookup tree
    When routed reads and sparse recuts are observed
    Then physical fetches and every completed leaf encoding are counted

  Scenario: Shared object presence follows one metadata route
    Given an object reference from a private lookup tree
    When its presence is checked at the stored level
    Then only route nodes are fetched and entry metadata agrees

  Scenario: Invalid presence proofs return no positive result
    Given an object reference from a private lookup tree
    When cancellation malformed metadata or a route failure occurs
    Then no reference is accepted and the failure is preserved
