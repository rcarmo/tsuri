# Decisions

| File | Decision | Status |
|---|---|---|
| `index-layout.md` | Single-writer CDC trees, per-profile `ProfileIndex`, role-tuned chunks and Major 3 compact postings/spans | agreed architecture; Major 3 ratified in P4 |
| `resource-budgets.md` | `R5k` intermediate and `R10k` production build, update, storage, request, transfer-byte, RTT and browser budgets | agreed |
| `trust-boundary.md` | Full validation on public/external reads; single-encode trust and clean-leaf reuse inside the local writer | agreed |
| `browser-runtime.md` | Synchronous TinyGo WASI worker without JSPI and parallel staged HTTP fetches across Chromium, Firefox and WebKit | agreed |
| `pagefind-comparison.md` | Head-to-head build, RSS, incremental delta, storage and query comparison against Pagefind v1.5.2 | measured at `2f6c2ee` |
| `browser-performance-comparison.md` | Multi-engine loopback and simulated-WAN browser comparison (engine load, search latency, pipelining, snippet retrieval) and P9 improvement plan | measured at `fdc9659` |
| `r10k-baseline-measurements.md` | Staged 2,000-word `R1k`/`R5k`/`R10k` baseline under a 1 GiB child cgroup | measured at `7bc4164` |
| `searchable-fields.md` | Field identity, selection, title resolution, analysis and per-field ranking | agreed |
| `compact-query-results.md` | Compact results, lazy `data()`, tie order and paging | agreed |
| `pagefind-application.md` | Unified profile terms and fragment-only `data()` comparative study on 2,500 pages | historical comparative evidence |
| `chunks-64k-measurements.md` | 16 KiB vs 64 KiB chunk target study on 2,500 pages | historical comparative evidence |
| `chunk-size-measurements.md` | Eight-configuration chunk/delta study on 1,000/2,500 pages | historical comparative evidence |
| `query-fetch-measurements.md` | Complete-query traces on earlier 8/16/16 KiB layout | historical comparative evidence |
| `footprint-reduction.md` | Compact internal occurrences, streamed terms and WASM compiler flags | measured on 2,500-page comparative fixture |
| `typed-record-codec.md` | Generated typed CBOR codec and allocation-free schema preflight | measured on 2,500-page comparative fixture |
| `word-analysis-allocations.md` | 64-slot document-local word-analysis reuse and plain-ASCII fast paths | measured on 2,500-page comparative fixture |
| `browser-benchmark.json` | Query and profile definitions for browser benchmarking | active |
| `browser-budgets.json` | Machine-readable browser budget thresholds | active |
| `inherited-regression-evidence.md` | Legacy regression-replay note | historical |
