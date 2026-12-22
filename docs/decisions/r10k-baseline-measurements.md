# Representative 2,000-word baseline (`R1k`, `R5k`, `R10k`)

At `7bc4164` under a 1 GiB child cgroup (`memory.oom.group=0`, swap disabled, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOMEMLIMIT=800MiB`, `GOGC=100`, Linux/arm64, Go 1.27.3), the legacy two-writer and triple-verification pipeline completes `R1k` in 112.8 s and `R5k` in 547.8 s (`1,024.2 MiB` cgroup peak), hits the 1 GiB cgroup ceiling and exceeds 600 s on `R10k`, and exceeds per-step timeouts on every non-empty incremental update (`typo:1`, `insert3:1`, `add:1`, `remove:1`, `body:10`). Sashimi site pages are absent from this workspace and were not compared.

## Corpus shape (`LengthScale = "2k"`, seed 1)

| Stage | Pages (EN / PT) | Source HTML | Total words | Mean / p50 / p95 / max words |
|---|---:|---:|---:|---:|
| `R1k` | 1,000 (709 / 291) | 17.61 MB | 2,023,994 | 2,024 / 1,569 / 5,245 / 14,046 |
| `R5k` | 5,000 (3,537 / 1,463) | 86.23 MB | 9,908,762 | 1,982 / 1,531 / 5,050 / 14,046 |
| `R10k` | 10,000 (7,062 / 2,938) | 172.97 MB | 19,883,567 | 1,988 / 1,519 / 5,053 / 14,046 |

`R1k` and `R5k` are exact deterministic prefixes of `R10k`. `Legacy800` retains the earlier ~816-word distribution for historical digest checks.

## Build and incremental update baseline

Commands ran via `make bench-build` (`tools/cgroup-run.sh`). Incremental step timeouts were 40 s (`R1k` 64 KiB), 25 s (`R1k` 16 KiB) and 20 s (`R5k` 64 KiB); initial build timeout was 600 s.

| Run / step | Status | Wall (s) | CPU (s) | Allocated | Mallocs | Cgroup peak | Public / private |
|---|---|---:|---:|---:|---:|---:|---:|
| `R1k` 64 KiB `initial` | passed | 112.83 | 100.25 | 15.37 GB | 220.78M | 420.7 MiB | 30.36 MB / 35.21 MB |
| `R1k` 64 KiB `noop:1` | passed | 0.55 | 0.37 | 5.5 MB | 68.5k | 8.9 MiB | 0 new objects |
| `R1k` 64 KiB `typo:1` .. `body:10` | timeout | >40.2 | >38.9 | — | — | 49.8–157.9 MiB | — |
| `R1k` 16 KiB `initial` | passed | 135.64 | 98.37 | 15.77 GB | 228.12M | 428.5 MiB | 30.82 MB / 35.99 MB |
| `R5k` 64 KiB `initial` | passed | 547.79 | 489.67 | 76.32 GB | 1,113.22M | 1,024.2 MiB | 143.34 MB / 167.07 MB |
| `R5k` 64 KiB `noop:1` | passed | 0.56 | 0.39 | 10.2 MB | 94.9k | 11.0 MiB | 0 new objects |
| `R5k` 64 KiB `typo:1` .. `body:10` | timeout | >20.2 | >20.4 | — | — | 92.9–100.5 MiB | — |
| `R10k` 64 KiB `initial` | timeout at 1 GiB cap | 600.25 | 526.03 | — | — | 1,024.3 MiB | — |

### Profiled root causes

1. **Initial build duplication (`R1k` CPU and `allocs` profiles).** `publish.Publish` consumes 45.29 s (45.7% of CPU) vs 42.66 s (43.0%) in `build.PrepareSpooled`, because `CheckPlan` (`publish/transitions.go`, `publish/public.go`) and `VerifyCandidate` (`publish/native.go`) re-decode and re-verify the newly built generation (`PostingBody.readCBOR` allocates 1.89 GB). `encoding/gob` run sorting (`saferio.ReadData` 1.02 GB + `reflect.unsafe_NewArray` 890.6 MB + `BuildTermsSorted` 759.6 MB) and triple CBOR decoding of `ChangeSpool` (`build.normaliseDocument` 1.20 GB) account for 3.87 GB on `R1k` alone.
2. **Incremental `EditProfileTerms` uncached leaf storms.** On a 5-page ~2,000-word fixture, a single `typo:1` edit takes 19.15 s and allocates **3.11 GB** (`56.82M` mallocs): `index.EditProfileTerms` calls `tree.Lookup` with a fresh uncached loader for every retrieval key in the edited page (~1,200 keys), gunzipping, validating and CBOR-splitting the entire 4 MiB-inline `TermLeaf` thousands of times across `Prepare` and `CheckPlan` (`Collection.split` 1.14 GB, `TermLeaf.readCBOR` 1.49 GB).

## Storage breakdown by role (`64 KiB` target)

| Role (`R5k`, 86.23 MB HTML) | Scope | Objects | Total | Min | p50 | p95 | Max |
|---|---|---:|---:|---:|---:|---:|---:|
| `Fragment` | public | 5,000 | 93.78 MB | 1.62 kB | 14.77 kB | 46.77 kB | 122.72 kB |
| `TermLeaf` | public | 2,400 | 48.78 MB | 0.12 kB | 15.28 kB | 51.24 kB | 438.76 kB |
| `Manifest` | public | 1 | 252.91 kB | 252.91 kB | 252.91 kB | 252.91 kB | 252.91 kB |
| `ValuesLeaf` | public | 6 | 213.70 kB | 15.92 kB | 22.19 kB | 98.49 kB | 98.49 kB |
| `SortLeaf` | public | 7 | 162.00 kB | 1.73 kB | 12.47 kB | 74.52 kB | 74.52 kB |
| `Node` | public | 5 | 92.24 kB | 12.79 kB | 19.84 kB | 23.26 kB | 23.26 kB |
| `FilterLeaf` | public | 2 | 34.25 kB | 12.09 kB | 12.09 kB | 22.16 kB | 22.16 kB |
| `StatsLeaf` | public | 3 | 27.42 kB | 5.58 kB | 8.49 kB | 13.35 kB | 13.35 kB |
| `duplicated_public_object` | private | 7,424 | 143.34 MB | 0.12 kB | 14.95 kB | 48.05 kB | 438.76 kB |
| `DocLeaf` | private | 826 | 23.47 MB | 6.13 kB | 25.43 kB | 58.12 kB | 109.41 kB |
| `IntervalLeaf` + `KeyLeaf` + `Node` + `root.json` | private | 14 | 262.10 kB | — | — | — | — |

Four scale effects appear at `R5k` that were absent from the 2,500-page 800-word corpus:

- `Fragment` objects account for **65.4%** of public bytes (`93.78 MB` vs `86.23 MB` HTML) because `Fragment.Spans` encodes two absolute `uint32` offsets per token alongside full text.
- `duplicated_public_object` accounts for **85.8%** of private `.tsuri` bytes (`143.34 MB` of `167.07 MB`).
- `Terms` exceeds the 128 KiB embedded root limit (`2,400` leaf entries with both `Low` and `High` keys plus 32-byte digests), spilling to `Level = 2` (`5` `Node` objects) and adding an extra `Node` HTTP fetch and extra RTT stage.
- `InlineLimit = 4 MiB` places 3,537-document stopwords directly inside `TermLeaf`, creating compressed leaves up to **438.8 kB** (`TermLeaf` max).

## Cold-query requests, RTT stages and transferred bytes

Every cold query opens a fresh `search.Engine` and fetches up to 10 result fragments; all warm repeats on the same engine made **0 requests / 0 bytes**.

| Query | `R1k` 64 KiB (req / RTT / kB) | `R1k` 16 KiB (req / RTT / kB) | `R5k` 64 KiB (req / RTT / kB) |
|---|---:|---:|---:|
| `single_term` | 13 / 4 / 284.1 | 14 / 4 / 363.7 | 15 / 5 / 471.2 |
| `common_word` (`the`) | 14 / 4 / 340.2 | 15 / 4 / 408.8 | 16 / 5 / 1,015.9 |
| `two_words` | 15 / 4 / 393.8 | 17 / 4 / 462.6 | 19 / 5 / 944.6 |
| `exact_phrase` | 6 / 4 / 197.0 (1 hit) | 6 / 4 / 216.5 (1 hit) | 9 / 5 / 564.3 (2 hits) |
| `prefix` | 15 / 4 / 363.3 | 17 / 4 / 379.1 | 19 / 5 / 552.9 |
| `filtered_sort` | 16 / 4 / 448.7 | 17 / 4 / 517.3 | 18 / 5 / 994.7 |

At `R1k`, switching every tree role uniformly to 16 KiB while keeping `InlineLimit = 4 MiB` and `TermsRootLimit = 128 KiB` overflows `TermsRootLimit` (`q=2` instead of `q=1`) and increases both requests and bytes. Lowering cold transfer bytes without adding requests requires P4's combination: per-profile `ProfileIndex` with compact single-boundary-key `Level = 1` routing, co-located word-count columns (deleting `StatsLeaf`), a bounded `InlineLimit` (`16–32 KiB`) so stopwords spill into 64 KiB `PostingChunk`s, and delta-encoded `Fragment.Spans`.
