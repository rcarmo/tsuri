# Typed record codec

Status: implemented and verified against `6aaddfb` on the controlled corpus. The user requests further RAM and WASM reductions, without feature or validation cuts.

Use the fixed TSURI-005 record arrays to generate typed CBOR readers and writers from `format/types.go`. Keep one shared native/browser codec, the current wire format and all independent golden bytes. The general-purpose CBOR dependency remains an independent test oracle and may still serve private native-only structures; it must not be linked into the browser's record reader.

The reader preserves descriptor/length/digest/gzip/envelope failure precedence, the existing depth/array/string limits, integer-width overflow checks, payload shape, deterministic encoding, record/context validation and independently owned decoded storage. Canonicality follows shortest CBOR arguments and the fixed typed shapes; test it against the independent codec and malformed fixtures. Never turn untrusted lengths into allocations before validating the complete bounded wire item.

Check decoded leaf ranges/counts/aggregates directly, without rebuilding every row's encoded Item merely to check parent metadata. Compare routing metadata structurally, with nil and empty aggregates equivalent on the wire. Retain all count, overflow, role, sort-type, field-width and descriptor checks.

Acceptance: unchanged public digests, query signatures and 13/13/14/5 cold requests; goldens, differential/property/fuzz and HTTP fault checks pass. Measure the selected WASM and indexing RSS under capped sequential runs. Representative R10k and broad release/runtime acceptance remain separate.

## Allocation-first measurement

The user explicitly rejected further GC tuning. Both before/after indexing processes use Go 1.27.3, Linux/arm64, `CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOGC=100` and the same 800 MiB soft memory limit. No explicit collection or changed GC policy is part of the optimisation.

| Initial in-memory build, 2,500 seed-1 pages | Before | Typed codec and arenas |
|---|---:|---:|
| Total allocated bytes | 3,327,696,920 | 2,853,482,168 |
| Allocation count | 40,948,628 | 30,754,849 |
| Build time | 24.5 s | 22.0 s |
| Kernel peak RSS | 665.6 MiB | 644.6 MiB |

Allocation count falls 24.9%, allocated bytes 14.3% and elapsed build time 10.2%. Peak RSS falls only 3.2%; retained caller input and live build data still dominate. These are allocation reductions under unchanged GC settings, not a claim that RSS falls by the same proportion. The corpus contains 19,944,032 source bytes and is not representative R10k acceptance.

A checked 500-row terms leaf falls from 3,528 to 3 allocations. Cached object lookups remain zero-allocation. Typed schema preflight allocates zero strings/slices for every valid golden record. A malformed record claiming 50,000 term rows allocates about 160 KiB rather than materialising its claimed row array. Posting-size probes allocate zero times.

The encoder measures then fills one exact buffer. Compression and decompression retain at most 256 KiB of scratch per idle codec, with independent returned bytes/strings. Streaming singleton postings use 64-slot pages; only the first page is reused after its term is encoded. Active posting slices never share a mutable slot.

## Client size

The selected build `6611d317272fd82a` is 827,471 raw bytes / 355,339 gzip level-9 bytes (808.1 KiB / 347.0 KiB), compared with 947,481 / 417,731 bytes at `6aaddfb`. This is a further 12.7% raw and 14.9% gzip reduction. The browser dependency graph no longer includes `github.com/fxamacker/cbor/v2`; the dependency guard requires that exclusion. Go JSON compatibility settings and all Unicode/stemming/query features remain unchanged.

## Verification

All independent codec fixtures pass without regeneration. An untyped-array adapter and the generic codec independently reproduce every valid fixture's canonical bytes. A separate program built from `6aaddfb` and the final codec agree on all 12,092 valid/mutated CBOR frames: accept/reject result, error code and canonical output. Framing regressions explicitly preserve truncation/limit precedence over forbidden child types and deterministic length-overflow errors. Mutation fuzzing, schema regeneration, bounded scratch/ownership and singleton-page lifetime tests pass.

The final fixed-ID generation retains manifest digest `c77d24d7d385390d6fc926f96a2135ece5ee036387f932abe6c9f608ea67203b`, 3,107 public objects and 32,688,322 stored bytes. All five query signatures match; cold requests remain 13/13/14/5, prefix 14, with zero warm requests.

Passed sequentially: format, index, tree, search, analysis, build, publish, cmd/tsuri, examples/embed, tests/querydriver, internal/documentrecord, internal/browsercore and client; typed-wire fuzzing; native/BDD vet; spec seed integrity; generator/diff checks. Isolated Chromium native-backed Search, FieldSearch, Reviewed and WorkerLifecycle tests pass with missing/corrupt-object recovery. Firefox/WebKit, full release gates and representative R10k validation are not claimed.

Runs used isolated 1,100 MiB child cgroups with zero swap and `memory.oom.group=0`; no OOM kills occurred. A capped 384 MiB tmpfs held test scratch, while compiler caches remained on disk. Raw profiling captures and diagnostic binaries are removed after recording the findings; retained summaries and reproducible scripts are under `/work/notes/footprint2/`.
