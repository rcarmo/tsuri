# Browser runtime: measurements and choice

## Initial release budgets — 15 October 2026

Rui authorised completion with sensible defaults before a joint architecture
review. The existing synthetic 10,000-page corpus and seven-query loopback
profile are agreed. Initial release ceilings are 3 MiB gzip client assets,
5,000 ms cold-first-result p95, 1,000 ms warm p95 and 512 MiB peak WASM linear
memory. The budget checker rejects absent memory measurements. These ceilings
bound the current release candidate; they require a fresh ordinary-client run.

The earlier 300 KiB, 1,000 ms cold and 100 ms warm targets remain architecture
goals. The wider release ceilings accommodate the stock-Go runtime without
claiming efficient tablet performance. WASM high-water excludes JavaScript heap
and browser-process memory. Loopback latency excludes WAN conditions. The review
must address both limitations and test representative site content, mobile
browsers and static hosting without special isolation headers.

The historical measurements below retain their original budgets and status.

The [architecture audit](pagefind-architecture-audit.md) defines the remaining layout, loading and relevance repairs. The normal build now uses Go 1.27.1 WASI/JSPI after the TinyGo workload reached 2.5 GiB. This integration has not been published or independently approved.

## Integrated Go 1.27.1 runtime (6 October 2026)

`make client` produces client `6bc2c451b361e608`, source digest `7e470760c23722c64a91633b8f2d73f975a13746e9c4a5ed9665bf13ed27f95c`. The source-controlled Preview1 adapter awaits clock deadlines through JSPI, reacquires memory views after suspension and initialises once. Missing JSPI rejects startup. Ordinary WASM has no heap-counter or forced-collection exports. Provenance v2 records the runtime, exact Go version, flags, assets and source closure, including the adapter and build command.

Native and race checks pass for search, browsercore, client and clientsrc. Ordinary Chromium SC-003/004/006/022/028 passes seven scenarios / 43 steps. Worker and suspendable-export lifecycle tests pass. Chromium 151, Firefox 153 and WebKit 26.5 each pass 100 real-WASM analysis operations without isolation, including stale-handle, duplicate-initialisation and missing-JSPI checks. This is an adapter smoke test; full Firefox/WebKit search parity has not been run. The engine probe required `PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1` because Playwright host validation followed a stale symlink inside its shared Firefox install; the browsers themselves launched and completed the checks.

The unchanged 10k corpus and query suite, without COOP/COEP, measures 72 MiB peak WASM capacity, cold-first-result p95 2,099.80 ms, warm p95 728.50 ms and 2,148,254 gzip client bytes (14 cold and 140 warm samples, HeadlessChrome 153.0.8010.12). The earlier candidate measured 74 MiB. These different runs do not establish a latency improvement. Memory excludes the JavaScript heap; the non-isolated report is diagnostic-only and grants no budget acceptance.

The reactor borrows selected occurrence slices only during synchronous JSON encoding, before the host output's deferred release. Public owned wire conversion still copies. The 1,000-hit allocation contract failed at five allocations and passes at three after eliminating duplicate position/weight arrays. Equal-fixture 10k encoding samples measure owned 4.23–5.28 MB / 20–28 allocations and borrowed 3.33–4.12 MB / 14–20 allocations; JSON encoder pool variation affects these short runs. Warm input reuse remains zero-allocation with a 1 MiB retained-capacity ceiling.

Evidence is under the portable work root's `logs/`: `go1271-production-{build,native,race,browser,lifecycle,suspension,engines}.log`, `go1271-production10k.{log,json}`, `go1271-borrow-{red,green}.log` and `go1271-wire-measurements.log`. No raw profile captures were created for these tests.

## V4 automatic-GC pacing (6 October 2026)

The first ordinary v4 build `b06b42574a5d785d` plateaued at 254.31 MiB, compared with 72 MiB in the earlier run. Native Search allocation remained 6.39 MB / 375 objects; page20 remained 3.66 MB / 434 objects. Heap-only diagnostic build `f45582fedeb3a0a2` plateaued at 221.5 MiB while sampled post-GC heap was about 25–40 MiB. Increasing linear capacity was not equivalent to retained query data.

A 64 MiB soft memory target alone produced divergent results: diagnostic build `76d99c9f554ec3b8` held 77 MiB, but ordinary build `22b1eeed159540cd` reached 256 MiB. Runtime counter reads affect execution; diagnostic results cannot substitute for ordinary-build measurements. The current ordinary adapter sets the soft target and GC percentage 50. Client `bcf91b05cb9497b7` measures 90.5 MiB peak WASM capacity, cold-first-result p95 1,580.70 ms, warm p95 407.60 ms and 2,152,744 gzip bytes over 14 cold and 140 warm samples. Capacity plateaued during the warm workload. This uses automatic GC only; there is no collection export or operation-boundary GC. The soft target is not a hard capacity ceiling and other corpora can need more.

The current client passes seven Chromium scenarios / 43 steps and native client/format/browsercore/search suites. Format/publication/CLI/search/client race suites passed before the last GC pacing adjustment. The unchanged non-isolated profile remains diagnostic-only, with unratified budgets. Latency/download targets remain unmet. Evidence: `query-stats-{current,heap,softlimit,gc50-ordinary}10k.{log,json}`, `query-stats-softlimit-ordinary10k.{log,json}`, and `query-stats-gc50-{build,browser,native}.log` under the portable work root's logs. These repeated runs used the same corpus/query profile; timing variation prevents attributing every difference to GC pacing.

