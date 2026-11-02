@SC-073 @TSURI-007.9
Feature: Bounded reference description
  Scenario: One object supplies a checked presence-probe reference
    Given a collection with checked leaves and nodes
    When each reference is derived from its object bytes
    Then its metadata binds to the tree with one fetch and no child traversal
