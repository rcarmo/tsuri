# Decisions

Files here record choices that need the maintainer's agreement. A file with `"status": "proposed"` is not agreed; the scenarios that depend on it fail until it is.

| File | Decision | Status |
|---|---|---|
| `index-layout.md` | One public layout of content-defined chunked trees sized for 65,536 pages; one private store; one update pipeline | proposed; parameters pending R65k measurement |
| `searchable-fields.md` | Field identity, selection, title resolution, analysis and per-field ranking | agreed; boosts pending ranking vectors |
| `compact-query-results.md` | Compact results, lazy `data()`, tie order and paging | agreed |
| `browser-runtime.md` | Standard Go WASI/JSPI worker core and browser budgets | runtime agreed; budgets provisional |
| `browser-benchmark.json` | Corpus, query suite, browser and network profile for SC-016 (TSURI-012.12). Query `w:N` is the vocabulary word of rank N; `p:N:K` is the first K runes of word N followed by `*`. | proposed |
| `browser-budgets.json` | Browser budgets and reviewed exceptions (TSURI-012.13). An exception names the budget, the reason, the reviewer and the date. | proposed |
| `inherited-regression-evidence.md` | Evidence exception used by the current test harness | removed with the harness in phase M9 |
