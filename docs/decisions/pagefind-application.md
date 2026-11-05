# Pagefind-derived changes

Tsuri uses one terms tree per profile, a manifest document-to-fragment table, 128 KiB embedded terms roots and up to 4 MiB inline postings. Other roots and inline memberships remain 4 KiB. Every role and level retains the 64 KiB chunk target. This reduces separate field routes and lets `data()` read one fragment without a values route.

The earlier per-field measurements below are retained as historical evidence. Their inline-limit result does not apply to the unified layout. The production workload remains 10,000 pages averaging about 2,000 source words; the 2,500-page comparison does not establish production acceptance.

## Profile-wide layout

Terms rows are ordered by `(retrieval key, field)` and routed as `key + U+0000 + field`. The analyser and profile belong to the terms leaf; each row supplies its field. Posting chunks still carry the field and key. Prefix scans filter rows by field before matching, preserving field isolation.

Each manifest profile contains field totals, the shared terms root, statistics/values/filter/sort roots and sorted absolute document IDs with fragment digest and sizes. The values tree remains available for whole-generation validation. Verification requires identical page-table and values IDs/descriptors. Result resolution fetches the fragment, checks its document ID and takes the URL from it. The stored manifest limit is 1 MiB.

The format remains pre-release minor 0 under TSURI-006.4 M0. Existing indexes must be rebuilt with the matching reader; there is no compatibility decoder for the earlier layout. Larger roots/postings and the page table trade metadata bytes and edit deltas for fewer HTTP requests. The measurements below use production limits; structural test overrides are not present in the measurement binary.

## Unified-layout measurement

The 2,500-page seed-1 comparison contains 19,944,032 source bytes. Cold engine requests include head, manifest and up to ten result fragments; runtime assets and HTTP overhead are excluded. The query signatures cover result IDs, scores, positions and excerpts. All five signatures and match counts equal the earlier per-field run; all five warm repeats make zero requests.

| Query | Matches | Cold requests | Bytes | Pagefind requests |
|---|---:|---:|---:|---:|
| `duckment` | 109 | 13 | 262,459 | 13 |
| `the` | 1,779 | 13 | 493,656 | 13 |
| `the duckment` | 109 | 14 | 364,965 | 14 |
| `"duckment plaifonds"` | 1 | 5 | 206,143 | 5 |
| `duckm*` | 109 | 14 | 307,367 | — |

The first two queries read one terms leaf; the two-word, phrase and prefix queries read two. Each requested result reads only its fragment. Bootstrap is two requests, including a 140,147-byte manifest (140,385 bytes with the head). This matches the four measured Pagefind request targets on this corpus. Feature, extraction and ranking differences still preclude a feature-equivalence claim.

The public generation has 3,107 objects and 32,688,322 stored bytes, including 594 terms leaves and 2,500 fragments. The earlier per-field generation had 3,895 objects and 32,581,380 bytes. The new layout reduces files while adding 106,942 stored bytes. No-op rebuilds add zero objects. A three-word edit adds 243 objects / 6,025,204 bytes; ten edited pages add 610 objects / 12,044,037 bytes. These are digest deltas against a complete rebuild with fixed IDs, not upload wall times. The three-word edit previously added 359 objects / 5,535,262 bytes.

The initial in-memory build took 21.5 seconds. The sequential build/query/delta measurement peaked at 917,921,792 bytes in a 1,100 MiB child cgroup, with zero OOM kills, `GOMAXPROCS=2` and `GOMEMLIMIT=800MiB`. This measures shorter synthetic pages; representative R10k × roughly 2,000 source words remains pending.

## Verification and exclusions

Verified on Linux/arm64 with Go 1.27.3. All 33 native packages were checked one at a time; packages with no tests were compiled. Repaired packages were rerun after changes. `go vet ./...`, `go vet -tags bdd ./tests/bdd`, `make spec-check` and `git diff --check` pass. Spec-check checks seed integrity only.

The client was rebuilt with Go 1.27.1, TinyGo 0.44.0, LLVM 22.1.4 and Binaryen 131. Build ID: `d8a0f2d13cdd2283`; `core.wasm`: 1,478,763 bytes. `client.TestDistIsCurrent` and the evidence package pass. Native tests include a separate production-limit regression; small structural fixtures lower posting/root limits to exercise chunked routes without large corpora.

