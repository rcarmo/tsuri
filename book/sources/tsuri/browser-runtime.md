# Browser runtime

Status: ratified (measured across Chromium, Firefox and WebKit on `R10k` and `SC-016`).

Requirements: TSURI-012.

## Decision

The browser query core compiles the shared `search`, `analysis`, `format` and `tree` packages with TinyGo 0.45.0 (`go1.27.5`, LLVM 22.1.4) for WASI Preview 1 (`-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`, `GOEXPERIMENT=nojsonv2`) and optimises the binary with Binaryen 134 (`wasm-opt -Oz --converge`), recorded in `client/dist/PROVENANCE.json` under runtime `"tinygo-wasip1"`.

- Disabling goroutine scheduling (`-scheduler=none`) and keeping host I/O outside Go lets `core.wasm` import only synchronous Preview 1 functions (`clock_time_get`, `args_sizes_get`, `args_get`, `random_get`, plus `EBADF` stubs for `fd_prestat_get` and `fd_prestat_dir_name`; zero `poll_oneoff` imports).
- `client/src/wasm_exec.js` (`1.5 KiB` gzip-9) and `client/src/worker.js` (`4.5 KiB` gzip-9) drive `core.wasm` synchronously inside a standard Web Worker using packed `uint64` `(ptr, len)` span descriptors (`input_span`, `output_span`). The runtime requires neither `WebAssembly.Suspending` (JSPI) nor `COOP`/`COEP` cross-origin isolation headers.
- `bootstrap.js` starts fetches for `core.wasm`, `wasm_exec.js`, `worker.js`, `head.manifest` and the active `ProfileIndex` in parallel with `tsuri.js` as soon as `head.json` resolves (2 HTTP waves `[1, 6]`), aborting them if entry digest verification fails. `tsuri.js` verifies every sibling digest and transfers index metadata zero-copy to the Worker on `init`.
- `QueryCursor`, `DataBatchCursor` and `Reactor.NextBatch` emit deduplicated `Needs []Need` waves, and `tsuri.js` coalesces concurrent `result.data()` calls in the same JS microtask into `dataBatch` requests executed with Worker fetch concurrency `24`.
- `search` stores occurrences in contiguous slices with pointer-free `docSpan` indices, 4,096-position result slabs (preventing quadratic `gc_blocks` `findHead()` walks on unpaged 10k-hit queries) and monotonic cursor scoring over `ProfileIndex` columns.
- Envelope SHA-256 and gzip checks run inside `core.wasm` (`format.DecodeRecord`), avoiding extra `ReadableStream` allocations and `2.3×` larger uncompressed JS-to-WASM copies.

## Measured results

Client bundle gzip-9 total (`client/dist` `21d045511bfd770a`, including 11 Snowball v3.0.0 stemmers and CJK segmentation): `362.1 KiB` (`370,797` B: `core.wasm` `351.3 KiB`, `tsuri.js` `4.8 KiB`, `worker.js` `4.5 KiB`, `wasm_exec.js` `1.5 KiB`).

On the `SC-016` 10,000-page synthetic corpus (unpaged `page: null` materialisation plus first snippet):

- Cold bootstrap (`tsuriLoad`): `77.5 ms` p50, `95.7 ms` p95 (`7` requests).
- Cold first result: `235.8 ms` p50, `606.2 ms` p95 (ratified ceiling `≤ 5,000 ms`).
- Warm query across all 7 query classes (including 10,000-hit Zipf rank-1 unpaged return): `54.9 ms` p50, `287.3 ms` p95 (ratified ceiling `≤ 1,000 ms`).

End-to-end loopback measurements on `R10k` (`10,000` pages × `~2,000` words, top-10 paged `search()` + `10` concurrent `result.data()` snippets):

| Query (`R10k`, `en`) | Chromium cold / warm p50 | Firefox cold / warm p50 | WebKit cold / warm p50 | Peak WASM memory |
|---|---:|---:|---:|---:|
| `single_term` (`1,050` hits) | 309 ms / 14.3 ms | 458 ms / 15.0 ms | 300 ms / 12.0 ms | 3.5 MiB |
| `prefix` (`1,080` hits) | 308 ms / 7.4 ms | 449 ms / 13.0 ms | 389 ms / 9.0 ms | 7.0 MiB |
| `exact_phrase` (`4` hits) | 376 ms / 48.7 ms | 514 ms / 56.0 ms | 489 ms / 44.0 ms | 14.0 MiB |
| `two_words` (`1,050` hits) | 428 ms / 21.2 ms | 615 ms / 26.0 ms | 566 ms / 20.0 ms | 14.0 MiB |
| `common_word` (`7,062` hits) | 482 ms / 27.8 ms | 630 ms / 36.0 ms | 532 ms / 26.0 ms | 14.0 MiB |
| `filtered_sort` (`2,068` hits) | 508 ms / 29.7 ms | 700 ms / 45.0 ms | 626 ms / 35.0 ms | 14.0 MiB |

All three browser engines pass `make check-browser` without JSPI flags or cross-origin isolation.
