Feature: Browser reactor on staged generation cursors

  @SC-006 @A-SC006-R101
  Scenario: Reactor queries and resolves a content-addressed generation
    Given a canonical generation with body and title fields
    When the reactor opens and searches through borrowed supplies
    Then compact references are independent and fragments remain lazy
    And result data contains the owned field display and UTF-16 highlights

  @SC-005 @SC-006 @A-SC006-R102
  Scenario: Failed reactor supplies leave the engine usable
    Given a reactor waiting for a routed public object
    When its supply fails or the operation is cancelled
    Then the operation retains its first error without admitting partial objects
    And a following query retries the dependencies and succeeds

  @A-SC006-R103
  Scenario: Reactor lists profile filter counts without document reads
    Given a canonical generation with named filter memberships
    When the reactor lists filter values through borrowed supplies
    Then complete profile counts are returned without member or document payloads
