# Differential fixtures

Synthetic pages for SC-011 ([TSURI-007.21](../../../docs/spec/TSURI-007-incremental.md)). Each page's source key is its file name up to the first `-` and its URL is `/` plus the key and `.html`. `sequence.json` lists the change sets that are applied incrementally, one publication each, and the final live pages that are prepared from empty state in another lineage. `queries.json` lists requests whose responses must agree between the two generations; there are no stored expected results, because the check is the agreement itself.

| Step | Changes | Purpose |
|---|---|---|
| insert | `p1`, `p2`, `p3` | first generation |
| replace and insert | `p2` replaced (`dive` → `perch … at dusk`); `p4` added in Portuguese | replacement and a second profile |
| remove | `p3` | removal; `willow` and `water` leave the corpus |
| language change | `p4` becomes English | the Portuguese profile becomes empty |
| new metadata, filters and sorts | `p1` gains tag mammals, rank 2 and an image; `p2` gains tags birds and river and rank 1 | fields first appear after documents exist |

Q06, Q07 and Q12 match nothing in the final corpus, and Q13 queries a profile with no live documents.
