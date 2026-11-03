@SC-073 @TSURI-007.3 @TSURI-007.7
Feature: Route private URL ownership with the shared keys tree
  These staged cases cover private lookup and state binding, not Prepare.

  Scenario: URL lookup reads only its owner route
    Given ten thousand private URL-owner rows
    When the first middle and last live URLs are looked up
    Then their assigned IDs are returned within the root route bound
    And no document or source-key tree is fetched

  @SC-074 @TSURI-007.1 @TSURI-007.15
  Scenario: Candidate and retained identities bind URL ownership
    Given a pointer with matching docs source-key and URL-owner counts
    When it is encoded and finalised for verified retention
    Then its required compact URL root participates in candidate identity
    And retained tuples bind that root with matching counts and roles
    And missing mismatched or tampered URL roots are corrupt state
