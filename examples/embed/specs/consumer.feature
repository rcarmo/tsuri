@SC-020 @TSURI-001 @TSURI-001.12
Feature: Public Go embedding
  Scenario: Incremental records promote only a verified native generation
    When the embedding example publishes two record snapshots
    Then only the changed record is analysed and the verified generation is committed

  Scenario: Dry embedding checks leave both stores unchanged
    When the embedding example checks a changed record without publication
    Then the private and public snapshots remain byte-identical
