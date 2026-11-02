@TSURI-007
Feature: Deterministic Prepare inputs
  These scenarios cover input normalisation and fingerprinting, not publication
  or the complete Prepare and no-op protocols.

  @SC-011
  Scenario: Last changes win without retaining mutable caller data
    Given an ordered change set with repeated keys
    When Prepare inputs are normalised
    Then surviving changes are byte ordered and independently owned
    And malformed winning documents and ambiguous changes are rejected

  @SC-008 @SC-026
  Scenario: Search fingerprints bind canonical document content
    Given documents with reordered metadata maps and filter sets
    When their search fingerprints are computed
    Then equivalent inputs have the independent canonical CBOR fingerprint
    And every search-relevant component changes the fingerprint
