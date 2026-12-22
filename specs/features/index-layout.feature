Feature: Single-writer layout, packed Major 3 records and parallel query stages
  @TSURI-006 @SC-072 @native @benchmark
  Scenario: Representative R10k corpus meets ratified build, storage and cold-query budgets
    Given the seeded 10000-page R10k corpus averaging roughly 2000 source words per page
    When initial build, one-page updates, no-op update and cold queries run in a 1 GiB cgroup
    Then build and one-page update wall times and peak RSS meet the ratified budgets
    And public closure bytes and private record-cache ratio meet the ratified ceilings
    And cold queries meet the ratified RTT stage, request count and compressed byte ceilings
    And no-op writes zero objects and leaves head.json untouched

  @TSURI-007 @TSURI-008 @TSURI-010 @SC-074 @native @fault
  Scenario: Local 3-state journal recovery and two-pass sync prevent broken heads
    Given crashes injected between prepared, objects-written and head-replaced states
    When local publication into --index-dir is reopened or synced in two passes to a mirror
    Then readers never observe a head.json whose manifest or objects are missing
    And two-pass sync copies objects before head.json and deletes obsolete files only after head replacement

  @TSURI-007 @TSURI-008 @SC-075 @native
  Scenario: Binary ID registry quarantines released IDs across retained generations
    Given removed IDs and retained generations on both sides of their release revisions
    When returning holders and new source keys are allocated together
    Then retained generations prevent protected IDs passing to another holder
    And returning protected holders restore their IDs before new-key allocation
    And eligible IDs are allocated lowest first to new keys in byte order without a record scan
    And uint32 exhaustion returns id_exhausted without partial assignments or registry changes

  @TSURI-006 @TSURI-007 @SC-080 @native
  Scenario: Single-writer record cache and clean-leaf reuse equal an uncached full rebuild
    Given a published index in --index-dir and a private record cache
    When documents are added, edited, unchanged or removed
    Then unchanged fingerprints skip HTML extraction, word analysis and fragment encoding
    And clean leaves overlapping zero dirty keys reuse existing --index-dir descriptors without re-compression
    And check --deep rebuilds without clean-leaf reuse and produces identical manifest and object digests

  @TSURI-005 @TSURI-006 @SC-081 @native
  Scenario: Format Major 3 ProfileIndex packs postings and spans without StatsLeaf or ValuesLeaf reads
    Given a multi-language corpus built in Format Major 3
    When single-language queries and result data calls execute on a cold engine
    Then only the queried language's ProfileIndex is loaded during bootstrap
    And ranking and canonical-URL tie-breaking resolve from ProfileIndex without StatsLeaf or ValuesLeaf fetches
    And front-coded term keys, per-term surfaces and delta-encoded fragment spans decode to exact reviewed results

  @TSURI-006 @TSURI-012 @SC-082 @browser
  Scenario: Synchronous non-JSPI worker executes parallel fetch stages across browsers
    Given the TinyGo WASI core with zero poll_oneoff imports and the standard Web Worker adapter
    When cold multi-term queries and ten result snippets run in Chromium, Firefox and WebKit without JSPI
    Then ProfileIndex prefetches in parallel with core.wasm compilation
    And leaf reads and snippet fragment fetches execute in concurrent batches rather than serial steps
    And zero-map streaming scoring returns exact reviewed hits and UTF-16 highlights

  @TSURI-009 @SC-083 @native
  Scenario: Synchronous search.Run breaks ties by canonical URL and merges multi-profile queries
    Given documents with equal BM25 scores across English and Portuguese profiles
    When search.Run executes single-profile and multi-profile requests
    Then equal scores break deterministically by canonical URL then document ID with zero extra fetches
    And multi-profile queries rank within each profile and merge by normalised score against reviewed vectors
