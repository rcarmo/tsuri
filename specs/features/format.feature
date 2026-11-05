Feature: TSURI-005 public object format
  Stored objects use canonical gzip CBOR with descriptor and context validation.
  Independent fixtures cover all 13 public and private kinds.

  @TSURI-005 @SC-025 @format @native
  Scenario: Format goldens round-trip, keep provenance and fail with typed errors
    Given the 95 independent codec cases in "testdata/fixtures/format/cases.json"
    When I decode every codec case with its descriptor and context
    Then every valid codec case matches its reviewed record across all 13 kinds
    And every valid codec case re-encodes to its independent CBOR digest and round-trips
    And the posting chunk preserves these handwritten occurrence coordinates:
      | doc | position | surface | weight | origin | kind | variant |
      | 3   | 15       | mão     | 24     | 0      | 0    | false   |
      | 3   | 17       | mãos    | 24     | 0      | 0    | false   |
      | 3   | 21       | má      | 24     | 0      | 0    | false   |
      | 7   | 0        | mãos    | 168    | 1      | 0    | false   |
      | 7   | 2        | mãos    | 168    | 1      | 0    | false   |
    And inline posting flags preserve compound and variant emoji provenance
    And analyser profile and field mismatches fail with incompatible_analyser and no record
    And every defective codec case returns its reviewed failure code and no record
    And encoding invalid UTF-8 and reader-invalid records returns no bytes or descriptor
    And sequential gzip reuse preserves failures independent records and encoded bytes
    And concurrent codec calls retain caller-owned input records and encoded outputs
    And encoded objects retain no unused backing buffer capacity
    And every independently encoded other major fails with unsupported_major and no record
    And all three private kinds fail with descriptor in a public context
    And digest byte strings of zero 31 and 33 bytes fail with malformed and no record
