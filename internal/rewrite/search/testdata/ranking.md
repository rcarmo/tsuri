# Field ranking vectors

`ranking-counts.json` contains hand-counted inputs for `TestQueryRankingOracle`. The analyser and index builder do not produce these counts. `ranking-expected.json` is emitted by `tools/ranking-oracle/oracle.ts`, using each field as an independent profile for the formula.

| Document ID | Body | Title | Metadata description |
|---|---|---|---|
| 0 | red red blue | blue | red blue |
| 7 | red green | red blue | absent |
| 99 | blue | blue | green |
| 2147483647 | green | red | blue |

Body and metadata occurrences weigh 24; title occurrences weigh 48. Body has four documents and seven words; title has four documents and five words; description has three documents and four words. Red/blue document frequencies are respectively 2/2, 2/3 and 1/2 in those fields. Phrase `red blue` matches document 0's body at positions 1–2, document 7's title at 0–1 and document 0's description at 0–1. Each phrase-word DF is one within its field. The red occurrence at body position 0 of document 0 contributes to an exact word, but not to the phrase.

The conjunction accepts IDs 0, 7 and 2147483647. Its scores sum the red and blue vectors for every matching field, using DF before excluding ID 99. The phrase accepts IDs 0 and 7. Separate tie tests use identical documents with sparse IDs.

Regeneration, from the repository root:

```sh
bun tools/ranking-oracle/oracle.ts \
  internal/rewrite/search/testdata/ranking-counts.json \
  internal/rewrite/search/testdata/ranking-expected.json
```

Use the repository's scoped harness when running this command in maintainer automation. Regeneration must reproduce the checked-in bytes; expected scores must not be changed to match query output.
