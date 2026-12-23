# Production and checkpoint resource budgets

Status: ratified (Format Major 3 measured on `R1k`, `R5k` and `R10k`).

Requirements: TSURI-006, TSURI-007, TSURI-009, TSURI-012.

## Indexing and publication budgets

Measured sequentially on 2 CPU cores (`CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOGC=100`, `GOMEMLIMIT=800MiB`) inside a 1 GiB child cgroup (`memory.oom.group=0`, swap disabled) on `R5k` (`5,000` pages, `9.91M` words, `86.2 MB` HTML) and `R10k` (`10,000` pages, `19.88M` words, `173.0 MB` HTML):

| Operation | `R5k` ceiling (measured) | `R10k` production ceiling (measured) |
|---|---:|---:|
| Full build + local `--index-dir` publish | ≤ 90 s, ≤ 192 MiB RSS (`73.5 s`, `79.4 MiB RSS`, `379.8 MiB cgroup`) | ≤ 180 s, ≤ 256 MiB RSS (`155.2 s`, `109.0 MiB RSS`, `529.4 MiB cgroup`) |
| One-page edit (`typo:1` / `insert3:1`) + publish | ≤ 8 s, ≤ 192 MiB RSS (`5.3 s`, `75.1 MiB`) | ≤ 10 s, ≤ 256 MiB RSS (`5.9–7.5 s`, `95.6–100.0 MiB RSS`) |
| One-page `add:1` / `remove:1` + publish | ≤ 12 s, ≤ 192 MiB RSS (`9.5 s`, `95 MiB`) | ≤ 24 s, ≤ 256 MiB RSS (`16.7–20.4 s`, `89.5–102.6 MiB RSS`) |
| Ten-page update (`body:10`) + publish | ≤ 15 s, ≤ 192 MiB RSS (`12.1 s`, `98 MiB`) | ≤ 30 s, ≤ 256 MiB RSS (`25.8 s`, `95.8 MiB RSS`) |
| No-op update (`noop:1`) | ≤ 1 s, 0 objects (`0.67 s`, `34.2 MiB RSS`) | ≤ 1 s, 0 objects (`0.82 s`, `44.7 MiB RSS`) |

No-op updates leave `head.json` and `root.json` untouched. `R20k` (~20,000 pages, ~40M words) is a stress profile that must complete or fail cleanly within a 1 GiB cgroup without corrupting state.

## Storage ceilings (`R10k`: 10,000 pages, 172.97 MB HTML)

| Measure | Ratified ceiling | `R10k` measured |
|---|---:|---:|
| Public index closure (`--index-dir`, excluding client JS/WASM) | ≤ 0.95× source HTML bytes | 0.92× (`151.62 MiB`: `85.63 MiB` fragments + `65.99 MiB` search trees) |
| Private `.tsuri` state | ≤ 25% of public index bytes | 9.0% (`13.68 MiB` / `151.62 MiB`) |
| Top-level `head.json` | ≤ 4 KiB | 620 B (`Manifest` 210 B) |
| Per-profile `ProfileIndex` (compressed) | ≤ 128 KiB | 54.1 KiB (`en`), 23.4 KiB (`pt`) |

## Cold-query request and byte-transfer budgets (`R10k`)

Measured on `R10k` (English profile, up to 10 result snippets via `data()`, cold engine, excluding static client JS/WASM files):

| Query class | Cold HTTP requests | Cold compressed transfer ceiling (measured) |
|---|---:|---:|
| Single mid-frequency word (10 snippets) | 24 (`2` open + `3` query + `19` page/frag) | ≤ 280 KiB (`236.6 KiB`: `98.5 KiB` query + `137.3 KiB` data) |
| Common stopword (10 snippets) | 40 (`2` open + `18` query + `20` page/frag) | ≤ 620 KiB (`576.4 KiB`: `452.5 KiB` query + `123.0 KiB` data) |
| Two-word conjunction (10 snippets) | 41 (`2` open + `20` query + `19` page/frag) | ≤ 650 KiB (`605.7 KiB`) |
| Exact two-word phrase (4 hits) | 28 (`2` open + `18` query + `8` page/frag) | ≤ 540 KiB (`493.1 KiB`) |
| Five-character prefix (10 snippets) | 28 (`2` open + `7` query + `19` page/frag) | ≤ 320 KiB (`268.9 KiB`) |
| Filtered + sorted query (10 snippets) | 42 (`2` open + `21` query + `19` page/frag) | ≤ 700 KiB (`658.5 KiB`) |
| Warm repeat in same Worker | 0 | 0 B |

## Browser runtime budgets

| Suite and measure | Ratified ceiling | Current measured |
|---|---:|---:|
| Maintainer target: client bundle (`tsuri.js` + `worker.js` + `wasm_exec.js` + `core.wasm`), gzip-9 | ≤ 380 KiB (`3 MiB` hard gate in `browser-budgets.json`) | 362.1 KiB (`370,797` B) |
| `SC-016` gate (`browser-budgets.json`, 10k synthetic pages, unpaged `page: null` + first snippet): cold first result p95 | ≤ 5,000 ms | 606.2 ms (p50 `235.8 ms`) |
| `SC-016` gate (`browser-budgets.json`, 10k synthetic pages, unpaged `page: null` + first snippet): warm p95 | ≤ 1,000 ms | 287.3 ms (p50 `54.9 ms`) |
| `SC-016` gate (`browser-budgets.json`): peak Worker WASM linear memory | ≤ 512 MiB | 160.0 MiB (unpaged 10k hits); 14.0 MiB on paged top-10 `R10k` queries |
