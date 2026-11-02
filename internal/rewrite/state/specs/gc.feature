@SC-010 @TSURI-008.6 @TSURI-007.1
Feature: Durable private GC intent
  Scenario: Active collection blocks pointer replacement
    Given a private store with a GC intent
    When the collector has not completed its deletions
    Then assertion A-SC010-G001 blocks candidate replacement until durable completion

  Scenario: A target-pointer rename settles after interruption
    Given a private store with a GC intent
    When the target pointer rename loses its durability response
    Then assertion A-SC010-G002 seals the target and completes the intent
