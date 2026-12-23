# TSURI-006 content-defined chunked trees, `ProfileIndex` and ranking

Packages `tree`, `index` and `search` implement Format Major 3 tree construction, routing, verification and `tsuri-ranking-v1` BM25F scoring.

## Role-tuned CDC chunk bounds

Every collection uses deterministic Gear/SHA-256 content-defined chunking (`tsuri-cdc-3`) keyed solely by canonical item keys and sizes, so incremental splices and full rebuilds produce identical cuts and digests:

| Target | Min | Target | Max | Embedded root / inline limit |
|---|---:|---:|---:|---|
| `TermLeaf` (`RoleTerms`, level 0) | `6 KiB` | `20 KiB` | `64 KiB` | `TermsRootLimit = 64 KiB` in `ProfileIndex`; `InlineLimit = 24 KiB` per term |
| `PageLeaf` (`RolePages`, level 0) | `1 KiB` | `4 KiB` | `16 KiB` | `RootLimit = 4 KiB` |
| `Node` (any role, level ≥ 1) | `4 KiB` | `16 KiB` | `64 KiB` | Max tree depth `8` levels |
| `PostingChunk`, `FilterLeaf`, `MemberChunk`, `SortLeaf` | `16 KiB` | `64 KiB` | `256 KiB` | `RootLimit = 4 KiB` (`MemberBody` inline limit `4 KiB`) |

## `ProfileIndex` columns and chunked-term score summaries

- `ProfileIndex` stores `DocDeltas`, `URLRanks` (`0..N-1` canonical-URL order) and dense `FieldWords` (`docCount * fieldCount`), eliminating separate statistics and values trees: BM25 document lengths and canonical-URL tie-breaking execute in $O(1)$ memory lookups with zero extra HTTP fetches.
- When a `Term` exceeds `InlineLimit` (`24 KiB`), `Term.Body` embeds the `RolePostings` root alongside `(SummaryDocs, SummaryPrimary, SummaryVariant)`. Paged unquoted single-word and conjunction queries compute exact BM25 scores from `TermLeaf` alone and fetch `IDs`-routed `PostingChunk`s only for the winning page of results.

## `tsuri-ranking-v1` BM25F and tie-breaking

- Each query clause/word in each matching field (`body` weight `24`, `title` `48`, headings `168..48`, selected `meta:<name>` `24`) scores with $k_1 = 1.2$, $b = 0.75$ using field-specific document count and total words from `ProfileIndex.Fields`.
- At each `(doc, field, position)` slot, one winning occurrence counts: non-variant (`factor = 1.0`) precedes variant (`factor = 0.5`), then maximum `weight * prefixFactor`.
- Equal BM25 scores and equal sort values break deterministically by profile request order, then canonical URL (`URLRanks`), then ascending `DocID`.
