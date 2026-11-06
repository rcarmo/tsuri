# Indexing RAM and client size

Status: implemented and measured on the controlled 2,500-page corpus. Representative production acceptance remains pending.

The changes preserve the public index bytes, validation and 13/13/14/5 cold requests. The user requests the minimum achievable footprint, accepting explicit speed/storage trade-offs; no hard byte budget has been ratified.

## Implementation

- Full in-memory builds retain compact 40-byte field occurrences and sort 12-byte references, then use the existing streaming terms assembler. They no longer retain per-key/per-document maps and the complete encoded terms collection together. A profile-local string dictionary is capped at 4,096 entries; clearing it bounds scratch for unique vocabularies. Single-occurrence postings avoid a temporary term slice.
- Extraction reserves capacity for each normalised input part, allocates the token array once, and lets token text refer to its extraction's owned display string. It computes UTF-8 byte coordinates while scanning, without a per-rune integer-offset table. Mutable output slices remain independently owned. Holding one token string may retain its extraction's display string.
- The WASM build pins `GOEXPERIMENT=nojsonv2` behind the existing `encoding/json` API and uses TinyGo `-opt=z -panic=trap`, followed by Binaryen `-Oz --converge`. Provenance records the Go experiment and rejects unpinned records. Typed errors remain unchanged; unexpected internal panics trap instead of printing diagnostic strings.

The library changes introduce no filesystem I/O or global GC setting. The mature CBOR codec, Unicode normalisation, stemming and validation remain in place. No alternate query runtime was introduced.

## Method

All rows use the same 2,500-page seed-1 corpus: 19,944,032 source bytes, shorter pages than the production target. Native measurements use Go 1.27.3 on Linux/arm64, `GOMAXPROCS=2`, a 1,100 MiB child cgroup, no swap and `memory.oom.group=0`. RSS is sampled every roughly 250 ms; kernel maxima use `getrusage` for the library driver and GNU time for the CLI. MiB means 1,048,576 bytes. The parent workspace has a 2 GiB limit.

Baseline revision: `9fcaadf`. Final measurements describe the source changes accompanying this decision and client build `f7756c6ab1a82461`. These are development comparisons, not tagged release evidence.

## In-memory library build

The driver retains source HTML and extracted documents and calls `index.BuildGeneration`. The library does not change the host process's GC settings.

| Source / process setting | Peak process RSS | Extraction + indexing |
|---|---:|---:|
| Baseline, `GOGC=100`, `GOMEMLIMIT=800MiB` | 773.8 MiB | 22.6 s |
| Optimised, same settings | 652.4 MiB | 24.5 s |
| Baseline, `GOGC=10`, `GOMEMLIMIT=800MiB` | 743.7 MiB | 26.1 s |
| Optimised, same `GOGC=10` settings | 370.9 MiB | 28.6 s |
| Optimised, `GOGC=25`, `GOMEMLIMIT=800MiB` | 414.2 MiB | 26.1 s |
| Optimised, `GOGC=100`, `GOMEMLIMIT=128MiB` | 361.6 MiB | 39.7 s |

At matched `GOGC=10` settings, the code changes halve peak RSS (50.1% lower) for a 9.6% increase in build time. At the original GC settings, source changes alone lower RSS by 15.7%. The lowest measured library peak is 361.6 MiB; `GOGC=10` is a better throughput/memory compromise at 370.9 MiB. A memory setting is part of each result, not a new library default.

The 128 MiB setting is a soft Go runtime target, not a 128 MiB RSS limit: retained caller input and live index data can require more. GC settings affect the entire process. A Sashimi host must allow for its other live data; these isolated-driver numbers are not a host-process budget. The in-memory API still scales with caller-held documents. For lower RAM, stream input through the existing spooled preparation API rather than retaining the corpus's extractions.

## Spooled CLI preparation

This measures the real `tsuri prepare --site ... --complete` process, including extraction, external sorting and writing the private preparation state. The public output is prepared, not published. Both baseline and comparison binaries use the same native build defaults (`CGO_ENABLED=1`); a separate `CGO_ENABLED=0` CLI build also prepares, publishes and searches the public example. Indexing introduces no Cgo or external indexing dependency.

