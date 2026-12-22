@SC-021 @SC-026 @SC-029 @SC-030 @TSURI-009.1 @TSURI-009.10 @TSURI-009.11 @TSURI-009.26
Feature: Staged text queries and field ranking
  This slice covers text queries and relevance pages, without filters, sorts, facets or lazy data.

  Scenario: Syntax and fields determine eligible documents
    Given reviewed Unicode words, quotes and prefix syntax
    When queries match complete clauses across separate field trees
    Then documents satisfy every clause and phrases stay inside one field
    And compact responses fetch no statistics, values or fragments

  Scenario: Full field DF determines reviewed scores
    Given hand-counted field lengths and independent ranking vectors
    When native and staged queries rank conjunctions and phrases
    Then scores match the vectors before intersection and ties use canonical URLs
    And fields keep local lengths, positions and maximum effective weights

  Scenario: Pages materialise only selected locations
    Given a sparse-ID corpus with matching documents outside a page
    When relevance pages select their exact totals and bounds
    Then only selected results own capped independent slices and references
    And changing results cannot affect cached postings or another query

  Scenario: A query owns refresh and suspended matching
    Given an expired snapshot and a suspended query
    When refresh or later dependencies fail, cancel or replace that query
    Then the query returns no partial response or pending objects
    And invalid page bounds and foreign supplies cannot begin or resume matching
