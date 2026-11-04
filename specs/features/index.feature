Feature: TSURI-006 native index build and query

  Builds a canonical generation from the reviewed fixture corpus and queries it
  with the native search engine (docs/spec/TSURI-006-index.md).

  @TSURI-006 @TSURI-007 @TSURI-009 @SC-026 @index @native
  Scenario: A fixture corpus builds deterministically and answers reviewed queries
    Native continuations cover32 handwritten prefix occurrences at sparse
    IDs7 and4294967295, zero disabled-cache retention and atomic failure at
    the last canonical term leaf (A-SC026-010), staged
    descriptor identity and progress (A-SC026-011), interleaved request ownership
    and teardown (A-SC026-012), independent exact/range/Unicode-prefix and
    sparse numeric tree routes, bounded depth and gap/forgery rejection
    (A-SC026-013), query admission preserved across fragment failure and
    atomic data refresh checkpoints (A-SC026-014),
    mixed inline/chunked exact, prefix and phrase clauses with independent
    sparse IDs, positions, weights and complete-DF BM25 scores across
    direct/staged cache budgets (A-SC026-015), and warmed object lookup
    with zero lookup allocations, two ownership polls and one contextual
    check while preserving cancellation (A-SC026-016).
    Chunked posting rows preserve IDs0/7/4294967295, local surfaces, complete
    origin/kind/variant occurrences, independent DF/word counts, canonical CDC
    boundaries, exact edit/release sets and unchanged chunks (A-SC026-017).
    Pending/resident posting chunks recheck analyser, profile, field, term,
    descriptor and parent context without I/O (A-SC026-018). Canonical posting
    routes preserve independent interval paths, IDs0/7/4294967295, stable needs,
    increasing tokens and atomic late failures (A-SC026-019). Field matching
    preserves exact/prefix/phrase results and rejects a corrupt final posting
    chunk (A-SC026-020). Deep verification visits the complete nested public
    closure, returns no partial paths after a late missing/corrupt posting
    chunk and completes after repair (A-SC026-021). Shared tree assembly is deterministic,
    caller-owned and concurrent; fixed role parameters, exact full-build edit
    parity and malformed/cancelled input rejection are checked (A-SC026-022).
    A title-only edit reuses a canonically chunked body tree without body
    upload/release. Delta verification rejects stale-weight and wrong-field
    canonical trees after envelope/private checks, and missing reachable
    reused posting chunks before host I/O (A-SC026-023). Exact additions and
    releases reject orphan posting objects and absent delta entries while
    preserving private bytes and returning no receipt (A-SC026-024).
    Verified Publish/Commit of two chunked generations retains stable IDs,
    exact complete-build bytes and exported public closure. Old queries/data
    work inside retention; interval collection removes obsolete posting chunks
    using the exact public/private membership worklists of TSURI-008,
    preserves reused chunks and permits expired-reader refresh (A-SC026-025).

    Given the index fixture corpus "testdata/fixtures/index/corpus.json"
    When I build it twice with canonical chunking and reversed document input order
    Then both builds have identical files and head
    And every file reachable from the head exists with its declared digest and no other file is written
    And the reviewed queries in "testdata/fixtures/index/expected.json" return the reviewed URLs, positions and scores
    And a cold locality query reads exactly its descriptor-routed terms without statistics, values or fragments
    And requesting the first result's data reads exactly its statistics route, values route and fragment
