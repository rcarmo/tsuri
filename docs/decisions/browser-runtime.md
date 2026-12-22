# Browser runtime

Status: **agreed**. Requirements: TSURI-012.

## Decision

The browser query core compiles the shared `search`, `analysis`, `format` and `tree` packages with TinyGo 0.44.0 (Go 1.27.1, LLVM 22.1.4) for WASI Preview 1 (`-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`, `GOEXPERIMENT=nojsonv2`) and optimises the binary with Binaryen 131 (`wasm-opt -Oz --converge`).

- Because `-scheduler=none` disables goroutine scheduling and the reactor never blocks on host I/O, `core.wasm` imports only four synchronous Preview 1 functions: `clock_time_get`, `args_sizes_get`, `args_get` and `random_get` (`0` `poll_oneoff` imports).
- `client/src/wasm_exec.js` and `client/src/worker.js` invoke `core.wasm` exports as direct synchronous functions inside a standard Web Worker without `WebAssembly.Suspending` or `WebAssembly.promising` (JSPI) and without cross-origin isolation headers.
- The worker executes deduplicated `Needs []Need` batches and `result.data()` fragment fetches concurrently (bounded concurrency 6–8) while serialising only synchronous WASM calls, collapsing cold queries from 13–14 serial round trips to 2–3 parallel HTTP stages after bootstrap.
- `bootstrap.js` and `tsuri.js` prefetch the active `ProfileIndex` in parallel with `core.wasm` and `WebAssembly.compileStreaming`.

## Budgets and verification

Target ceilings on `R10k` (~10,000 pages × ~2,000 words) are defined in [resource-budgets.md](resource-budgets.md): client bundle ≤ 380 KiB gzip, cold first query p95 ≤ 1,000 ms loopback, warm query p95 ≤ 50 ms and peak WASM linear memory ≤ 128 MiB.

`make check-browser` verifies search, field matching, UTF-16 highlighting, snapshot refresh and HTTP fault recovery across headless Chromium, Firefox and WebKit without JSPI flags or cross-origin isolation.
