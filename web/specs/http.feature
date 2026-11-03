@SC-001 @TSURI-001 @TSURI-001.10 @TSURI-001.11
Feature: Static generation transport
  Scenario: Binary manifests and objects are immutable static files
    When the handler serves a canonical generation's file classes
    Then the head revalidates and binary files retain their bytes and media type

  Scenario: HTTP reads enforce their caller's bounds
    When the HTTP fetcher reads exact oversized missing and invalid paths
    Then bounded reads preserve typed size failures without following unsafe paths
