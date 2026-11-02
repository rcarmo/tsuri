@SC-005 @SC-010 @SC-022 @TSURI-006.9 @TSURI-008.7
Feature: Stage generation metadata before pinning a snapshot
  This slice covers metadata loading. Queries and old-result rejection have separate drivers.

  Scenario: Native and host-driven opening read the same bounded metadata
    Given two canonical generation manifests
    When native and staged readers open the first generation
    Then only the head and manifest are requested with bounded limits
    And repeated needs and invalid supplies preserve cursor ownership

  Scenario: Expired metadata refresh is atomic and retryable
    Given two canonical generation manifests
    When an expired reader observes a changed head
    Then failed metadata leaves its old generation and timestamp intact
    And successful refresh pins the new generation using the pre-fetch time

  Scenario: Cancelled and replaced metadata operations cannot commit
    Given two canonical generation manifests
    When cancellation replacement or reentrant callbacks interrupt opening
    Then no interrupted cursor replaces newer snapshot metadata
