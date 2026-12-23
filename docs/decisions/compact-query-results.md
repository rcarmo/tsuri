# Compact query results and lazy page data

Status: **ratified**. Requirements: TSURI-006, TSURI-009, TSURI-012.

- **Compact initial hits**: `search` returns matching document IDs, BM25 scores and owned per-field positions/weights (`ResultReference`), without URLs, titles, excerpts or fragment digests. Queries never read `PageLeaf` or `Fragment` objects (`SC-006`, `SC-030`).
- **Zero-fetch tie-breaking**: equal BM25 scores and equal sort keys break deterministically by profile request order, then canonical URL (`ProfileIndex.URLRanks`), then ascending `DocID`, with zero extra fetches (`SC-083`).
- **Lazy `data()` and microtask batching**: calling `result.data()` resolves `PageLeaf` → `Fragment`, verifies SHA-256 digests and field lengths, and computes weighted excerpts, UTF-16 highlight ranges and `#anchor` sub-results. Concurrent `data()` calls in the same JS microtask coalesce into one `dataBatch` Worker call.
- **Paging**: `Request.Page` (`{ offset: 0, limit: 20 }` by default in `tsuri.js`) selects the top-$K$ heap before materialising positions; `Response.Total` and `Response.Facets` always reflect the full filtered match set.
