# Specification seed only. No executable steps or evidence exist yet.
# This scenario belongs in the consumer's repository/CI, not Tsuri's standalone release gate.
Feature: An external consumer uses a tagged Tsuri library
  The hosting adapter owns application-specific records, publication and state coordination.

  @TSURI-011 @SC-015 @consumer @integration @external-profile
  Scenario: An external consumer supplies changed records while Tsuri remains independently usable
    Given an external consumer adapter consuming a tagged Tsuri module without local replacement paths
    And the consumer and Tsuri published checkpoints are recorded in one hosting receipt
    When a plugin dependency changes a page's searchable body
    And another affected page changes only navigation
    Then the first page's search fingerprint changes and it is reanalysed
    And the second page produces no search delta
    And no temporary HTML site or external Pagefind executable is created
    And both candidate checkpoints remain unpromoted until site and search verification passes
    And a head-visible but unverified generation blocks further publication until recovery
