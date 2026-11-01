# Differential fixtures

Synthetic pages for SC-011 ([TSURI-007.21](../../../docs/spec/TSURI-007-incremental.md)). Each page's source key is its file name up to the first `-` and its URL is `/` plus the key and `.html`. `sequence.json` lists the change sets that are applied incrementally, one publication each, and the final live pages that are prepared from empty state in another lineage. `queries.json` lists requests whose responses must agree between the two generations. Hand-counted final-corpus URL sets and facet counts prevent agreement on empty or missing output. Sorted requests have ordered URL expectations; other URL expectations are sets.

| Step | Changes | Purpose |
|---|---|---|
| insert | `p1`, `p2`, `p3` | first generation |
| replace and insert | `p2` replaced (`dive` → `perch … at dusk`); `p4` added in Portuguese | replacement and a second profile |
| remove | `p3` | removal; `willow` and `water` leave the corpus |
| language change | `p4` becomes English | the Portuguese profile becomes empty |
| new metadata, filters and sorts | `p1` gains tag mammals, rank 2 and an image; `p2` gains tags birds and river and rank 1 | fields first appear after documents exist |

Q06, Q07 and Q12 match nothing in the final corpus, and Q13 queries a profile with no live documents. `river` matches p1/p2; `riverbank` is a separate token, included by `ri*` in p4. `otter`, `otter*` and `swim` match p1/p4. The phrase `the river` matches p1/p2; `kingfisher dusk` matches p2. Only p1 has the mammals tag; p2 has birds and river. Facet responses retain birds and river with zero counts when only p1 matches. Ascending rank orders p2 (1) before p1 (2); descending rank puts p1 before p2, with unranked p4 last. Text matches require finite positive scores; the filter-only query can have zero scores.
