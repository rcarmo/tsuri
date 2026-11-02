@SC-029 @TSURI-003 @TSURI-006.3
Feature: Effective searchable-field inputs
  Scenario: Titles have the specified weight and source precedence
    Given a document with supplied and metadata titles
    When field analyses and its fragment are derived
    Then the effective title has weight 48 and overrides the supplied title
    And empty title overrides fall back while reserved metadata selection fails
