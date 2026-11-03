@SC-021
Feature: CLI retained-generation collection
  Scenario: Explicit pins name retained canonical manifests
    When the CLI plans and applies collection with retained pins
    Then collection validates policy and pin identity before mutation
