# Word-analysis allocations

Status: implemented and verified against `f1732c5`. Keep GC settings unchanged and minimise allocations, as requested by the user.

Profiles of the controlled indexing run identify normalisation, temporary compound/grapheme analysis and per-word stemming among the remaining allocation sources. ASCII folding is an identity operation; it should not allocate decomposed/recomposed strings. Plain lower-case ASCII words cannot contain compound boundaries or emoji, so avoid those temporary scans while preserving their normal word analysis.

Within one document, reuse prior analysis for identical raw text and weight through a fixed-size direct-mapped table. Refer to the document's existing output terms rather than allocating cached term lists. Each reused occurrence still owns its position/origin in the output array; weights, kinds, surfaces and variant flags retain their original semantics. No global, cross-document or unbounded cache. Unique vocabularies and hash collisions must not change results.

Require unchanged independent vectors, Snowball conformance, exact public index digest and query signatures/request counts. Measure allocation bytes/count and time/RSS at fixed GC settings. Rebuild and verify affected browser assets. Representative R10k and broad release/runtime acceptance remain separate.

## Measured result

Both runs use the same 2,500-page seed-1 corpus (19,944,032 source bytes), Go 1.27.3 Linux/arm64, `CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOGC=100` and the same 800 MiB soft memory target. No GC setting or explicit collection changed.

| Initial in-memory build | Before | After |
|---|---:|---:|
| Total allocated bytes | 2,852,991,584 | 2,672,338,360 |
| Allocation count | 30,754,810 | 21,049,322 |
| Extraction + indexing | 20.6 s | 17.4 s |
| Kernel peak RSS | 646.9 MiB | 621.4 MiB |

Allocation count falls 31.6%, allocated bytes 6.3%, elapsed time 15.5% and peak RSS 3.9%. RSS remains dominated by live caller/build data; allocation-count savings are not equivalent to an RSS reduction.

The 3,000-token repeated-word fixture falls from 629,763 bytes / 18,001 allocations to 246,049 bytes / 10 allocations. The output term array accounts for most remaining bytes. Unique words still take the normal analysis path; collisions merely replace a table entry and cause recomputation. Public `Profile` values remain stateless and safe for concurrent callers. The table exists only on the document call's stack and refers to indices in its existing output, not copied cached term lists. Origin and position are set for every occurrence; raw text and weight are both checked before reuse.

The client grows slightly: 827,471 to 828,206 raw bytes, 355,339 to 355,655 gzip level-9 bytes. The 316-byte gzip increase is retained for the measured indexing allocation/time gain. Build ID: `4938144f2b480ca9`. No smaller-WASM claim is made for this change.

## Correctness and coverage

The fixed-ID library build retains manifest digest `c77d24d7d385390d6fc926f96a2135ece5ee036387f932abe6c9f608ea67203b`, 3,107 public objects and 32,688,322 stored bytes. All five complete-query signatures match. Cold requests remain 13/13/14/5, prefix 14, with zero warm requests. Independent language/extraction vectors and Snowball conformance pass without regeneration.

Regression tests compare document reuse with independent per-word calls, including Portuguese variants, compound/emoji words, differing weights/origins, zero-term words, output growth and deliberate cache collisions. The new reuse fuzz check passed 12,921 executions in its bounded run; the existing plain-text fuzz check passed 57,314. Tests preserve independent result ownership and exact occurrence order.

Passed sequentially: analysis, index, search, build, publish, cmd/tsuri, examples/embed, internal/browsercore and client; native vet and spec seed integrity; both fuzz checks; isolated Chromium native-backed Search, FieldSearch and Reviewed Unicode/analysis/HTTP fault contracts. No OOM kills occurred. Tests used child cgroups capped at 1,100 MiB, no swap and `memory.oom.group=0`; test scratch used capped 384 MiB tmpfs with compiler caches on disk. Full release, Firefox/WebKit and representative R10k acceptance are not claimed.

Receipts and reproducible instrumentation are under `/work/notes/footprint3/`. Raw profiles and disposable attribution binaries are removed after recording the findings; no ordinary test flow requires profiling.
