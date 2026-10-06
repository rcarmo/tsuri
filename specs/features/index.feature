Feature: TSURI-006 native index build and query

  Builds a generation from a fixture corpus with index.Build and queries it
  with the native search engine (TSURI-006 index, docs/spec/TSURI-006-index.md).

  @TSURI-006 @TSURI-007 @TSURI-009 @SC-026 @index @native
  Scenario: A fixture corpus builds deterministically and answers reviewed queries
    Prefix expansion also consumes each decoded leaf before loading the next;
    prefix-only decoded terms are not retained outside the bounded cache.
    A late invalid leaf still rejects the complete query (A-SC026-010).
    Staged loading preserves progress with caching disabled and rejects stale
    supply or conflicting descriptors after eviction (A-SC026-011).
    Interleaved supplies retain one cache node per digest. Request replacement
    releases pending objects and descriptor history, preserves resident objects,
    and rejects old tokens at the new cursor (A-SC026-012).
    Exact routing preserves inclusive ranges, gaps, containing-leaf semantics,
    depth-32 success/depth-33 failure, attempted descriptors, contextual cache
    validation and rollback at any cache budget (A-SC026-013).
    Lazy result data preserves copied positions/weights, independent reference
    and fragment cache commits, and both refresh checkpoints (A-SC026-014).
    Staged clause matching preserves variants, prefix weights, overlapping
    phrases and sparse IDs without replay or prefix-term retention (A-SC026-015).
    Successful warmed record lookup allocates no error-path string and preserves
    both cancellation polls and contextual validation (A-SC026-016).
    The hot-term partitioner preserves complete sparse-ID documents, local
    delta/surface validity, deterministic numeric splits and unrelated bucket
    bytes; singletons may exceed the soft target but not hard encoding limits
    (A-SC026-017, docs/decisions/hot-term-layout.md; integration pending).
    Shared hot-tree assembly returns deterministic complete wrapper/directory/
    block closure matching handwritten sparse occurrences (A-SC026-022).
    Layout gates, complete reused wrapper validation and exact sized inventories
    reject stale occurrences, missing dependencies and orphan paths
    (A-SC026-023/024). Public v3 wrappers share full/incremental assembly and
    retain complete verified block trees (A-SC026-025).
    Hot-document context rejects wrong keys, profiles, numeric bounds and
    wrapper count overflow without confusing lexical/document roles
    (A-SC026-018; emission and traversal integration pending).

    Given the index fixture corpus "testdata/fixtures/index/corpus.json"
    When I build it twice with one term per postings leaf and two document IDs per query-value bucket
    Then both builds have identical files and head
    And every file reachable from the head exists with its declared digest and no other file is written
    And the reviewed queries in "testdata/fixtures/index/expected.json" return the reviewed URLs, positions and scores
    And searching "boats" in "en" fetches one postings leaf, one query-value leaf and no fragment reference, fragment or sort leaf
    And requesting the first result's data fetches only its reference path and fragment
    And partitioning sparse hot postings preserves the reviewed complete occurrences and unrelated bucket bytes
    And private hot postings validate complete reused closure and reject undeclared layout or stale occurrences
    And the current generation emits verified v3 hot wrappers and complete document block trees
