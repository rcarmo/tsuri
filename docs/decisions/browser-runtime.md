# Browser runtime

Status: **agreed runtime; budgets provisional**. Requirements: TSURI-012.

## Decision

The browser core is the native `search` and `analysis` packages compiled with TinyGo 0.44.0 (Go 1.27.1, LLVM 22.1.4) for WASI Preview 1. It runs in a dedicated worker through a source-controlled Preview 1 adapter that awaits clock deadlines through JSPI (JavaScript Promise Integration).

- The adapter reacquires memory views after each suspension and initialises once.
- Missing JSPI rejects startup.
- TinyGo builds use `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`.
- Binaryen 131 optimises the module with `wasm-opt -Oz --converge`, without fast-math flags.
- The build pins `GOEXPERIMENT=nojsonv2` behind the existing `encoding/json` API. Typed errors are unchanged; unexpected internal panics trap instead of printing diagnostics.
- Provenance records the Go experiment, runtime, exact TinyGo, Go, LLVM and Binaryen versions, both commands, assets and source closure.
- Native builds use ordinary Go. Browser operations use the same synchronous Go reactor and do not require goroutine scheduling.

There is one browser compiler path and no Asyncify or JavaScript query implementation.

## Rationale

| Option | Outcome |
|---|---|
| TinyGo without a scheduler | Smaller WASM while retaining the shared query and analysis implementation. The worker owns asynchronous I/O. |
| Separate JavaScript query core | Would need a second implementation of decoding, ranking and excerpts, held to native parity. |
| Standard Go | Larger WASM with precise collector controls. |

TinyGo's `debug.SetMemoryLimit` and `debug.SetGCPercent` are no-ops. Its automatic collector remains enabled; memory and latency must be measured on the release corpus. A smaller binary does not establish representative R10k budget acceptance. See [footprint reductions](footprint-reduction.md) for controlled size measurements and their exclusions.

## Budgets

Release ceilings for the browser benchmark ([`browser-benchmark.json`](browser-benchmark.json), [`browser-budgets.json`](browser-budgets.json)):

| Measure | Ceiling | Architecture goal |
|---|---:|---:|
| Client assets, gzip | 3 MiB | 300 KiB |
| Cold first result, p95 | 5,000 ms | 1,000 ms |
| Warm query, p95 | 1,000 ms | 100 ms |
| Peak WASM linear memory | 512 MiB | — |

Notes:

- The budget checker rejects missing memory measurements.
- WASM memory excludes the JavaScript heap and browser-process memory.
- Loopback latency excludes WAN conditions.

These are earlier provisional ceilings, not accepted representative budgets. The current production target is R10k averaging roughly 2,000 source words per page ([index layout](index-layout.md)); browser release acceptance remains deferred. A future acceptance run also covers:

- representative site content
- mobile browsers
- static hosting without cross-origin isolation headers

## Required checks

Each check runs in Chromium, Firefox and WebKit without cross-origin isolation:

- full search and lazy data
- missing and corrupt object recovery
- worker lifecycle, stale handles, duplicate initialisation and missing JSPI
