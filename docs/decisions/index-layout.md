# Index layout

Status: **proposed**. Parameters are provisional until measured on the reference corpus (phase M0 in [IMPLEMENTATION.md](../IMPLEMENTATION.md)).

Requirements: TSURI-005, TSURI-006, TSURI-007, TSURI-008.

## Decision

Tsuri has one public layout, one private store and one update pipeline.

Every ordered collection is stored as a **content-defined chunked tree** (CDC tree). That covers term postings, large posting lists, filter memberships, document statistics and values, sort values and private document records. Separate private keys-role roots index source keys and live URL owners, so both identities can be checked within changed routes. All trees use the same chunking rule, node record and edit algorithm.

A generation is one immutable manifest that embeds the top level of each tree. Switching the head is the only public commit point. The production workload is 10,000 pages averaging about 2,000 source words, with R1k/R5k checkpoints and R20k reserved for later capped stress tests.

## Requirements driving the design

- **Live data only.** A generation never contains tombstones, overlays or removed documents' data (SPEC §4). A removal rewrites the chunks that held the document.
- **Request priority.** Minimise complete-query HTTP requests, accepting larger chunks, compressed overfetch and edit deltas. Reuse unchanged digests where possible.
- **Bounded private work.** Preparing and verifying an update must not scan the corpus.
- **Few requests per query.** A cold exact-word query shares a profile-wide terms route across fields.
- **Verifiable equivalence.** An incremental update must be provably equal to a full rebuild.

## Principles

1. **History independence.** Chunk boundaries depend only on current content. An incremental update and a full rebuild of the same live corpus, with the same ID assignment, give byte-identical objects and manifests. Equivalence is therefore a byte comparison, and a deep audit is a rebuild followed by a digest comparison.
2. **Locality.** An edit rewrites the chunks that contain changed entries, plus the nodes on their paths to the root. Unchanged chunks keep their digests and are neither uploaded nor verified again.
3. **Flat reads.** The manifest embeds each tree's root level. The profile-wide terms root can route directly to leaves; field rows for the same key can share an object. Actual cold request counts require measurement.
4. **One codec.** Manifests, public objects and private records share one envelope.

## Reference corpus and parameters

The representative target is R10k × about 2,000 source words, with realistic variation, vocabulary and English/Portuguese distribution. The existing deterministic `cmd/refcorpus` comparison uses shorter synthetic pages; its 2,500-page seed-1 prefix supports comparative layout measurements only. It has body, title, metadata, filters and sorts. It does not establish representative production budgets.

Initial parameters, in encoded payload bytes before gzip:

| Parameter | Value | Reason |
|---|---|---|
| Leaf chunk target / min / max | 64 KiB / 16 KiB / 256 KiB | Fewer cold requests; edits rewrite larger leaves (`pagefind-application.md`) |
| Internal node target / min / max | 64 KiB / 16 KiB / 256 KiB | About 1,000 entries per node, so most trees are one or two levels |
| Inline posting limit | 4 MiB | Co-locate postings in unified terms leaves; larger lists become doc-keyed trees |
| Posting chunk target / min / max | 64 KiB / 16 KiB / 256 KiB | Fewer chunk reads for common terms; larger rewrite per changed term |
| Root limit | Terms 128 KiB; others 4 KiB | Avoid a separate terms routing object; manifest stored cap 1 MiB |
| Document ID | `uint32`, dense | Reused only after quarantine (TSURI-007.5) |

## Request and update costs

Bootstrap reads head and manifest. Exact terms route through a profile-wide root; fields can share leaves and inline postings. Larger postings still require separate chunks. Ranking reads statistics for matched documents. Each requested result then reads one fragment from the manifest page table, with no values route. Warm repeats reuse the validated object cache.

No-op builds write no objects or head. Edits rewrite changed shared terms leaves, relevant posting chunks, affected statistics/values/filter/sort objects, the fragment and manifest. The page table grows with document count. Larger inline postings trade edit bytes for fewer cold requests.

Representative R10k request/byte, memory and update budgets remain unset. See [Pagefind-derived measurements](pagefind-application.md) and [the 64 KiB comparison](chunks-64k-measurements.md) for controlled 2,500-page evidence.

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
3. Whether packed result-data objects reduce fragment requests for scattered hits.
4. The compressed manifest size at representative R10k, against the 1 MiB stored cap.

## Evidence

The linked decision reports record controlled synthetic comparisons. Representative R10k acceptance remains pending.
