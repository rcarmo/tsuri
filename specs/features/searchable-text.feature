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
    And private field checkpoints reconstruct exact roots and reject corrupted closure without changing published state
    And configured field emission preserves selection across no-op and changed batches and requires complete input for a selection change
    And candidate field pages preserve exact totals and all-match facets with owned selected local locations and no eager page reads
    And a disposable host publishes, commits and verifies the exact public field closure with lazy title and metadata results
    And an English edit preserves Portuguese profile roots and analyses only the changed document
    And a title edit within one profile preserves unchanged holder fingerprints and matches a complete generation
    And a title-only edit preserves body term rows without installing body posting chunks
    And sparse profile statistics change only the edited title length and match an independent tree
    And canonical field term edits preserve distant posting chunks and exact full-build bytes
    And durable field preparation preserves distant canonical posting chunks and exact full-build bytes
    And durable lexical preparation preserves at least two unchanged leaves among three canonical leaves
    And independently read private snapshots and decoded field plans own every mutable component
    And private pointer and preparation handoff JSON preserve exact canonical bytes without stored mutation
    And canonical posting assembly preserves all ten thousand occurrences within four MiB
    And document analysis preserves 300 plain-word tokens within 96 KiB
    And canonical posting rows reserve exactly the distinct document count
    And title-only preparation assembles changed title postings and retains exact body and metadata postings
    And exact retained posting comparison allocates no temporary maps
    And canonical input normalisation owns 300 scalar tokens and anchors within one hundred allocations
    And the active fuzz gate observes record decoding and plain-text analysis executions
    And differential cross-build and asset gates observe every required execution and current assets
    And canonical two-field single-clause ranking preserves ten thousand exact results within eleven thousand allocations
    And canonical sparse conjunction ranking preserves complete frequencies within one hundred allocations
    And canonical sparse cross-field ranking preserves complete frequencies and owned local coordinates within 512 KiB
    And lazy title display extraction preserves 300 token coordinates within five hundred allocations
    And browser query dependencies exclude HTTP TLS and runtime regular expressions
    And canonical two-field candidate ranking preserves all matches within four million bytes
    And canonical single-field candidate ranking preserves exact scores within two and a half million bytes
    And canonical first-block word-count recording stays within two hundred thousand bytes and preserves conflicting lengths
    And canonical forward-prefix matching preserves ten thousand holders within eleven thousand allocations
    And canonical prefix surface factors preserve Unicode and variant vectors within two hundred and fifty allocations
    And canonical overlapping phrase output preserves ten thousand holders within five hundred allocations
    And canonical multi-clause candidate ranking packs ten thousand documents within two hundred and fifty allocations
    And canonical multi-clause single-field candidate ranking stays within one million nine hundred thousand bytes
    And canonical candidate handoff and selection use at most one hundred allocations for ten thousand documents
