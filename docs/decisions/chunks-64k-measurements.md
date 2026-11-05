# 64 KiB chunks and client requests

**64 KiB targets reduced cold client requests in all five sampled queries**, compared with 16 KiB targets. A common-word query with ten displayed results fell from 36 to 22 requests; a single-term query fell from 23 to 18. Given the priority on minimal requests, 64 KiB across all public tree roles is the leading configuration for the next representative benchmark.

Measured 5 November 2026. Production code is unchanged. This is a 2,500-page synthetic comparison, not acceptance of the 10,000-page × roughly 2,000-word production workload.

## Controlled comparison

Use source revision `fe05cea314220c21c384eca9b8ff66824c4f969c`, Go 1.27.3, Linux arm64, `GOMAXPROCS=2`. A temporary bounds override lives in an isolated source copy. Generate 2,500 pages from the existing reference generator with seed 1: 19,944,032 source HTML bytes. Preserve titles, URLs, source identities, IDs, field selection, analyses and posting semantics across configurations.

| Configuration | Leaf target | Posting/member target | Internal-node target |
|---|---:|---:|---:|
| Baseline | 16 KiB | 16 KiB | 16 KiB |
| All 64 | 64 KiB | 64 KiB | 64 KiB |
| Mixed | 16 KiB | 64 KiB | 64 KiB |

For each target, minimum is target/4 and maximum is target×4. Thus **64 KiB means a pre-compression target, with 16 KiB minimum and 256 KiB maximum**, not a 64 KiB file-size cap. Inline-posting and embedded-root limits stay at 4 KiB. Fragment layout is unchanged: one object per document.

Build the whole public index, then open a fresh search engine for each query. Request at most ten English-profile results. Measure open, matching/ranking and per-result `Data` separately. Call `Data` for each selected result and generate its excerpt, as the CLI/client do. Repeat the query and all result-data calls in the same engine to measure cache reuse.

Each configuration ran sequentially in its own child cgroup: memory limit 1,400 MiB, swap disabled, `memory.oom.group=0`, PID limit 256, `GOMEMLIMIT=1000MiB`, 6 GiB virtual-address cap and a 600-second timeout. Peak cgroup memory was 967–969 MiB. All three completed with zero OOM events.

## Complete cold-query requests

Counts include head, manifest and displayed result data. Browser JS/WASM assets and HTTP overhead are excluded. The query strings use the generator's synthetic vocabulary.

| Query | Matches / displayed | 16 KiB | All 64 KiB | Mixed |
|---|---:|---:|---:|---:|
| `duckment` | 109 / 10 | 23 | **18** | 23 |
| `the` | 1,779 / 10 | 36 | **22** | 27 |
| `the duckment` | 109 / 10 | 39 | **24** | 30 |
| `"duckment plaifonds"` | 1 / 1 | 11 | **10** | 11 |
| `duckm*` | 109 / 10 | 24 | **19** | 24 |

For the common word, all-64 reduces requests by 39%. The mixed configuration loses part of the saving because its smaller statistics and values leaves still need more result-data requests.

## Request breakdown

| Query / phase | 16 KiB | All 64 KiB |
|---|---|---|
| Both queries: open | Head + manifest: 2 | Head + manifest: 2 |
| Single term: matching | 1 routing node + 2 term leaves: 3 | 1 routing node + 2 term leaves: 3 |
| Common word: matching | 1 routing node + 2 term leaves + 13 posting chunks: 16 | 1 routing node + 2 term leaves + 4 posting chunks: 7 |
| Either query: ten results | 3 statistics leaves + 5 values leaves + 10 fragments: 18 | 1 statistics leaf + 2 values leaves + 10 fragments: 13 |

All 15 repeated warm queries, including their result-data calls, made **zero additional fetches**. This assumes the same engine, an unchanged/unexpired snapshot and enough object-cache space. It does not predict every later query's cache hit rate.

## Transfer and update costs

All quantities below use actual gzip byte sums. kB and MB are decimal.

| Measure | 16 KiB | All 64 KiB | Mixed |
|---|---:|---:|---:|
| Single-term cold query | 202.3 kB | 251.9 kB | 210.7 kB |
| Common-word cold query | 456.9 kB | 530.4 kB | 463.9 kB |
| Two-word cold query | 332.3 kB | 434.0 kB | 348.1 kB |
| Exact-phrase cold query | 78.7 kB | 195.1 kB | 98.6 kB |
| Prefix cold query | 206.5 kB | 260.4 kB | 214.8 kB |
| Complete public index | 33.119 MB | 32.581 MB | 32.970 MB |
| Total public objects | 5,740 | 3,895 | 5,130 |
| Three-word edit: new bytes | 3.018 MB | 5.535 MB | 3.498 MB |
| Three-word edit: new objects | 503 | 359 | 496 |
| Ten-page edit: new bytes | 10.814 MB | 11.454 MB | 11.271 MB |
| Ten-page edit: new objects | 2,448 | 1,229 | 2,212 |
| No-op new objects / bytes | 0 / 0 | 0 / 0 | 0 / 0 |

All-64 cuts total objects by 32%, while the complete index is 1.6% smaller. The three-word edit transfers 83% more bytes but creates 29% fewer new objects. The phrase query saves only one request and transfers about 2.5 times the bytes. These tradeoffs match the stated priority on fewer requests; request counts alone do not establish lower network latency.

A three-word edit inserts `heron kingfisher egret` into the first paragraph of page 1,250. The ten-page edit uses ten distinct seed-1-selected pages. Each mutation is an independent full public rebuild from the baseline with stable document IDs. The digest-set difference counts the changed manifest once and excludes head bytes. Lineage and revision stay fixed to isolate content changes; a real publication also changes the revision/head.

At all-64, compressed term leaves have a median of 16,157 bytes, p95 of 49,416 bytes and maximum of 81,377 bytes. Compressed posting chunks have a median of 2,276 bytes, p95 of 11,717 bytes and maximum of 47,845 bytes. Many posting lists are smaller than the target. Choosing a 64 KiB target does not make every fetch 64 KiB.

## Remaining request floor

Ten snippets still require **ten separate fragment fetches**. Larger tree chunks reduce routing and metadata reads but do not change that layout. In the all-64 single-term example, the cold total is:

```text
2 bootstrap + 3 matching + 3 statistics/values + 10 fragments = 18 requests
```

Further request reduction needs a result-data layout change. P5 should compare co-located statistics/values and packed result-data objects, accounting for scattered result IDs, compressed overfetch and invalidation on edits. Packing fragments may still need one chunk per hit when the hits are far apart. Preserve query-dependent excerpts and existing phrase/highlight semantics; a fixed teaser is not an equivalent replacement.

## Verification and next measurements

- Cold-query signatures include match count, ordered document IDs, scores, URLs, titles, excerpts and field locations. All five signatures match across all three layouts.
- All 15 warm repeats make zero fetches. All three no-ops have zero new digests/bytes.
- Study `go vet` passed; every bounded run exited successfully. No production Go file changed.
- Source kit, runner, verifier, three logs and machine-readable results: `/work/notes/tsuri-chunk64/`.
- Next: use all-64 as the request-minimising candidate at the representative R1k/R5k/R10k checkpoints averaging roughly 2,000 words per page. Report full-query request counts and dependent fetch stages, not only isolated posting lookups. Test any result-data packing separately from the chunk-size comparison.

One run per configuration and operation. No browser/network timing was measured. These 2,500-page results must not be presented as production R10k figures or directly compared with the earlier 5,000-page trace counts.
