# Browser runtime

Status: **agreed runtime; budgets provisional**. Requirements: TSURI-012.

## Decision

The browser core is the native `search` and `analysis` packages compiled with standard Go (1.27.1) for WASI Preview 1. It runs in a dedicated worker through a source-controlled Preview 1 adapter that awaits clock deadlines through JSPI (JavaScript Promise Integration).

- The adapter reacquires memory views after each suspension and initialises once.
- Missing JSPI rejects startup.
- Client builds use `-trimpath`.
- Provenance records the runtime, exact Go version, flags, assets and source closure.

There is one engine and one toolchain path. There is no TinyGo, asyncify or JavaScript query core.

## Rationale

| Option | Outcome |
|---|---|
| TinyGo with asyncify | Conservative GC pauses and heap growth made a 10,000-page workload unstable, peaking at 2.5 GiB. |
| Separate JavaScript query core | Would need a second implementation of decoding, ranking and excerpts, held to native parity. |
| **Standard Go** | Precise collector and a single implementation. Costs a larger binary, which the budgets below accept. |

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

The ceilings will be re-measured on the reference corpus R65k ([index layout](index-layout.md)) in phase M10. That run also covers:

- representative site content
- mobile browsers
- static hosting without cross-origin isolation headers

## Required checks

Each check runs in Chromium, Firefox and WebKit without cross-origin isolation:

- full search and lazy data
- missing and corrupt object recovery
- worker lifecycle, stale handles, duplicate initialisation and missing JSPI