## Current v3 TinyGo reactor measurement (6 October 2026)

The ordinary scheduler-free client `fcfcc0fdf4b22036` was rebuilt with TinyGo 0.42.0, Go 1.27.1 and LLVM 22.1.4, without diagnostic collection exports. Chromium v3 parity and multi-block missing/corrupt/retry checks pass eight scenarios / 52 steps. Source: `50d63b43e83abf7802c8ccf99a14f50d7e580dd5` plus the uncommitted public integration and SC-028 tests.

`make bench-browser BENCH_REPORT=/workspace/tmp/tsuri/worktrees/3588875573/runs/public-v3-10k-browser.json` completed the unmodified proposed profile: 10,000 pages, 18,029,416 source bytes, 14 cold samples and 140 measured warm samples. HeadlessChrome 153.0.8010.12, Intel N100, two CPUs, loopback; actual cross-origin isolation was enabled.

| Measurement | Value | Proposed target |
|---|---:|---:|
| Client gzip bytes | 696,214 | 307,200 |
| Cold first-result p95, including startup and first data | 1,584.52 ms | 1,000 ms |
| Warm query and first data p95 | 734.32 ms | 100 ms |
| Peak WASM capacity | 2,684,354,560 bytes (2.5 GiB) | No ratified memory budget |

The memory measurement is the worker's linear-memory high-water capacity and excludes the JavaScript heap. The run completes but does not resolve the earlier capacity problem. All three proposed numerical targets are exceeded; the report verdict is `unratified_budgets`. Report generation passes independently of that verdict. The report and log are retained in the scoped worktree paths; further allocation/lifetime analysis and searchable-field/loading repairs are required.

## Query working-set repair and GC controls (6 October 2026)

The current ordinary client is `63096ea4f6c7d34d`. Query storage now uses matched-document counts, single-unit ranking borrows private matching positions, results own copied occurrences, completed ranking scratch is released before value loading, and unfiltered queries create no per-document predicates. Canonical document-key formatting uses one owned string allocation. Full index/search/reactor native and race suites pass; Chromium parity and late-hot-block fault recovery pass eight scenarios / 52 steps.

The uniform native 10k fixture measures 12.7 MB / 110,334 allocations per warm search, down from 23.5 MB / 169,652. The unchanged proposed browser profile still reaches 2.5 GiB capacity and records 3,518.03 ms cold-first-result p95, 840.28 ms warm p95 and 696,891 gzip client bytes. This sample establishes no browser improvement.

A separate heap-only diagnostic, with automatic collection and no forced-GC export, ends at about 2.10 GB allocated blocks, 17 completed collections and 2.38 GB cumulative allocation. These counters include garbage since collection. A forced-between-operation control still ends at about 699 MB allocated blocks and 1.25 GiB capacity, with warm calls reaching about 11 seconds. Surviving-root analysis remains necessary; forced collection is not a production repair. Both controls retain the same 10k corpus and carry diagnostic-only verdicts.

Commands, source hashes, before/after measurements and control reports are retained under the scoped worktree logs/runs paths in `working-set-checkpoint.md`. Native raw captures and disposable diagnostic asset copies are removed after analysis.

## Shard-sized query-values traversal (6 October 2026)

Standard-Go retained-heap profiles of twenty repeated uniform-10k Search, Conversion, JSON and Reactor operations plateau at about 9.9 MB after collection. Cache accounting stays fixed. The shared fixture shows allocation churn without a growing application result history; it does not establish TinyGo retained-heap behaviour.

Queries now borrow one validated query-values shard for increasing candidate IDs, advance through typed rows and release it before routing outside its range or completing the values stage. Reused rows retain cancellation/ownership checks. Sparse IDs, missing-row errors, cache admission and public result ownership remain unchanged. Full search/browsercore native/race suites and five selected contract scenarios / 47 steps pass.

Ordinary client `02f3376eb21e045c` passes eight Chromium scenarios / 52 steps. Native uniform-10k Search measures 6,810,195 bytes / 50,654 allocations and 16–17 ms per operation, compared with 23,472,360 bytes / 169,652 allocations and 49–54 ms at the starting baseline. The unchanged proposed browser profile records 1,452.65 ms cold-first-result p95, 707.75 ms warm p95, 697,952 gzip bytes and 2.5 GiB peak WASM capacity. Proposed targets remain exceeded; capacity is unresolved. Evidence and commands are retained in the scoped `logs/column-window-checkpoint.md` and `runs/column-window-10k-browser.json`.

## Packed and flat counted positions (6 October 2026)

Packed exact-term occurrences, rank-state storage and isolated result-array views reduce uniform native-10k Search allocation objects to 697. Flattening counted-position records from 24 to 16 bytes then reduces bytes from 7,063,171 to 6,423,171 per operation. Full native/race search/browsercore and four contract scenarios / 39 steps pass. Profiled timing varies between runs; the final layout samples do not establish a latency improvement.

Current ordinary client `1dd18dd3c373a4ba` passes provenance and eight Chromium scenarios / 52 steps. The unchanged proposed 10k profile completes with 4,089.43 ms cold-first-result p95, 520.75 ms warm p95, 698,323 gzip client bytes and 2.5 GiB peak WASM capacity. Warm p95 is lower than the previous completed sample; cold p95 is higher. All proposed targets remain exceeded. Native allocation improvements have not resolved target-runtime capacity. Exact commands, source hashes and reports are retained in scoped `logs/flat-position-checkpoint.md` and `runs/flat-position-10k-browser.json`.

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
