# Browser runtime

Status: **ratified in P5 (measured across Chromium, Firefox and WebKit on `R10k`)**.

Requirements: TSURI-012.

## Decision

The browser query core compiles the shared `search`, `analysis`, `format` and `tree` packages with TinyGo 0.45.0 (Go 1.27.5, LLVM 22.1.4) for WASI Preview 1 (`-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`, `GOEXPERIMENT=nojsonv2`) and optimises the binary with Binaryen 134 (`wasm-opt -Oz --converge`), recorded in `client/dist/PROVENANCE.json` under runtime `"tinygo-wasip1"`.

- Because `-scheduler=none` disables goroutine scheduling and the reactor never blocks on host I/O, `core.wasm` imports only synchronous Preview 1 functions (`clock_time_get`, `args_sizes_get`, `args_get`, `random_get`; `0` `poll_oneoff` imports).
- `client/src/wasm_exec.js` (`1.5 KiB` gzip) and `client/src/worker.js` (`4.5 KiB` gzip) invoke `core.wasm` synchronously inside a standard Web Worker using packed `uint64` `(ptr, len)` span descriptors (`input_span`, `output_span`), without `WebAssembly.Suspending`/`WebAssembly.promising` (JSPI) and without cross-origin isolation (`COOP`/`COEP`).
- `bootstrap.js` pre-starts fetches for `core.wasm`, `wasm_exec.js`, `worker.js`, `head.manifest` and the active `ProfileIndex` in parallel with `tsuri.js` immediately after `head.json` resolves (2 bootstrap waves `[1, 6]`), aborting them if entry digest verification fails; `tsuri.js` verifies every sibling digest and transfers index metadata zero-copy to the Worker on `init`.
- `QueryCursor`, `DataBatchCursor` and `Reactor.NextBatch` emit deduplicated `Needs []Need` waves (including sibling leaf prefetching and phrase word candidate filtering), and `tsuri.js` microtask-coalesces concurrent `result.data()` calls into `dataBatch` requests executed with bounded Worker concurrency (`8`).
- `search` replaces `map[uint32][]occurrence` and `map[uint32]uint32` with pointer-free `docSpan` slices, borrowed `SummaryPrimary`/`SummaryVariant` arrays and monotonic cursor scoring over `ProfileIndex` columns.
- Envelope `sha256` + `gzip` verification remains inside `core.wasm` (`format.DecodeRecord`): browser `crypto.subtle` + `DecompressionStream` measured `10.2–18.9 ms` per 16-object batch (`90 KiB` compressed → `203 KiB` raw) across engines while requiring extra `ReadableStream`/`Blob` allocations and `2.3×` larger uncompressed JS→WASM copies.

## Measured `R10k` results (`10,000` pages × `~2,000` words)

Client bundle gzip total: **`352.5 KiB`** (`core.wasm` `341.7 KiB` after replacing `encoding/json` with `internal/jsonwire` and `uniseg` full tables with `internal/grapheme`, `tsuri.js` `4.6 KiB`, `worker.js` `4.5 KiB`, `wasm_exec.js` `1.5 KiB`; ceiling `≤ 380 KiB`).

End-to-end loopback measurements (cold = `TsuriBootstrap.load` + `search` + `10` concurrent `result.data()` snippets; warm = cached `search` + `10` `result.data()` snippets):

| Query (`R10k`, `en`) | Chromium cold / warm p50 | Firefox cold / warm p50 | WebKit cold / warm p50 | Peak WASM memory |
|---|---:|---:|---:|---:|
| `single_term` (`1,050` hits) | `309 ms` / `14.3 ms` | `458 ms` / `15.0 ms` | `300 ms` / `12.0 ms` | `3.5 MiB` |
| `prefix` (`1,080` hits) | `308 ms` / `7.4 ms` | `449 ms` / `13.0 ms` | `389 ms` / `9.0 ms` | `7.0 MiB` |
| `exact_phrase` (`4` hits) | `376 ms` / `48.7 ms` | `514 ms` / `56.0 ms` | `489 ms` / `44.0 ms` | `14.0 MiB` |
| `two_words` (`1,050` hits) | `428 ms` / `21.2 ms` | `615 ms` / `26.0 ms` | `566 ms` / `20.0 ms` | `14.0 MiB` |
| `common_word` (`7,062` hits) | `482 ms` / `27.8 ms` | `630 ms` / `36.0 ms` | `532 ms` / `26.0 ms` | `14.0 MiB` |
| `filtered_sort` (`2,068` hits) | `508 ms` / `29.7 ms` | `700 ms` / `45.0 ms` | `626 ms` / `35.0 ms` | `14.0 MiB` |

All three browser engines pass `make check-browser` without JSPI flags or cross-origin isolation, within the `≤ 1,000 ms` cold ceiling and `≤ 128 MiB` (`14 MiB` peak) WASM memory ceiling.
