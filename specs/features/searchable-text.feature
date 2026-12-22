Feature: Searchable fields use independent plain-text token coordinates
  @TSURI-003 @TSURI-004 @SC-029 @native @fields
  Scenario: Plain-text field analysis preserves local spans and shared linguistic rules
    Given independently reviewed plain-text fields with Unicode and HTML-like text
    When I analyse each field separately under the existing language profiles
    Then each field has the handwritten display text, local positions, spans and terms
    And empty or punctuation-only fields have no terms and malformed UTF-8 has no partial output
    And field postings keep shared keys in separate positions and posting-local word counts
    And duplicate or invalid field identities fail without partial postings
    When I derive document fields with selected description metadata
    Then body, metadata title and selected metadata have independent weighted positions
    And absent or unselected metadata creates no searchable field
    And invalid selections and malformed selected text fail without partial fields
    And the manifest preserves field isolation in a shared terms root and rejects invalid field membership
    And the field-aware reader admits the canonical field generation and rejects an unsupported major
    And field tree emission preserves local postings and URL-free sparse statistics
