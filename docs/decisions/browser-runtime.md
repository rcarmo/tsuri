# Browser runtime: measurements and choice

Status: **proposed**. Nothing here is ratified; SC-016 stays red until `browser-benchmark.json` is agreed and `browser-budgets.json` is ratified.

The [architecture audit](pagefind-architecture-audit.md) still defines the remaining layout, loading and relevance repairs. Stock Go with JSPI is now a measured runtime candidate. Production assets and the current build target are unchanged.

## Standard Go reactor diagnostics

The retained build receipt records Go 1.27.1, `GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0`, `-buildmode=c-shared` and `-ldflags='-s -w'` against the shared staged query engine and scalar buffer protocol. The candidate reuses that binary by verified digest; an independent rebuild has not verified the recorded source-to-binary linkage. The JSPI adapter wraps every function export with `WebAssembly.promising` and suspends clock imports with `WebAssembly.Suspending`. JavaScript owns fetches; the worker awaits buffer release and operation close before entering another operation.

Clock waits use actual deadlines and host timers. They require neither shared memory nor cross-origin isolation. The adapter rejects filesystem polling. It has no Go Promise callbacks, asyncify path or runtime fallback.

### Completed 10,000-page measurements

All three runs use the existing synthetic corpus: 10,000 pages and 18,029,416 source bytes, 14 cold query samples and 140 measured warm query samples. Query latency includes the first result's `data()`. Device: Intel N100, two CPUs, loopback, HeadlessChrome 153.0.8010.12. These are single diagnostic runs, without budget acceptance or statistical proof of differences between adapters.

| Runtime control | Build ID | Client gzip bytes | Cold first-result p95 | Warm p95 | Peak WASM capacity |
|---|---|---:|---:|---:|---:|
| Stock Go, isolated, forced GC after operations | `946c577e3ec5bfe3` | 2,129,764 | 3,020.54 ms | 1,266.18 ms | 101.75 MiB |
| Stock Go, isolated, automatic GC | `f96440d4c4656f0e` | 2,128,819 | 2,649.79 ms | 1,034.76 ms | 138 MiB |
| Stock Go, JSPI, non-isolated, automatic GC | `3c7a4f8c7f3e08de` | 2,128,995 | 2,123.30 ms | 833.80 ms | 138 MiB |

The JSPI report records `cross_origin_isolated: false`. WASM capacity is a high-water measurement, excluding JavaScript heap and browser-process memory. Scalar `HeapAlloc` samples include garbage awaiting collection; they are not post-GC live-heap measurements. The two automatic candidates have no forced-collection export. The ordinary-GC run completed where the scheduler-free TinyGo run previously trapped at 2.5 GiB; this comparison alone does not identify every cause of TinyGo retention.

The proposed 307,200-byte client, 1,000 ms cold-first-result and 100 ms warm-p95 budgets are all exceeded by the JSPI candidate. The report's `diagnostic_only` verdict is required even if a future budget is ratified.

### Non-isolated engine probes

A separate small-fixture driver passed 603 Open/Query/Data operations per engine, observed automatic GC progress, and checked real WASM clock suspension, timer progress during waits, event layout, deadlines and error returns through the WASM boundary:

| Exact installed engine | Result |
|---|---|
| Chromium 151.0.7922.34 | Passed |
| Firefox 153.0 | Passed |
| Playwright WebKit build 2359, reported 26.5 | Passed |

All workers were non-isolated with `SharedArrayBuffer` unavailable. These exact engine results establish neither a minimum supported browser version nor Safari/mobile release coverage. WebKit represented a suspending import as a function for which `instanceof WebAssembly.Suspending` was false; actual instantiation and suspension passed. Capability checks must not rely on that constructor identity.

The three-engine probes use an inline driver. The 10,000-page Chromium run uses the assembled candidate worker, entry and digest-bound assets. Candidate worker fault-injection/lifecycle coverage and full scenario parity are still required before production integration. Source reviews preceded execution twice; diagnostic outputs remain separate from `client/dist`.

### Evidence and remaining work

Local evidence, under `.artifacts/reactor/`:

- `go-proof/forcedgc/`: preserved forced-GC binary, assets, report and checksums.
- `go-proof/automatic/`: source receipt, probe, candidate assets and `benchmark-10k.json`/log.
- `jspi-proof/report.json`: exact three-engine hashes, outcomes and clock assertions; `report-instanceof-red.json` retains the earlier WebKit harness failure.
- `jspi-proof/benchmark-10k.json`/log: non-isolated assembled-worker measurement; candidate provenance binds assets and retains the original runtime receipt.
- `jspi-proof/integration-audit1.md` and `integration-audit2.md`: worker/assembler/harness reviews. The candidate's source snapshots and original build receipt are recorded; independent reproducible-build verification has not been performed.

Next: add suspendable-export lifecycle and fault tests, measure browser allocation/transfer costs on frequent terms, then repair the remaining hot-block/layout work. Any production adoption must revise TSURI-012's synchronous host-call wording, use one toolchain path and refresh full provenance/scenario evidence. SC-016 remains red, as do the outstanding architecture and release gates.

## Historical TinyGo assessment

The sections below describe the earlier asyncify baseline, before bounded caching, direct decoding and staged reactor work. Their unbounded-cache statement, runtime attribution and proposed options are superseded; they are retained as the record of that assessment.

### Candidate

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

The profile and budgets are still unagreed. The synthetic corpus uses Zipf word frequencies; no representative-blog comparison was measured. Tsuri and Pagefind do not remove stopwords by default.
