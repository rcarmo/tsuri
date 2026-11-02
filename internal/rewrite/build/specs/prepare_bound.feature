@TSURI-007.6 @TSURI-007.7 @SC-073
Feature: Bounded stored preparation
  Scenario: A sparse edit of ten thousand documents avoids a corpus scan
    Given a committed ten thousand document generation
    When one document title is changed
    Then one holder is loaded and analysed without reading a fragment
    And the exact public and private delta matches complete builds
    And installed payload counts and bytes match the filesystem changes
