Feature: TSURI-005 public object format
  Tsuri stores postings, directories, document values and fragments as
  versioned, digest-named gzip CBOR objects and rejects defective objects
  before using any part of them.

  # A-SC025-008: the isolated exact-key postings-root codec (TSURI-005.22)
  # matches the reviewed five-field payload/four-field descriptor byte oracle,
  # handles positive u32 DF boundaries and analyser mismatches, and rejects
  # malformed fields with the documented precedence and no returned record.
  # Tree traversal and publication integration remain pending.
  @TSURI-005 @SC-025 @format @native
  Scenario: Format goldens round-trip, keep provenance and fail with typed errors
    Reusing gzip readers preserves CRC, size and single-member failures,
    subsequent valid decodes, independent output and concurrent ownership
    without reallocating work buffers per sequential decode (A-SC025-007).

    Given the format goldens "testdata/fixtures/format/cases.json"
    When I decode each golden with its descriptor
    And gzip writer reuse preserves canonical bytes and independent encoded outputs
    Then each valid golden decodes to its reviewed record
    And each valid golden re-encodes to its reviewed CBOR bytes and decodes again
    And the occurrences of key "ma" in "postings-pt" are:
      | doc | position | surface | weight | origin | kind | variant |
      | 3   | 15       | mão     | 24     | 0      | 0    | false   |
      | 3   | 17       | mãos    | 24     | 0      | 0    | false   |
      | 3   | 21       | má      | 24     | 0      | 0    | false   |
      | 7   | 0        | mãos    | 168    | 1      | 0    | false   |
      | 7   | 2        | mãos    | 168    | 1      | 0    | false   |
    And the occurrences of key "maos" in "postings-pt" are:
      | doc | position | surface | weight | origin | kind | variant |
      | 3   | 13       | maos    | 24     | 0      | 0    | false   |
      | 3   | 17       | mãos    | 24     | 0      | 0    | true    |
    And the occurrences of key "🐟" in "postings-pt" are:
      | doc | position | surface | weight | origin | kind | variant |
      | 7   | 4        | 🐟      | 24     | 2      | 8    | false   |
    And the distinct occurrences of keys "ma maos" in "postings-pt" document 3 are at positions "13 15 17 21"
    And analysing "runsRunning" as "en" and encoding its postings keeps key "run" at position 0 with surfaces "running runs" as one distinct occurrence
    And "postings-analyser-v0" is rejected for analyser "tsuri-analysis-v1" and profile "pt" with code "incompatible_analyser"
    And each defective golden fails with its code and returns no record:
      | case                     | code              |
      | unsupported-major        | unsupported_major |
      | incorrect-digest         | digest_mismatch   |
      | truncated                | truncated         |
      | integer-overflow         | overflow          |
      | invalid-text-span        | invalid_span      |
      | duplicate-document-id    | duplicate         |
      | non-canonical-integer    | non_canonical     |
      | unordered-keys           | order             |
      | trailing-gzip-data       | malformed         |
      | decoded-size-understated | size_limit        |
      | kind-mismatch            | kind_mismatch     |
      | null-doc-values          | malformed         |
      | null-fragment-anchors    | malformed         |
      | null-term-surfaces       | malformed         |
      | empty-doc-values         | invalid           |
      | filter-unordered          | order             |
      | filter-nul-field          | invalid           |
      | filter-no-documents       | invalid           |
      | filter-zero-delta         | order             |
      | sort-non-canonical-number | invalid           |
      | sort-unordered-fields     | order             |
      | sort-unknown-type         | invalid           |
      | fragment-duplicate-meta   | duplicate         |
      | fragment-empty-filter     | invalid           |
    And encoding invalid UTF-8 in a fragment title fails with code "malformed"
    And the exact-key postings root matches its independent envelope and rejects zero document frequency