| Source / process setting | Peak process RSS | Elapsed |
|---|---:|---:|
| Baseline, `GOGC=100`, `GOMEMLIMIT=800MiB` | 143.9 MiB | 62.33 s |
| Optimised, same settings | 142.0 MiB | 64.62 s |
| Baseline, `GOGC=100`, `GOMEMLIMIT=64MiB` | 94.7 MiB | 73.11 s |
| Optimised, same 64 MiB setting | 95.4 MiB | 74.28 s |
| Optimised, 32 MiB target | 95.0 MiB | 101.81 s |
| Optimised, `GOGC=10`, 800 MiB target | 95.8 MiB | 105.98 s |

The CLI was already spooled and much smaller than the in-memory driver. The source changes leave its peak essentially unchanged; the lower-memory runtime configuration supplies the saving. A 64 MiB soft target is the practical choice here: lowering it to 32 MiB saves less than 1 MiB and adds about 28 seconds. Aggressive `GOGC=10` also gives no CLI RSS benefit in this run.

For an isolated low-RAM CLI invocation:

```sh
GOMAXPROCS=2 GOMEMLIMIT=64MiB tsuri prepare --state STATE --out OUT --site SITE --complete
```

Temporary files used a capped 384 MiB tmpfs to avoid slow workspace disk synchronisation. Their memory is charged to the cgroup but excluded from process RSS. These elapsed times are not disk-storage benchmarks or physical power-loss acceptance. On a production filesystem, temporary storage and reclaimable page cache still need separate accounting. No run caused an OOM kill.

## WASM binary

| Build | Raw bytes | Gzip level-9 bytes |
|---|---:|---:|
| Baseline `d8a0f2d13cdd2283` | 1,478,763 | 616,102 |
| Size flags, JSON v2 compatibility implementation | 1,165,200 | 512,667 |
| Final `f7756c6ab1a82461`, pinned JSON v1 implementation | 947,481 | 417,731 |

The final core is 925.3 KiB raw / 407.9 KiB gzip: reductions of 35.9% and 32.2%. JavaScript glue adds 33,548 uncompressed bytes. Disabling the Go 1.27 JSON v2 experiment changes the implementation behind the existing `encoding/json` API. Compiler attribution showed JSON v2/jsontext among the largest code contributors. Additional Binaryen GUFA/merge passes saved only 320 gzip bytes and were rejected.

These are the lowest selected compiler settings tested within the current shared-Go architecture, not proof of a theoretical minimum. Representative browser latency, worker memory and the complete engine matrix remain unmeasured; size-oriented compilation can trade speed for bytes.

## Correctness and coverage

The baseline and final fixed-ID library builds produce the same manifest digest, `c77d24d7d385390d6fc926f96a2135ece5ee036387f932abe6c9f608ea67203b`, 3,107 public objects and 32,688,322 stored bytes. The manifest is 140,147 bytes. Client assets are omitted from this library comparison; the CLI's manifest necessarily changes when client asset hashes change.

All five complete-query signatures (IDs, scores, field-local locations and excerpts) match the previous layout run. Cold requests remain 13/13/14/5, with prefix 14; every warm repeat fetches zero objects. Independent codec/extraction goldens remain unchanged. Red/green tests record the extraction allocation reduction on 3,000 words: 1,198,916 to 280,576 bytes per operation. Regression coverage requires at most 320 KiB and checks owned display spans, discarded-input storage, packed flag round-trips, bounded dictionaries and exact grouped-versus-streamed term bytes.

Passed, one process at a time: `analysis`, `format`, `index`, `build`, `publish`, `cmd/tsuri`, `examples/embed`, `tests/querydriver`, `client`, `cmd/client-build`, `internal/browsercore` and `internal/evidence`. Native BDD features analysis/extraction/format/index/query pass in separate processes with structural fixture limits. Native and BDD vet, spec seed integrity and formatting/diff checks pass.

Focused Chromium 156 checks pass for `TestMultiEngineSearch`, `TestMultiEngineFieldSearch`, `TestMultiEngineReviewed` and `TestWorkerLifecycle`. They check native-backed scores/IDs, warm/concurrent queries, paging, filters/sorts, lazy data, missing/corrupt-object recovery, unknown/English/Portuguese vectors, Unicode spans/anchors, safe markup and worker lifecycle. Tests select one Chromium process through `TSURI_EXPERIMENT_ENGINES=chromium`; the tool's normal default remains Chromium, Firefox and WebKit. Firefox/WebKit, full release gates and representative R10k × roughly 2,000 source words are not claimed.

Commands and retained summaries are under `/work/notes/footprint/`, including RSS CSVs and `rss-comparison.svg`. Profiling was limited to analysis runs; raw profiles and disposable attribution binaries are removed after recording the findings.
