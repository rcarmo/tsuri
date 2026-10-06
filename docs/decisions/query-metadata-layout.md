# Query metadata layout

Status: implementation in progress. Refines TSURI-005, TSURI-006, TSURI-007 and TSURI-009 following the [Pagefind audit](pagefind-architecture-audit.md).

## Public records

Current builders emit `tsuri-manifest-v4`, adding a required per-profile query-stats directory. The original column schema `tsuri-manifest-v2` separates query values, fragment references and sort values. Readers retain v1 support for retained snapshots. The head/bootstrap schema and existing kinds 1–5 stay unchanged; unchanged postings, fragments and filters keep their bytes and digests.

| Kind | Record | Payload |
|---|---|---|
| 6 | Query values | `[profile, [doc_delta…], [url…], [word_count…]]` |
| 7 | Fragment references | `[profile, [doc_delta…], [digest…], [stored_size…], [decoded_size…]]` |
| 8 | Sort values | `[profile, field, type, [doc_delta…], [value…]]` |
| 10 | Query stats | `[profile, [doc_delta…], [word_count…]]` |

Columns have equal nonzero lengths. IDs are sparse and strictly ascending: the first delta is absolute, later deltas are positive and accumulation must fit u32. No allocation uses the maximum ID. Existing URL, SHA-256, size, canonical numeric-text and field-name validation applies. Each profile has query-value and reference directory roots; sort roots are keyed by field. Postings may be absent when the profile has no searchable tokens. Profile presence and facets depend on live documents, not vocabulary.

A v2 manifest does not use the global v1 document-values tree. Its `documents` descriptor is zero. This explicit sentinel preserves the Go API while distinguishing formats. A reader rejects mixed v1/v2 roots. Every live ID occurs exactly once in query values and references within one profile. Sparse sort rows must name IDs in that profile and match the manifest's declared sort type.

## Loading

Opening loads head and manifest. A text query ranks directly from matching postings and applies sparse predicates without page-value lookup. Filter-only queries load query stats for selected candidate IDs. Unsorted queries do not load reference, fragment or sort leaves. Explicit sorts load only the requested field. Initial results contain IDs, scores and matching locations; `data()` resolves URLs and display data through the pinned lazy reference. Counts and facets cover every match; optional engine pages materialise locations only for selected results. Lazy data validates posting/reference lengths against page values.

Stats contain no URL, fragment or display fields. Private state persists stats leaves in fixed ID buckets. An unchanged v3 state migrates once, preserving postings and lazy columns; the next batch is a no-op. Shared validation reconstructs stats from live records and checks exact inventory and publication roots. Public verification compares complete stats membership and lengths with page values; export and retention reachability include stats. Native/race suites and four contract scenarios / 33 steps pass. Client `992ce6eaef37ad0d` passes seven Chromium scenarios / 43 steps. Explicit export checks include every stats directory/leaf byte-for-byte; retained stats are protected from GC and expired stats become collectible in disposable fixtures. Typed decoding of 4,096 rows measures 32,834 bytes / four allocations / 81.95 µs, versus reflection 74,417 bytes / 12 allocations / 785.88 µs (20 iterations). Removing the copied envelope magic reduced a meaningful five-allocation failure to four. For the repetitive long-URL fixture, 4,096 stats rows occupy 12,308 raw / 241 gzip bytes versus 720,919 / 12,842 for page values; this compression ratio is fixture-specific. Current ordinary runtime `bcf91b05cb9497b7` measures 90.5 MiB peak with automatic GC pacing; see [runtime measurements](browser-runtime.md).

## Incremental routing

Use fixed logical buckets `docID / DocsPerLeaf`, separately by profile and table (and by field for sorts). Group directory entries by logical bucket divided by fanout at each level. Insertions and removals must not shift unrelated groups by their ordinal position. Empty groups are omitted; sparse IDs never require empty arrays covering gaps.

Dirty query columns only when membership, profile, URL or length changes. Dirty reference columns when membership, profile or fragment descriptor changes. Dirty each sort field only when its membership, type or value changes. A display-only change may replace its fragment and reference bucket while reusing query/sort tables. Compare canonical encoded descriptors to reuse unchanged objects.

The first v1-to-v2 publication preserves source IDs and partition rules, constructs the new column trees and drops the old document-values tree from the new closure. Retained generations keep their previous metadata and matching client. No unchanged posting/filter/fragment needs a new encoding solely because the manifest schema changed.

## Verification

Before publication, recompute column roots from candidate state and verify complete live membership, lengths, URL agreement, sort types and reference/fragment closure. Full export and GC traverse all new roots, including lazy references. Partial or mixed tables fail closed.

Regression coverage must include sparse IDs near MaxUint32, termless filter-only profiles, lazy request traces, rank/count/facet parity, requested-sort-only loading, display-only/URL/sort/deletion updates, routing insertion below existing buckets and retained v1 snapshots. Run the same 10,000-page workload after integration.
