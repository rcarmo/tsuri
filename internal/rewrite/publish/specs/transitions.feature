@TSURI-007.5 @TSURI-007.9 @SC-073
Feature: Independent private transition verification
  Scenario: Published changes determine the candidate private roots
    Given independently prepared initial and published transitions
    When private transitions are derived from their change sets
    Then every valid private root and registry matches without source writes

  Scenario: Well-formed private forgeries fail independent derivation
    Given a candidate with valid canonical envelope bytes
    When its document contribution registry or URL root is forged
    Then private transition verification rejects the candidate

  Scenario: Sparse verification avoids unaffected documents and fragments
    Given a published corpus with one changed holder
    When its private transition is independently verified
    Then only that holder is analysed and no stored fragment is read
