Feature: TSURI-002 HTML extraction
  Tsuri extracts visible search text from standalone HTML before analysis.

  @TSURI-002 @SC-023 @extraction @native
  Scenario: HTML extraction preserves reviewed visible text and ignores non-searchable subtrees
    Given the HTML fixture "testdata/fixtures/extraction/inline-ignore.html"
    And the reviewed extraction vector "testdata/fixtures/extraction/inline-ignore.expected.json"
    When I extract it with the Tsuri HTML extractor
    Then the extraction record equals the reviewed vector
    And ignored, script and style text contributes no searchable occurrence
