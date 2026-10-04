Feature: TSURI-003 and TSURI-004 linguistic analysis
  Tsuri derives display tokens, positions and retrieval keys from extracted
  text using an English, Portuguese or unknown language profile.

  @TSURI-003 @TSURI-004 @SC-024 @analysis @native
  Scenario Outline: Native analysis meets reviewed language vectors
    Given the HTML fixture "<html>"
    And the reviewed analysis vector "<expected>"
    When I extract and analyse it with the Tsuri analyser
    Then the display text and token spans equal the reviewed vector
    And the analysis record equals the reviewed vector
    And each reviewed query analyses to its reviewed terms
    And each reviewed query word matches its reviewed document positions

    Examples:
      | html                                      | expected                                           |
      | testdata/fixtures/analysis/en.html        | testdata/fixtures/analysis/en.expected.json        |
      | testdata/fixtures/analysis/pt.html        | testdata/fixtures/analysis/pt.expected.json        |
      | testdata/fixtures/analysis/unknown.html   | testdata/fixtures/analysis/unknown.expected.json   |
