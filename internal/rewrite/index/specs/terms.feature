@TSURI-006 @SC-026
Feature: Deterministic field terms assembly
  These scenarios cover terms/postings assembly, not generation or query acceptance.

  Scenario: Surface dictionaries and posting runs are canonical
    Given assigned documents with variants and repeated occurrences
    When a field terms tree is assembled
    Then dictionary indices, DF, flags, lengths and position deltas are correct
    And reordering documents and terms produces identical objects

  Scenario: Large postings use the shared tree
    Given one retrieval key in many assigned documents
    When its complete inline body exceeds the inline limit
    Then the term references a canonical contextual postings tree
    And the emitted closure verifies without mutating the input

  @SC-073 @TSURI-007.7
  Scenario: A new surface leaves distant posting chunks unchanged
    Given ten thousand assigned documents share one retrieval key and surface
    When the first document gains an earlier-sorted surface
    Then distant posting chunks retain their exact stored bytes
