@SC-019
Feature: Canonical generation CLI consumers
  Scenario: Check search and export share the generation engine
    When the CLI checks queries and exports a canonical generation
    Then trace paths and lazy results belong to its verified public closure
