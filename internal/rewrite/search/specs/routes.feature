@SC-005 @SC-026 @SC-028 @TSURI-006.10 @TSURI-006.12 @TSURI-006.15 @TSURI-006.16
Feature: Route staged reads through checked collection references
  This native reader slice covers routes, not browser or query acceptance.

  Scenario: Exact range and prefix routes load only intersecting leaves
    Given a public multi-level tree with reviewed ordered keys
    When native and staged routes read selected keys and ranges
    Then the results and fetch paths equal the independent range oracle
    And disabled tiny and warm caches preserve routed results

  Scenario: Cached records are checked against their current parent
    Given a public multi-level tree with reviewed ordered keys
    When a parent role range level count aggregate or context is forged
    Then routing fails with no leaf and no new cache admission
    And excessive depth and invalid bounds fetch no child

  Scenario: Route leaves are borrowed until the next advance
    Given a public multi-level tree with reviewed ordered keys
    When a route is suspended cancelled replaced or closed
    Then copied route metadata preserves ownership and releases leaf borrows
    And an unfinished route cannot complete its outer request
