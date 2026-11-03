Feature: TSURI-007 retained-generation document IDs
  ID allocation uses the private registry and changed-key routes only.
  Released IDs remain recorded until restoration or safe reallocation.

  @TSURI-007 @SC-075
  Scenario: A retained generation protects an earlier holder
    Given document IDs released at known revisions
    When IDs are allocated with older generations retained
    Then no protected ID is allocated to a different source key
    And advancing retention makes the lowest released ID available

  @TSURI-007 @SC-075
  Scenario: Re-insertion restores the holder before other allocations
    Given document IDs released at known revisions
    When a quarantined key and new keys are allocated together
    Then the quarantined key keeps its ID
    And other new keys receive the lowest free IDs in byte order

  @TSURI-007 @SC-075
  Scenario: Exhaustion fails without changing the registry
    Given the next sequential ID is at the uint32 boundary
    When an allocation cannot fit all new keys
    Then allocation fails with id_exhausted and no partial assignment
