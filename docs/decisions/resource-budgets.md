# Production and checkpoint resource budgets

Status: **ratified in P4 (Format Major 3 measured on `R1k`, `R5k`, `R10k`)**.

Requirements: TSURI-006, TSURI-007, TSURI-009, TSURI-012.

## Indexing and publication budgets

Measured sequentially on 2 CPU cores (`CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOGC=100`, `GOMEMLIMIT=800MiB`) inside a 1 GiB child cgroup (`memory.oom.group=0`, swap disabled) on `R5k` (`5,000` pages, `9.91M` words, `86.2 MB` HTML) and `R10k` (`10,000` pages, `19.88M` words, `173.0 MB` HTML):

| Operation | `R5k` ceiling (P4 measured) | `R10k` production ceiling (P4 measured) |
|---|---:|---:|
| Full build + local `--index-dir` publish | ≤ 100 s, ≤ 1,024 MiB (`91.5 s`, `0` OOM) | ≤ 200 s, ≤ 1,024 MiB (`190.4 s`, `0` OOM) |
| One-page edit (`typo:1` / `insert3:1`) + publish | ≤ 8 s, ≤ 256 MiB (`5.3 s`, `75.1 MiB`) | ≤ 10 s, ≤ 256 MiB (`5.1–6.7 s`, `108–127 MiB`) |
| One-page `add:1` / `remove:1` + publish | ≤ 12 s, ≤ 256 MiB (`9.5 s`, `95 MiB`) | ≤ 22 s, ≤ 256 MiB (`16.1–18.9 s`, `170–202 MiB`) |
| Ten-page update (`body:10`) + publish | ≤ 15 s, ≤ 256 MiB (`12.1 s`, `98 MiB`) | ≤ 25 s, ≤ 256 MiB (`23.1 s`, `169.8 MiB`) |
| No-op update (`noop:1`) | ≤ 1 s, 0 objects (`0.66 s`, `24 MiB`) | ≤ 1 s, 0 objects (`0.81 s`, `43.1 MiB`) |

No-op updates leave `head.json` and `root.json` untouched. `R20k` (~20,000 pages, ~40M words) is a stress run that must complete or fail cleanly within the 1 GiB cgroup without corrupting state.

## Ratified Format Major 3 storage ceilings

| Measure (`R10k` × ~2,000 words, `172.97 MB` HTML) | Ratified ceiling | P4 `R10k` measured | Legacy `R5k` baseline (`7bc4164`) |
|---|---:|---:|---:|
| Public index closure (`--index-dir`, excluding client JS/WASM) | ≤ 0.95× source HTML bytes | **0.92×** (`151.62 MiB`: `85.63 MiB` fragments + `65.99 MiB` search trees) | 1.66× (`143.34 MB` / `86.23 MB`) |
| Private `.tsuri` state | **≤ 25%** of public index bytes | **9.0%** (`13.68 MiB` / `151.62 MiB`) | 116.6% (`167.07 MB` / `143.34 MB`) |
| Top-level `head.json` | ≤ 4 KiB | **620 B** (`Manifest` **210 B**) | 238 B |
| Per-profile `ProfileIndex` (compressed) | ≤ 128 KiB | **54.1 KiB** (`en`), **23.4 KiB** (`pt`) | 252.9 KiB cross-language manifest at `R5k` |

## Cold-query request, RTT-stage and byte-transfer budgets

Measured on `R10k` (English profile, up to 10 result snippets via `data()`, cold engine, excluding client JS/WASM assets; RTT stages and parallel batching complete in P5):

| Query class | Target RTT stages (after P5) | Cold HTTP requests (P4 `R10k` measured) | Cold compressed transfer ceiling (P4 `R10k` measured) | `R5k` baseline (`7bc4164`) |
|---|---:|---:|---:|---:|
| Single mid-frequency word (10 snippets) | ≤ 4 | `24` (`3` query + `19` page/frag + `2` open) | ≤ 280 KiB (**236.6 KiB**: `98.5 KiB` query + `137.3 KiB` data) | 15 req / 471.2 kB |
| Common stopword (10 snippets) | ≤ 5 | `40` (`18` query + `20` page/frag + `2` open) | ≤ 620 KiB (**576.4 KiB**: `452.5 KiB` query + `123.0 KiB` data) | 16 req / 1,015.9 kB |
| Two-word conjunction (10 snippets) | ≤ 5 | `41` (`20` query + `19` page/frag + `2` open) | ≤ 650 KiB (**605.7 KiB**) | 19 req / 944.6 kB |
| Exact two-word phrase (4 hits) | ≤ 5 | `28` (`18` query + `8` page/frag + `2` open) | ≤ 540 KiB (**493.1 KiB**) | 9 req / 564.3 kB |
| Five-character prefix (10 snippets) | ≤ 4 | `28` (`7` query + `19` page/frag + `2` open) | ≤ 320 KiB (**268.9 KiB**) | 19 req / 552.9 kB |
| Filtered + sorted query (10 snippets) | ≤ 5 | `42` (`21` query + `19` page/frag + `2` open) | ≤ 700 KiB (**658.5 KiB**) | 18 req / 994.7 kB |
| Warm repeat of any query above | 0 | 0 (**0**) | 0 B (**0 B**) | 0 req / 0 B |

## Browser runtime budgets (`R10k`, Chromium, Firefox and WebKit)

| Measure | Ceiling |
|---|---:|
| Client bundle (`tsuri.js` + `worker.js` + `wasm_exec.js` + `core.wasm`), gzip | ≤ 380 KiB |
| Cold first query (loopback, including worker startup and 10 snippets), p95 | ≤ 1,000 ms |
| Warm query (same worker, cached objects), p95 | ≤ 50 ms |
| Peak WASM linear memory on `R10k` queries | ≤ 128 MiB |
