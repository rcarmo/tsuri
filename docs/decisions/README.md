# Decisions

Files here record choices that need the maintainer's agreement. A file with `"status": "proposed"` is not agreed; the scenarios that depend on it fail until it is.

| File | Decision | Status |
|---|---|---|
| `index-layout.md` | One public layout of content-defined chunked trees; one private store; one update pipeline | proposed; representative R10k parameters pending |
| `searchable-fields.md` | Field identity, selection, title resolution, analysis and per-field ranking | agreed; boosts pending ranking vectors |
| `compact-query-results.md` | Compact results, lazy `data()`, tie order and paging | agreed |
| `browser-runtime.md` | TinyGo WASI/JSPI worker core and browser budgets | runtime agreed; budgets provisional |
| `browser-benchmark.json` | Corpus, query suite, browser and network profile for SC-016 (TSURI-012.12). Query `w:N` is the vocabulary word of rank N; `p:N:K` is the first K runes of word N followed by `*`. | proposed |
| `browser-budgets.json` | Browser budgets and reviewed exceptions (TSURI-012.13). An exception names the budget, the reason, the reviewer and the date. | proposed |
| `inherited-regression-evidence.md` | Evidence exception used by the current test harness | removed with the harness in phase M9 |
| `footprint-reduction.md` | Compact in-memory assembly, lower-memory runtime settings and size-oriented WASM build | measured on the controlled 2,500-page corpus; representative R10k pending |
| `typed-record-codec.md` | Allocation-free schema preflight, typed shared codec and direct reader metadata checks | measured against 6aaddfb; representative R10k pending |
| `word-analysis-allocations.md` | Fixed-size document-local word reuse and plain-ASCII identity paths | measured against f1732c5; no GC tuning or format change |
| `r10k-baseline-measurements.md` | Staged 2,000-word `R1k`/`R5k`/`R10k` baseline under a 1 GiB child cgroup | measured at `7bc4164`; legacy writer hits 1 GiB cap on `R10k` and times out on incremental edits |
