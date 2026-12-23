# index

Package `index` assembles Format Major 3 collections (`Terms`, `Postings`, `Filters`, `Members`, `Sorts`, `Pages`, `Fragment`, `ProfileIndex` and `Manifest`) from analysed documents.

- `AnalyseDocument` derives `body`, `title` and configured `meta:<name>` term occurrences, heading anchors, `[SpanGaps, SpanLens]` varint spans and the compressed `Fragment`.
- `BuildTermsSorted` and `BuildTermsStream` sort occurrences in bounded 64K-row external runs (32-way merge) and emit `20 KiB` `TermLeaf`s with UTF-8 rune-aligned front-coded keys, hoisted surfaces and `64 KiB` `PostingChunk` trees carrying `(SummaryDocs, SummaryPrimary, SummaryVariant)` score summaries.
- `BuildPagesLayout`, `BuildFilters` and `BuildGeneration` emit `4 KiB` `PageLeaf`s, `FilterLeaf`s, `SortLeaf`s and per-language `ProfileIndex` objects (`DocDeltas`, `URLRanks`, `FieldWords`).
