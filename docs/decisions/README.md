# Decision records

| File | Decision | Status |
|---|---|---|
| [index-layout.md](index-layout.md) | Format Major 3 CDC trees, per-profile `ProfileIndex`, `PageLeaf`s and packed postings/spans | ratified |
| [resource-budgets.md](resource-budgets.md) | `R5k` and `R10k` build, RSS (`≤ 256 MiB`), storage, cold-transfer and browser budgets | ratified |
| [trust-boundary.md](trust-boundary.md) | Full validation on untrusted disk/network reads; single-encode trust and clean-leaf reuse inside the local writer | ratified |
| [browser-runtime.md](browser-runtime.md) | Synchronous TinyGo 0.45.0 WASI worker without JSPI (`362.1 KiB` gzip-9) across Chromium, Firefox and WebKit | ratified |
| [searchable-fields.md](searchable-fields.md) | Field identity (`body`, `title`, `meta:<name>`), weights and per-field BM25 lengths | ratified |
| [compact-query-results.md](compact-query-results.md) | Compact initial hits, canonical-URL tie-breaking and lazy `dataBatch` fragment loading | ratified |
| [pagefind-comparison.md](pagefind-comparison.md) | Build, RSS, incremental upload delta and storage comparison against Pagefind v1.5.2 | measured |
| [browser-performance-comparison.md](browser-performance-comparison.md) | Multi-engine loopback and simulated-WAN (`25 ms` RTT, `20 Mbps`) browser waterfall comparison against Pagefind v1.5.2 | measured |
| `browser-benchmark.json` | Machine-readable browser benchmark profile (`SC-016`) | active |
| `browser-budgets.json` | Machine-readable browser budget thresholds (`SC-016`) | active |
