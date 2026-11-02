@TSURI-007.8 @TSURI-007.9 @SC-073
Feature: Publication plan envelopes bind immutable state
  Scenario: An initial prepared candidate has a valid envelope
    Given a prepared candidate and its immutable source
    When its pointer head manifest and object declarations are checked
    Then the envelope is accepted without changing the source

  Scenario: Forged envelope identities and object boundaries fail
    Given a prepared candidate and its immutable source
    When identity bytes roles or client declarations are forged
    Then the envelope is rejected before publication

  @SC-008
  Scenario: An unchanged envelope has no writable delta
    Given a committed generation and its unchanged plan
    When an object or pointer change is added to that plan
    Then the envelope is rejected before publication
