@seed-exempt @TSURI-007
Feature: Private immutable records support path-local updates
  @SC-040
  Scenario: An edit reuses private records without loading the complete corpus
    Given private record trees containing 1000 and 10000 documents
    When I replace one document record
    Then at most 100 tree nodes are read and written for either corpus
    And the old root still returns the old owned record
    And an unchanged replacement retains the root and writes no nodes
    And a deletion removes only its key
    And rebuilding the same records produces the same root

  @SC-060
  Scenario: Root handoff rejects stale, cancelled and corrupt candidates
    Then the private root handoff fixture verifies stale parents cancellation corruption and reopening

  @SC-041
  Scenario: Verified-parent handoff checks only changed closure
    Then the verified private delta fixture checks bounded admission and trust failures

  @SC-042
  Scenario: Persistent document routes survive edits removals and profile moves
    Then the persistent document fixture verifies stable IDs and exact delta memberships

  @SC-043
  Scenario: Actual analysed fields drive persistent affected posting routes
    Then the analysed document adapter fixture verifies lazy changed analysis and routed postings

  @SC-044
  Scenario: Changed analysed routes rebuild only their postings trees
    Then the routed term fixture verifies exact postings block reuse and obsolete term removal

  @SC-045
  Scenario: Common term edits read only the affected numeric bucket
    Then the bucket posting fixture verifies bounded member reads and unchanged bucket reuse

  @SC-046
  Scenario: Posting directory updates preserve unrelated numeric branches
    Then the numeric directory fixture verifies path-local changes and exact roots

  @SC-047
  Scenario: Field totals and query statistics follow changed documents
    Then the field statistics fixture verifies exact totals and bucket-local lengths

  @SC-048
  Scenario: Lexical wrapper lookups retain unrelated branches
    Then the lexical delta fixture verifies prefix keys and canonical path-local roots

  @SC-049
  Scenario: Compressed lexical routes support long keys in the native reader
    Then the compressed lexical fixture verifies long-key deltas and native search parity

  @SC-050
  Scenario: Incremental columns preserve lazy display and owned result data
    Then the result column fixture verifies native search excerpts and language moves

  @SC-051
  Scenario: Sparse sort column deltas preserve types and unaffected buckets
    Then the record sort fixture verifies sparse values type conflicts and removal

  @SC-052
  Scenario: Incremental filter lookup preserves native filtering and sorting
    Then the record filter fixture verifies native facets filters and sorted search

  @SC-053
  Scenario: Record generations publish head-last and recover after interruption
    Then the record publication fixture verifies generation search no-op conflicts and recovery

  @SC-054
  Scenario: Generation registry updates do not enumerate private bucket records
    Then the registry delta fixture verifies retained profiles and removed declarations

  @SC-055
  Scenario: CLI search returns field-local excerpts without fabricated body matches
    Then the CLI field output fixture verifies body title and selected metadata displays

  @SC-056
  Scenario: Record publication rejects unbound generations and arbitrary staging writes
    Then the record audit fixture rejects forged noops manifest drift and extraneous paths

  @SC-057
  Scenario: Legacy CLI preparation explicitly selects searchable fields
    Then the staged CLI field fixture verifies preparation publication and metadata search

  @SC-058
  Scenario: Published EN PT fields work through the real Chromium client
    Then the field demo browser fixture verifies local fields phrase isolation filters sorts and paging

  @SC-059
  Scenario: Record browser bundles reach the normal interactive preview
    Then the interactive record preview fixture verifies bootstrap fields links and load more
