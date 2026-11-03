@SC-005 @SC-070
Feature: Native whole-generation audit
  Scenario: A-SC005-101 Complete contextual public closure
    Given a complete generation with fields, filters and typed sorts
    When native verification opens its head or explicit manifest
    Then every reachable object path is returned once in order
    And statistics, values, postings, memberships, sorts and fragments agree
    And declared field totals equal the statistics aggregates

  Scenario: A-SC070-101 Canonical and cross-collection corruption
    Given individually encoded public objects with forged relationships
    When native verification audits the whole closure
    Then noncanonical cuts and mismatched membership or field lengths fail without partial paths
