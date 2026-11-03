@SC-025 @SC-022 @TSURI-006.7 @TSURI-006.9
Feature: Encode and decode a bounded generation head
  This staged driver covers the native head codec, not browser bootstrap.

  Scenario: A head has canonical bytes and independent ownership
    Given a manifest reference and an optional trusted client entry
    When the head is encoded and decoded
    Then its bytes match the literal compact JSON vector
    And whitespace and property reordering preserve the same head
    And returned heads and bytes do not alias other calls

  Scenario: Invalid heads produce typed errors and no partial result
    Given malformed heads and invalid file references
    When the native head codec validates them
    Then size shape schema major and reference checks follow their precedence
    And duplicate unknown null and trailing JSON values are rejected
