@SC-070
Feature: Canonical collection audit
  Scenario: A-SC070-100 Canonical boundaries at every stored level
    Given a complete content-defined collection
    When its closure is audited through the shared contextual reader
    Then the canonical tree is accepted and every row is visited once
    And validly encoded premature chunks and unnecessary root levels are rejected
