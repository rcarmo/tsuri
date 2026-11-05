# Index layout

Status: **proposed**. Parameters are provisional until measured on the reference corpus (phase M0 in [IMPLEMENTATION.md](../IMPLEMENTATION.md)).

Requirements: TSURI-005, TSURI-006, TSURI-007, TSURI-008.

## Decision

Tsuri has one public layout, one private store and one update pipeline.

Every ordered collection is stored as a **content-defined chunked tree** (CDC tree). That covers term postings, large posting lists, filter memberships, document statistics and values, sort values and private document records. Separate private keys-role roots index source keys and live URL owners, so both identities can be checked within changed routes. All trees use the same chunking rule, node record and edit algorithm.

A generation is one immutable manifest that embeds the top level of each tree. Switching the head is the only public commit point. The layout is sized for a reference corpus of 65,536 pages.

## Requirements driving the design

- **Live data only.** A generation never contains tombstones, overlays or removed documents' data (SPEC §4). A removal rewrites the chunks that held the document.
- **Small public deltas.** An edit should publish objects in proportion to the keys it changes, not to the corpus.
- **Bounded private work.** Preparing and verifying an update must not scan the corpus.
- **Few requests per query.** A cold exact-word query should need only a couple of objects per field.
- **Verifiable equivalence.** An incremental update must be provably equal to a full rebuild.

## Principles

1. **History independence.** Chunk boundaries depend only on current content. An incremental update and a full rebuild of the same live corpus, with the same ID assignment, give byte-identical objects and manifests. Equivalence is therefore a byte comparison, and a deep audit is a rebuild followed by a digest comparison.
2. **Locality.** An edit rewrites the chunks that contain changed entries, plus the nodes on their paths to the root. Unchanged chunks keep their digests and are neither uploaded nor verified again.
3. **Flat reads.** The manifest embeds each tree's root level. At 65,536 pages, a cold exact-term lookup needs one internal node and one leaf per field.
4. **One codec.** Manifests, public objects and private records share one envelope.

## Reference corpus and parameters

The reference corpus `R65k` is generated deterministically by `cmd/refcorpus` (M0, TSURI-006.17–.20). It has:

- 65,536 live pages, in English and Portuguese;
- a mean of 800 display tokens per page, with a Zipf-distributed vocabulary;
- body, title and two metadata fields;
- three filter fields and two sort fields.

Initial parameters, in encoded payload bytes before gzip:

| Parameter | Value | Reason |
|---|---|---|
| Leaf chunk target / min / max | 64 KiB / 16 KiB / 256 KiB | Fewer cold requests; edits rewrite larger leaves (`pagefind-application.md`) |
| Internal node target / min / max | 64 KiB / 16 KiB / 256 KiB | About 1,000 entries per node, so most trees are one or two levels |
| Inline posting limit | 4 KiB | Larger posting lists become doc-keyed trees; 16 and 64 KiB gave no request gain |
| Posting chunk target / min / max | 64 KiB / 16 KiB / 256 KiB | Fewer chunk reads for common terms; larger rewrite per changed term |
| Root limit | 4 KiB | Embedded roots keep the manifest small |
| Document ID | `uint32`, dense | Reused only after quarantine (TSURI-007.5) |

## Cost model at R65k

These are estimates; M0 replaces them with measurements.

| Quantity | Estimate |
|---|---|
| Body postings, encoded | 40–60 MiB |
| Body leaves | 5,000–7,500 |
| Body internal nodes | About 25, under an embedded root |
| Title and metadata trees | One internal level, or none |
| Statistics tree | About 80 leaves |
| Values tree | About 800 leaves and 4 internal nodes |
| Manifest | ≤ 64 KiB stored |

| Operation | Requests or writes |
|---|---|
| Bootstrap | head + manifest (2 requests), then client assets |
| Cold exact word, ordinary term | 2 requests per field (internal node + leaf); 1 when the tree has no internal level |
| Cold exact word, chunked term | 2 + the number of posting chunks |
| `data()` for one result | Values leaf (+1 internal node when not cached), plus the fragment |
| Edit one page with *k* changed keys | About *k* leaves, plus affected internal nodes, one chunk per changed large term, one statistics, values and sort leaf each, affected filter leaves, the fragment, the manifest and the head |
| No-op | 0 objects, no head write |

An edited page with 400 distinct keys writes several hundred small objects, about 2–7 MiB encoded. Batching shares leaves, so cost grows more slowly than the number of pages. Large terms dominate the bytes.

## Alternatives considered

| Alternative | Rejected because |
|---|---|
| Lexical leaves with persisted range bounds | Shape depends on edit history, so an incremental build cannot equal a full build byte for byte |
| Fixed-depth radix over the `uint32` ID space | Constant depth even for tiny sites; many sparse directory objects |
| Fixed document-ID buckets | Bucket boundaries ignore row sizes; sparse IDs produce uneven objects |
| Base plus delta overlay with compaction | Needs published tombstones or stale postings; violates SPEC §4 and the privacy rule for removed pages |
| Hash-partitioned term buckets | Loses the lexical order that prefix routing needs (TSURI-009.6) |
| B-tree with split/merge on edit | Shape depends on insertion order, so the tree is not history-independent |

## Consequences

- One writer pipeline: `prepare`, `publish` and `update`.
- Readers reject every other format major.
- Delta verification bounds publication cost. The deep audit is a full rebuild compared by digest.
- GC uses per-object generation intervals, not whole inventories.

## Open questions

These are settled by measurement:

1. Whether to split positions out of chunked posting lists. This would roughly halve edit bytes, but needs positions to deduplicate multi-key query words (TSURI-005.9).
2. The final chunk targets, balancing edit bytes against cold-query requests.
3. Whether title and metadata trees should share one tree with a field prefix.
4. The compressed manifest size at R65k, against the bootstrap budget.

## Evidence

None yet. M0 provides the first measurements.
