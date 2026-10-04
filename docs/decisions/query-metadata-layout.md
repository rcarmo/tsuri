# Query metadata layout

Status: implementation in progress. Refines TSURI-005, TSURI-006, TSURI-007 and TSURI-009 following the [Pagefind audit](pagefind-architecture-audit.md).

## Public records

Manifest schema `tsuri-manifest-v2` separates query values, fragment references and sort values. Readers retain v1 support for retained snapshots. The head/bootstrap schema and existing kinds 1–5 stay unchanged; unchanged postings, fragments and filters keep their bytes and digests.

| Kind | Record | Payload |
|---|---|---|
| 6 | Query values | `[profile, [doc_delta…], [url…], [word_count…]]` |
| 7 | Fragment references | `[profile, [doc_delta…], [digest…], [stored_size…], [decoded_size…]]` |
| 8 | Sort values | `[profile, field, type, [doc_delta…], [value…]]` |

Columns have equal nonzero lengths. IDs are sparse and strictly ascending: the first delta is absolute, later deltas are positive and accumulation must fit u32. No allocation uses the maximum ID. Existing URL, SHA-256, size, canonical numeric-text and field-name validation applies. Each profile has query-value and reference directory roots; sort roots are keyed by field. Postings may be absent when the profile has no searchable tokens. Profile presence and facets depend on live documents, not vocabulary.

A v2 manifest does not use the global v1 document-values tree. Its `documents` descriptor is zero. This explicit sentinel preserves the Go API while distinguishing formats. A reader rejects mixed v1/v2 roots. Every live ID occurs exactly once in query values and references within one profile. Sparse sort rows must name IDs in that profile and match the manifest's declared sort type.

## Loading

Opening loads head and manifest. A text query loads matching postings and filter paths, applies sparse predicates, then resolves query values for surviving IDs. Unsorted queries do not load reference, fragment or sort leaves. Explicit sorts load only the requested field. `data()` resolves the result's pinned reference and fragment. Results expose URLs before display loading; counts and facets cover the complete result set. Posting lengths must agree with query values.

URLs impose a per-result metadata cost for unpaginated common-term queries. This revision removes fragment hashes and unrelated sort fields from that cost. It does not assert a latency or heap target without a measurement.

## Incremental routing

Use fixed logical buckets `docID / DocsPerLeaf`, separately by profile and table (and by field for sorts). Group directory entries by logical bucket divided by fanout at each level. Insertions and removals must not shift unrelated groups by their ordinal position. Empty groups are omitted; sparse IDs never require empty arrays covering gaps.

Dirty query columns only when membership, profile, URL or length changes. Dirty reference columns when membership, profile or fragment descriptor changes. Dirty each sort field only when its membership, type or value changes. A display-only change may replace its fragment and reference bucket while reusing query/sort tables. Compare canonical encoded descriptors to reuse unchanged objects.

The first v1-to-v2 publication preserves source IDs and partition rules, constructs the new column trees and drops the old document-values tree from the new closure. Retained generations keep their previous metadata and matching client. No unchanged posting/filter/fragment needs a new encoding solely because the manifest schema changed.

## Verification

Before publication, recompute column roots from candidate state and verify complete live membership, lengths, URL agreement, sort types and reference/fragment closure. Full export and GC traverse all new roots, including lazy references. Partial or mixed tables fail closed.

Regression coverage must include sparse IDs near MaxUint32, termless filter-only profiles, lazy request traces, rank/count/facet parity, requested-sort-only loading, display-only/URL/sort/deletion updates, routing insertion below existing buckets and retained v1 snapshots. Run the same 10,000-page workload after integration.
