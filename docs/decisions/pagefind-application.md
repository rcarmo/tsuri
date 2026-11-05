# Pagefind-derived changes

**Tsuri now uses 64 KiB chunk targets for every role and level, and `data()` no longer reads a statistics row.** On the 2,500-page synthetic corpus, cold requests for the five sampled queries fell from 18/22/24/10/19 (the 64 KiB study) to 17/21/23/9/18. The inline posting limit stays 4 KiB because larger limits gave no request gain and larger edit deltas.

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
