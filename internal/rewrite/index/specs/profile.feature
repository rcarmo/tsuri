@TSURI-006 @TSURI-009
Feature: Complete public profile assembly
  These scenarios cover profile objects, not generation publication or queries.

  @SC-026 @SC-030
  Scenario: Field-local analyses feed fragments and statistics totals
    Given assigned pages with body, title and selected metadata
    When a profile is assembled from those pages
    Then statistics root aggregates determine field totals
    And fragments preserve literal title and unselected metadata
    And values, sorts and contribution summaries agree with those pages

  @SC-027
  Scenario: Invalid sources and conflicting sorts produce no profile
    Given a proposed live profile with typed sort values
    When one sort field has two live types or source coordinates are invalid
    Then assembly rejects the profile without a partial closure
    And permutation and concurrent assembly preserve caller ownership
