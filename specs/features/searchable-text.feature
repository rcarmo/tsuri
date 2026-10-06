Feature: Searchable fields use independent plain-text token coordinates
  @TSURI-003 @TSURI-004 @SC-029 @native @fields
  Scenario: Plain-text field analysis preserves local spans and shared linguistic rules
    Given independently reviewed plain-text fields with Unicode and HTML-like text
    When I analyse each field separately under the existing language profiles
    Then each field has the handwritten display text, local positions, spans and terms
    And empty or punctuation-only fields have no terms and malformed UTF-8 has no partial output
    And field postings keep shared keys in separate positions and local length tables
    And duplicate or invalid field identities fail without partial postings
    When I derive document fields with selected description metadata
    Then body, metadata title and selected metadata have independent weighted positions
    And absent or unselected metadata creates no searchable field
    And invalid selections and malformed selected text fail without partial fields
    And the v5 field manifest preserves independent roots and rejects invalid field membership
    And earlier schemas reject field roots and the body-only reader rejects v5
    And field tree emission preserves local postings and URL-free sparse lengths
    And private field checkpoints reconstruct exact roots and reject corrupted closure without changing v4 inventory
    And explicit field emission migrates v4 once and preserves selection across no-op and changed batches
    And candidate field pages preserve all-match facets and materialise only selected local locations
