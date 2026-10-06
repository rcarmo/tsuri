# Decisions

Files here record choices that need the maintainer's agreement. A file with `"status": "proposed"` is not agreed; the scenarios that depend on it fail until it is.

| File | Decision | Status |
|---|---|---|
| `browser-benchmark.json` | Corpus, query suite, browser and network profile for SC-016 (TSURI-012.12). Query `w:N` is the vocabulary word of rank N; `p:N:K` is the first K runes of word N followed by `*`. | proposed |
| `browser-budgets.json` | Ratified browser budgets and reviewed exceptions (TSURI-012.13). Budgets are the SPEC §11 targets. An exception names the budget, the reason, the reviewer and the date. | proposed |
| `browser-runtime.md` | Measurements and the runtime choice. | proposed |
| `searchable-fields.md` | Explicit field identity, plain-text analysis and remaining title/metadata ranking decisions. | public integration proposed; text analysis tested |
