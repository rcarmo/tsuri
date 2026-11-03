Feature: Worker public object admission

  @SC-006 @TSURI-012.11 @A-SC006-R104
  Scenario: Worker admits only canonical generation paths
    Given a worker using the source dispatcher and a scalar reactor fixture
    When the transport requests head, manifest and object paths
    Then canonical requests use the required cache policy and byte limit
    And manifest JSON, fragment namespaces and non-canonical suffixes fail before fetch
