@SC-073 @TSURI-007.6 @TSURI-007.7
Feature: Prepare composes changed profile collections
  These scenarios cover public composition, not candidate persistence or publication.

  Scenario: Changed profiles equal a complete generation build
    Given assigned changes with previous private contribution records
    When replacements removals and profile moves are composed
    Then profile roots objects and releases equal a complete rebuild

  Scenario: Statistics retain zero fields and omit absent metadata
    Given configured metadata and documents with empty body and title
    When changed field contributions are composed
    Then document and word totals match the checked statistics roots

  Scenario: Candidate profiles keep one live sort type
    Given unchanged numeric holders in another profile
    When a changed profile proposes string holders for that field
    Then composition fails without returning a partial public delta

  Scenario: One document does not rebuild a large profile
    Given a large profile and one changed assigned document
    When only its previous and replacement contributions are composed
    Then unchanged fragments are not read and distant posting chunks are reused