Seven split BDD feature processes pass: analysis, extraction, format, index, query, index-layout and the selected tsuri-acceptance scenarios. Commands use `go test -tags bdd -count=1 -run '^TestFeatures$' -timeout 20m ./tests/bdd`, `TSURI_BDD_PATHS=<feature>.feature` and `TSURI_TEST_SMALL_LAYOUT=1`. Selection excludes `@consumer-external`, `@browser`, `@benchmark`, `@bench`, SC-001, SC-016, SC-019 and SC-022. These last four scenarios invoke browser or browser-performance work without an `@browser` tag.

SC-029's mixed field/release scenario is also outside the completed BDD claim: it invokes active fuzzing, browser differential, cross-build and asset gates. An attempted run failed when nested compiler caches exhausted capped temporary storage. Its native field/storage/ranking tests pass through the package suite, but that does not make the entire scenario pass. The scenario and its required gates remain intact; no success stub or skipped-step substitution was added. Full `make verify`, browser acceptance, cross-build release acceptance and representative R10k validation are not claimed.

Verification used child cgroups capped at 1,100 MiB, `GOMEMLIMIT=800MiB`, `GOMAXPROCS=2`, no swap and `memory.oom.group=0`. Slow disk-backed publication runs were stopped and rerun using capped temporary storage: 256 MiB for native package scratch, then 384 MiB for split BDD scratch, with compiler caches moved to disk. Process-restart and injected-operation-failure checks passed; these runs do not establish physical power-loss durability. There were no OOM kills. Raw workspace receipts are in `/work/notes/pagefind-apply/logs/`; this is development verification of the working tree after checkpoint `024faee`, not tagged release evidence.

## Earlier per-field measurements

Measured 5 November 2026 against Pagefind v1.5.2 (analysis in the workspace notes, not in this repository). This is not acceptance of the 10,000-page × roughly 2,000-word production workload.

## Changes

| Change | Before | After |
|---|---|---|
| Leaf target / min / max | 8 / 2 / 32 KiB | 64 / 16 / 256 KiB |
| Internal node target / min / max | 16 / 4 / 64 KiB | 64 / 16 / 256 KiB |
| Posting and member chunk target / min / max | 16 / 4 / 64 KiB | 64 / 16 / 256 KiB |
| Inline and root limits | 4 KiB | 4 KiB (unchanged) |
| `data()` reads | statistics row, values row, fragment | values row, fragment |

The format minor stays 0. No release exists, and TSURI-006.4 lets phase M0 revise parameters before the first release. Objects built before this change are not compatible with readers after it.

`data()` previously checked claimed field lengths against a statistics row. Field lengths now come from verified posting word counts (`Posting.WordCount`) and are checked against the fragment. Ranking still reads statistics leaves.

## Inline-limit study

Same corpus and method as [64 KiB chunks](chunks-64k-measurements.md), with 64 KiB targets and no statistics read in `data()`.

| Inline limit | `duckment` | `the` | `the duckment` | phrase | `duckm*` | Objects | Three-word edit |
|---:|---:|---:|---:|---:|---:|---:|---|
| 4 KiB | 17 | 21 | 23 | 9 | 18 | 3,895 | 359 objects, 5,535,262 B |
| 16 KiB | 17 | 21 | 23 | 9 | 18 or more | 3,189 | 294 objects, 5,934,944 B |
| 64 KiB | no better than 16 KiB | | | | | 3,097 | |

Larger inline limits co-locate more postings with terms leaves but make those leaves bigger; the queries above already fetch the same leaf count, so requests do not fall.

## Production-code check

Built from the committed code (all-64 KiB, inline 4 KiB, no statistics read) on the 2,500-page seed-1 prefix, ten English results with snippets, cold engine. Counts include head and manifest; browser assets are excluded.

| Query | Matches | Requests | Bytes |
|---|---:|---:|---:|
| `duckment` | 109 | 17 | 246,244 |
| `the` | 1,779 | 21 | 524,743 |
| `the duckment` | 109 | 23 | 428,344 |
| phrase | 1 | 9 | 189,364 |
| `duckm*` | 109 | 18 | 254,714 |

Ten-result `data()` is 12 requests: ten fragments and two values leaves. Index: 3,895 objects, 32,581,380 B. One three-word edit: 359 objects, 5,535,262 B. Peak memory 1,017 MiB in a 1,400 MiB cgroup, zero OOM events.

Pagefind made 13 cold data requests for the single- and common-word queries on the same corpus. Both systems fetch ten fragments for ten snippets; packing result data (P5) is the remaining lever.
