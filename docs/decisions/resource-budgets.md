# Production and checkpoint resource budgets

Status: **agreed**. Grounded in the [staged 2,000-word baseline](r10k-baseline-measurements.md); enforced across P3–P7.

Requirements: TSURI-006, TSURI-007, TSURI-009, TSURI-012.

## Indexing and publication budgets

Measured sequentially on 2 CPU cores (`CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOGC=100`, `GOMEMLIMIT=800MiB`) inside a 1 GiB child cgroup (`memory.oom.group=0`, swap disabled) on `R5k` (~5,000 pages, ~9.91M words, 86.2 MB HTML) and `R10k` (~10,000 pages, ~19.88M words, 173.0 MB HTML):

| Operation | `R5k` intermediate ceiling | `R10k` production ceiling |
|---|---:|---:|
| Full build + local `--index-dir` publish | ≤ 30 s, ≤ 512 MiB peak RSS | ≤ 60 s, ≤ 640 MiB peak RSS |
| One-page update (`typo:1` / `insert3:1` / `add:1` / `remove:1`) + publish | ≤ 5 s, ≤ 256 MiB peak RSS | ≤ 10 s, ≤ 384 MiB peak RSS |
| Ten-page update (`body:10`) + publish | ≤ 8 s, ≤ 320 MiB peak RSS | ≤ 15 s, ≤ 448 MiB peak RSS |
| No-op update (`noop:1`) | ≤ 1 s, 0 objects written | ≤ 1 s, 0 objects written |

No-op updates leave `head.json` and `root.json` untouched. `R20k` (~20,000 pages, ~40M words) is a later stress run that must complete or fail cleanly within the 1 GiB cgroup without corrupting state.

## Storage budgets

| Measure (`R10k` × ~2,000 words) | Ceiling | Baseline at `R5k` (`7bc4164`) |
|---|---:|---:|
| Public index closure (`--index-dir`, excluding client JS/WASM) | ≤ 0.65× source HTML bytes (ratify final ceiling in P4) | 1.66× (`143.34 MB` / `86.23 MB`) |
| Private `.tsuri` state | ≤ 25% of public index bytes | 116.6% (`167.07 MB` / `143.34 MB`) |
| Top-level `head.json` | ≤ 4 KiB | 238 B |
| Per-profile `ProfileIndex` (compressed) | ≤ 256 KiB | 252.9 KiB cross-language manifest at `R5k` |

## Cold-query request, RTT-stage and byte-transfer budgets

Measured on `R10k` (English profile, up to 10 result snippets via `data()`, cold engine, excluding client JS/WASM assets):

| Query class | Dependent RTT stages | Cold HTTP requests | Cold compressed transfer | `R5k` baseline (`7bc4164`) |
|---|---:|---:|---:|---:|
| Single mid-frequency word (10 snippets) | ≤ 3 (`head` → `ProfileIndex` → `TermLeaf` → parallel fragments; `ProfileIndex` prefetched with WASM) | ≤ 13 | ≤ 180 kB | 15 req / 5 RTT / 471.2 kB |
| Common stopword (`the`, 10 snippets) | ≤ 4 (adds at most 1 parallel `PostingChunk` stage) | ≤ 15 | ≤ 350 kB | 16 req / 5 RTT / 1,015.9 kB |
| Two-word conjunction (10 snippets) | ≤ 4 | ≤ 16 | ≤ 320 kB | 19 req / 5 RTT / 944.6 kB |
| Exact two-word phrase (1–2 hits) | ≤ 3 | ≤ 6 | ≤ 120 kB | 9 req / 5 RTT / 564.3 kB |
| Five-character prefix (10 snippets) | ≤ 4 | ≤ 16 | ≤ 260 kB | 19 req / 5 RTT / 552.9 kB |
| Filtered + sorted query (10 snippets) | ≤ 4 | ≤ 17 | ≤ 380 kB | 18 req / 5 RTT / 994.7 kB |
| Warm repeat of any query above | 0 | 0 | 0 B | 0 req / 0 B |

## Browser runtime budgets (`R10k`, Chromium, Firefox and WebKit)

| Measure | Ceiling |
|---|---:|
| Client bundle (`tsuri.js` + `worker.js` + `wasm_exec.js` + `core.wasm`), gzip | ≤ 380 KiB |
| Cold first query (loopback, including worker startup and 10 snippets), p95 | ≤ 1,000 ms |
| Warm query (same worker, cached objects), p95 | ≤ 50 ms |
| Peak WASM linear memory on `R10k` queries | ≤ 128 MiB |
