@SC-027 @SC-029 @SC-030
Feature: Sparse filtered queries, typed order and facet counts
  Queries preserve complete text scores and request ownership while selecting sparse IDs.

  Scenario: A-SC027-100 Positive membership predicates and negation
    Given a profile with sparse IDs and overlapping filter values
    When native and suspended queries combine any, all and none predicates
    Then only passing IDs have unchanged scores and owned positions
    And positive filter-only queries have zero scores while negation alone selects nothing

  Scenario: A-SC029-100 Typed ordering before page materialisation
    Given surviving candidates with numeric, string and missing sort values
    When ascending and descending queries select result pages
    Then missing values follow present values and ties use canonical URLs
    And sort routing reads only intervals containing surviving IDs

  Scenario: A-SC030-100 Counts over all filtered matches
    Given a profile with sparse IDs and overlapping filter values
    When a filtered page requests facets and the profile lists filter values
    Then facets include zero counts and count all filtered matches before the page
    And listing values does not fetch member chunks

  Scenario: A-SC027-101 Suspended selection ownership
    Given a query suspended while loading membership and sort dependencies
    When predicates are mutated or a dependency fails or work is replaced
    Then copied inputs survive and failed queries admit no pending objects
