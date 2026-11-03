@SC-011 @TSURI-006.1 @TSURI-006.2 @TSURI-006.3 @TSURI-006.6
Feature: Assemble a complete generation from assigned live documents
  This staged driver covers generation assembly, not Prepare or publication.

  Scenario: Profile grouping gives a deterministic complete public closure
    Given assigned English and Portuguese documents with metadata and sorts
    When generation assembly groups them into profile trees
    Then the manifest binds the lineage revision assets and aggregate totals
    And every fragment tree and manifest is in the digest-ordered closure
    And permuting the documents preserves every byte

  @SC-027 @TSURI-009.17
  Scenario: Invalid global identities and sort types return no generation
    Given assigned documents from distinct analysis profiles
    When IDs URLs or sort types conflict across profiles
    Then generation assembly rejects the inputs without partial output
    And an empty generation has a manifest but no data objects
