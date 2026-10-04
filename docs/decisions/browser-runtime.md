# Browser runtime: measurements and choice

Status: **proposed**. Nothing here is ratified; SC-016 stays red until `browser-benchmark.json` is agreed and `browser-budgets.json` is ratified.

The [architecture audit](pagefind-architecture-audit.md) supersedes runtime attribution in this assessment. These are historical baseline measurements. Shared query loading and decoding costs must be repaired and remeasured before selecting a different runtime.

## Candidate

The TinyGo build of the native `search` and `analysis` packages (`client/core`), in a dedicated worker, with JavaScript fetching (TSURI-012.5).

| Item | Value |
|---|---|
| TinyGo / Go / LLVM | 0.42.0 / go1.27.1 / 22.1.4 |
| Flags | `-target wasm -opt z -no-debug -scheduler asyncify` |
| Browser | HeadlessChrome 153.0.8010.12 (Playwright build) |
| Device | Intel N100, 2 CPUs, loopback network |

## Results

### Client size

| Asset | Stored bytes | gzip -9 bytes |
|---|---:|---:|
| `core.wasm` | 2,242,848 | 814,146 |
| `tsuri.js` | 7,621 | 3,412 |
| `wasm_exec.js` | 17,089 | 4,650 |
| `worker.js` | 2,929 | 1,304 |
| **Total** | 2,270,487 | **823,512** |

The Snowball stemmers and folding tables are bundled in `core.wasm`. Proposed budget: 307,200 gzip bytes. **Over by 2.7×.** `tsuri serve` sends files uncompressed, so a cold start transfers 2.27 MB unless the host compresses.

### 1,000-page diagnostic run

This run is not the agreed profile: it uses `TSURI_BENCH_PAGES=1000` with otherwise the same profile.

| Measure | p50 | p95 |
|---|---:|---:|
| Cold start (bootstrap to ready) | 115 ms | 157 ms |
| Cold first result, including start | 441 ms | 620 ms |
| Warm query and first `data()` | 70 ms | 116 ms |
| Peak wasm linear memory | 80 MiB | |

`performance.measureUserAgentSpecificMemory` is unavailable in this headless shell, even when the page is cross-origin isolated. The memory figure is therefore the worker's wasm linear memory, which only grows and so is its peak. It excludes the JavaScript heap.

### 10,000-page run (agreed-size profile)

The run did not finish. During the warm passes one call got no reply within 120 s, so either the renderer stalled or it crashed. Earlier in that run the renderer grew past 1.9 GB RSS. Timings before the failure:

| Query | Matches | Cold (ms) | Warm after one pass (ms) | Native Go warm (ms) |
|---|---:|---:|---:|---:|
| `w:1` (every page) | 10,000 | 4,656 | 1,085 | 150 |
| `w:40` | 5,151 | 1,061 | 1,132 | 20 |
| `w:900` | 334 | 694 | 13 | 2 |
| `w:9000` | 32 | 515 | 1,150 | <1 |
| `w:12 w:300` | 775 | 1,015 | 975 | 13 |
| `p:150:3` | 7,328 | 1,337 | 137 | 30 |
| phrase `w:2 w:3` | 3,585 | 2,990 | 1,327 | 74 |

Cold start stayed at 100–200 ms. The warm figures for rare words vary between 13 ms and 1,150 ms on the same corpus. That pattern fits garbage-collection pauses in TinyGo's conservative collector as the heap grows.

## Assessment

- **Correctness:** the core matches the native engine. SC-001, SC-003, SC-004, SC-006 and SC-022 pass. Building it exposed one real bug, now fixed: `search.prefixTerms` returned `out, walk(...)`, an evaluation order Go leaves unspecified. TinyGo read `out` first, which dropped every prefix expansion.
- **Size:** fails the proposed budget by 2.7×. The largest contributors seen in earlier probes are `encoding/json`, Unicode normalisation tables, `regexp` (`analysis/extract.go`) and the stemmers.
- **Latency and memory at 10,000 pages:** fail, and the run is unstable. Native Go is 10–100× faster on the same queries, so the algorithm is not the main cost. The exception is the term on every page, at 150 ms natively.

## Options for the maintainer

1. **Keep TinyGo and reduce the core.** Bound the engine's record cache, which is unbounded today. Replace `encoding/json` in the core path. Drop `regexp` from the query path. Try `-gc=precise`. Then re-measure. Cost: days, with an uncertain outcome on GC pauses.
2. **Standard Go `GOOS=js` build.** Its collector is precise and faster, but the binary is far larger: about 3–4 MB gzip is likely, which fails size outright.
3. **Hand-written JavaScript query core over the same format,** with the Go analysers kept for parity vectors (SC-003). This is the closest route to the size and latency budgets. The cost is a second implementation of decoding, ranking and excerpts, held to native parity by the existing vectors and scenarios.
4. **Ratify different budgets** for corpora this size, and record a reviewed exception in `browser-budgets.json`.

The agreed profile and budgets are inputs to this choice. The 10,000-page synthetic corpus with Zipf word frequencies is harsher than a typical blog, where the most common indexed terms are stop-word-filtered prose.
