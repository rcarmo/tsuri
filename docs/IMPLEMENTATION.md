# Implementation plan

Tsuri's remaining work replaces the two-writer and remote-host stack with a single local writer, packs the public format (Major 3) to cut index size and cold-query byte transfer without adding requests, and switches the browser worker to parallel fetch stages over synchronous WebAssembly without JSPI.

| Baseline at `37e0b0e` (2,500 seed-1 pages, 19.94 MB HTML, ~833 words/page, 2 cores) | Result |
|---|---|
| Shipped layout and codec | Unified profile `Terms` (`key + U+0000 + field`), `Profile.Pages`, typed CBOR codec, 256 KiB gzip scratch, 64-slot word-analysis reuse |
| Build cost (`GOGC=100`, `GOMEMLIMIT=800MiB`) | In-memory 17.4 s, 21.05M allocations (2.67 GB), 621.4 MiB RSS; spooled initial CLI 143.9 MiB RSS |
| Client `core.wasm` (`4938144f2b480ca9`) | 828,206 raw / 355,655 gzip B; imports only `clock_time_get`, `args_sizes_get`, `args_get`, `random_get` |
| Cold query requests (single / common / two-word / phrase) | 13 / 13 / 14 / 5 (matches Pagefind 1.5.2 request counts; warm repeats make 0 requests) |
| Cold query transfer vs Pagefind 1.5.2 | `duckment` 262 kB vs 79 kB; `"duckment plaifonds"` 206 kB vs 77 kB; `the` 494 kB vs 210 kB |
| Public closure vs Pagefind 1.5.2 | 32.69 MB in 3,107 objects (140 KiB manifest) vs 14.72 MB in 2,686 files (21.9 KiB metadata) |
| Legacy 5,000-page CLI (`tsuri update`) | Full build 592 s / 1.32 GB RSS / 259 MB private state; 1-page incremental update exceeded 2 GiB |

Every phase follows spec → Gherkin → failing test → implementation → verification, using the lighter evidence rules from P0. Nothing is deployed or tagged without explicit approval.

## Targets and constraints

- Target 10,000 pages averaging about 2,000 source words (~20 million source words before analyser variants) as the production reference corpus (`R10k`), with `R1k` for profiling, `R5k` as an intermediate checkpoint and `R20k` reserved for later capped stress runs (`R65k` is withdrawn).
- Balance browser cold-query latency across dependent network round-trip (RTT) stages, HTTP request count and compressed bytes transferred. Keep single-word lookups to one `TermLeaf` fetch per queried profile while cutting the 2.0×–3.9× byte overfetch caused by cross-language manifests, 64 KiB `TermLeaf` targets with 4 MiB inline postings, duplicate per-posting fields and absolute-offset span tables.
- Build every generation deterministically through `tree.Build` over a private record cache, skipping HTML extraction, word analysis, fragment encoding and clean-leaf compression for unchanged pages. Write missing public digests once into a required `--index-dir` (`Options.IndexDir`), sync staged batches once per directory, and copy `--index-dir` to static hosting with an external two-pass sync.
- Run the shared Go query core as plain synchronous WebAssembly inside a Web Worker. `tinygo -target=wasip1 -buildmode=c-shared -scheduler=none -panic=trap` never imports `poll_oneoff` or suspends inside Go; removing `WebAssembly.Suspending` and `WebAssembly.promising` from `client/src/wasm_exec.js` and `client/src/worker.js` enables Chromium, Firefox and WebKit (desktop and mobile) without JSPI or cross-origin isolation.
- Hold `CGO_ENABLED=0`, `GOGC=100`, `GOMEMLIMIT=800MiB`, `GOMAXPROCS=2` and `GOFLAGS=-p=1` constant during allocation and latency comparisons; never alter a library caller's global GC settings. Run heavy suites and benchmarks sequentially inside isolated child cgroups (`memory.oom.group=0`) below the 2 GiB workspace limit.
- Keep module path `gitea.local/rcarmo/tsuri` for Sashimi vendoring.

## Codebase defects and owning phase

| Defect at `37e0b0e` | Phase |
|---|---|
| Zero `testing.Short()` guards; `make verify` runs heavy browser suites; `ValidateRelease` and 29 `tests/evidence/SC-*.json` files enforce per-file hashes and assertion witnesses | P0, P3 |
| Zero direct unit tests for `internal/dirlock`, `internal/publicfs` and `internal/stem/*` | P0 |
| `internal/refcorpus` still defines `R65k()` and averages 801 body words/page | P1 |
| `SPEC.md`, `index-layout.md` and `browser-runtime.md` still specify incremental windowed edits, remote ETag/uncertain swaps, R65k and JSPI | P2 |
| `cmd/tsuri` loads all site HTML into `[]build.Change` in RAM whenever `parent != nil` (`cmd/tsuri/layout_commands.go:113`) | P3 |
| Two writers (`tree.Build`, `tree.Edit`), `EditProfileTerms` unpacking 4 MiB leaves into maps, and `CheckPlan` (`transitions.go`, `public.go`) re-analysing and re-editing in RAM before `VerifyCandidate` | P3 |
| Four private CDC trees (`Docs`, `Keys`, `URLs`, `Intervals`), `IDs.Quarantine` inside the 4 MiB JSON pointer, `encoding/gob` occurrence sort, and public objects duplicated in `.tsuri/objects` | P3 |
| `state.Fetch` runs full `DecodeRecord` on every read; `state.writeObject` executes 3 `fsync`s/object; `publicfs.immutable` executes 2 `fsync`s + 1 `dirlock` + 1 read-back/object; `tree.Cuts` re-marshals and SHA-256 hashes keys per level; remote `Host`/`ETag`/`ErrUncertain`/6-state journal remain | P3 |
| Single cross-language manifest (`140 KiB` at 2.5k pages, ~560 KiB at 10k), unread `ValuesLeaf` (`RoleValues`), and separate `StatsLeaf` (`RoleStats`) ranking fetches | P4 |
| `Posting.WordCount` repeated in every posting of a page (rewriting every term leaf of that page on a 1-word edit), per-posting `Surfaces []string`, un-prefixed `Term.Key` / string `Term.Field`, duplicate `Low`/`High` routing keys, absolute `uint32` `Fragment.Spans`, and 64 KiB `TermLeaf` + 4 MiB `InlineLimit` cold byte overfetch | P4 |
| Unused `poll_oneoff` / JSPI wrapper in `wasm_exec.js` and `worker.js` (~12 async hops/step, blocks Firefox/WebKit) | P5 |
| Strictly serial 1-by-1 `Need` fetches in `QueryCursor`/`Reactor`/`worker.js`, serial queued `result.data()` fragment fetches, and serial `core.wasm`-before-manifest startup | P5 |
| Corpus-wide `map[uint32][]occurrence` and `words map[uint32]uint32` query allocations inside TinyGo WASM on frequent terms | P5 |
| No synchronous `search.Run`; score ties depend on ID allocation history; single-profile `Request` | P6 |
| Residual `fxamacker/cbor/v2` non-test imports (`build/changes.go`, `internal/documentrecord`), pre-P0 contributor docs, missing Sashimi sync/vendoring guide | P7 |

## Phases

### P0 — Gate hygiene and primitive coverage

Define four Make targets: `make check` (`gofmt`, `go vet`, `spec-check` and `go test -short` with `GOFLAGS=-p=1` and `GOMAXPROCS=2`, finishing in under 3 minutes on 2 cores), `make test-full` (property, fault-injection, fuzz-smoke and corpus suites with per-package timeouts inside child cgroups), `make check-browser` (multi-engine browser contracts and latency/transfer checks) and `make verify` (`test-full`, native BDD, reproducible client asset check and release checks).

Simplify `internal/evidence` and `cmd/release-check` to record revision, command, toolchain, result counts and scenario IDs. Delete `latest.Fixtures` per-file hash checks, the 29 hash-pinned `tests/evidence/SC-*.json` files, `tools/assertion-witness*` and `assertion-driver-test`.

Add direct unit suites for `internal/dirlock` (contention and stale-lock recovery), `internal/publicfs` (path allowlist, atomic replace, delete and directory sync hooks) and `internal/stem/*` (reviewed English and Portuguese Snowball vectors). Leave `-short` refactoring of `publish`, `state`, `build` and `tree` until P3 deletes the two-writer suites.

Exit: `make check` passes with no per-file hash dependencies; direct tests pass for `dirlock`, `publicfs` and `stem`.

### P1 — Representative 2,000-word `refcorpus` and `bench-build`

Extend `internal/refcorpus` and `cmd/refcorpus` with a ~2,000-word page-length profile preserving realistic length dispersion, Zipfian vocabulary frequencies, headings, anchors, metadata, filters, sorts and the 70/30 English/Portuguese mix. Provide deterministic `R1k`, `R5k` and `R10k` prefixes, retire `R65k` from benchmark profiles, and compare distributions against Sashimi pages when available.

Add `make bench-build` running sequentially in an isolated child cgroup (`memory.oom.group=0`, 1 GiB memory cap, swap disabled, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOMEMLIMIT=800MiB`). Measure full build, no-op, typo, 3-word insertion, 1-page add/remove and 10-page edits across `R1k`, `R5k` and `R10k`:

- wall/CPU time, allocation count/bytes and peak RSS;
- object counts, p50/p95/max compressed sizes and total bytes per role for public output and private state;
- complete cold-query traces (single rare term, common term, two-word conjunction, exact phrase, prefix and filtered sort), reporting dependent RTT stages, total HTTP requests, total compressed bytes transferred and warm-engine cache hits.

Capture CPU and allocation profiles. Record clean 1 GiB cgroup failures where the legacy `tree.Edit`/`CheckPlan` path exceeds memory rather than tuning obsolete code.

Exit: committed `R1k`/`R5k`/`R10k` baseline report with exact request, byte-transfer, storage and memory figures (or explicit cgroup-limit failure receipts on the legacy writer).

### P2 — Specification, trust boundary and R10k budgets

Add `docs/decisions/resource-budgets.md` setting `R5k` intermediate and `R10k` production targets for full build, 1-page update, no-op update, peak RSS, public bytes per source byte, private-to-public ratio (`≤ 25%`), cold query requests, cold query transferred bytes and cold RTT stages:

| Intermediate target (`R5k` × ~2,000 words, 2 cores, `GOGC=100`) | Ceiling |
|---|---|
| Full build + local publish | ≤ 30 s, ≤ 512 MiB peak RSS |
| One-page update + local publish | ≤ 5 s, ≤ 256 MiB peak RSS |
| No-op update | ≤ 1 s, 0 objects written, `head.json` untouched |

Add `docs/decisions/trust-boundary.md`: bytes read by `search`, `tsuri check` or external tools are untrusted and undergo full digest, gzip, envelope and schema validation; objects encoded in-process and digest-addressed cached records in private state are trusted without re-decoding or post-write read-back.

Update `docs/decisions/index-layout.md` for single-writer clean-leaf reuse, per-profile directories and role-tuned chunk bounds. Update `docs/decisions/browser-runtime.md` to replace JSPI suspension with plain synchronous WASI reactor calls in Web Workers. Amend `docs/SPEC.md` (§1, §3, §4, §6, §7, §8, §9, §10, §11) and rewrite the scenario map for P3–P7, deleting scenarios for `tree.Edit` equivalence, interval trees and remote ETag/uncertain head swaps.

Exit: `make spec-check` passes; decision records and `SPEC.md` match the P3–P7 architecture.

### P3 — Single local writer, streaming record cache and fast incremental updates

#### Streaming input and private record cache

- Stream site files and record batches one document at a time on every command, fixing `cmd/tsuri` loading all HTML into `[]build.Change` when `parent != nil`. Compute the search fingerprint on the fly and discard unchanged inputs immediately without retaining HTML or `Extraction`.
- Replace the private `Docs`, `Keys`, `URLs` and `Intervals` CDC trees plus change/plan spools with a compact private record cache (`sourceKey → docID, canonical URL, profile, fingerprint, fragment descriptor, pre-sorted compact per-field term/filter/sort contributions`).
- Store the `IDs` registry (`nextID` plus quarantined `(docID, releasedRevision)` pairs) in a compact private binary file outside `root.json`, pruning released entries once no retained generation references them.
- Short-circuit no-op inputs (zero effective document, config or client-asset changes) before rebuilding and leave `head.json` and `root.json` untouched.
- Extract, analyse, encode the fragment and write its `.cbor.gz` (if absent) only for added or modified documents. Unchanged pages perform zero HTML parsing, zero word/Snowball analysis, zero fragment encoding and zero per-document sorting.

#### Deterministic `tree.Build` with clean-leaf reuse

- Delete `tree.Edit`, `index/edit_terms.go`, `index/edit_filters.go`, `index/edit_sorts.go`, `publish/transitions.go`, `publish/public.go`, `publish/check.go` and incremental-equivalence suites.
- Replace reflection-based `encoding/gob` in `index.BuildTermsSorted` with a zero-reflection binary k-way merge over pre-sorted cached document runs, spilling bounded runs to scratch only when needed so peak memory stays bounded at ~20 million words.
- Hash each item key once in `tree.Cuts` without per-level CBOR re-marshalling or `sha256.New()` heap allocations.
- Track `dirtyKeys` (union of old and new keys of added, edited or removed documents). When `tree.Cuts` closes a leaf `[Low..High, Count]` that overlaps zero `dirtyKeys` and matches a parent `Entry` whose object exists in `--index-dir`, emit that `Entry` directly without assembling CBOR or running gzip. `tsuri check --deep` performs an uncached full rebuild and verifies identical manifest and object digests.
- Benchmark gzip level 6 (and pure-Go RFC 1952 encoders under `CGO_ENABLED=0`) against level 9 on dirty chunks and pick the measured speed/byte point.

#### Local `--index-dir` publication, batch `fsync` and $N$-generation GC

- Require `--index-dir` (CLI) and `Options.IndexDir` (Go) with no built-in default; emit relative URLs matching the client's prefix.
- Store public objects once in `--index-dir` (never duplicated in `.tsuri/objects`), materialising the full closure when `--index-dir` is empty and writing only missing digests otherwise without touching existing files or mtimes.
- Remove `DecodeRecord` from `state.Fetch` and remove post-write read-backs. Stage new files in a destination-local temp directory, `fsync` written files, link into `objects/` and `manifests/`, `fsync` each directory once per batch, and atomically rename `head.json` under `internal/dirlock` with a 3-state journal (`prepared → objects-written → head-replaced`). Remove `Host`, `ETag`, `ErrUncertain`, `guardedSwitch`, `head-swap-pending` and `head-visible-unverified`.
- Walk the last $N$ retained manifests (default `2`) during GC to delete unreferenced public objects, manifests and expired record-cache entries.
- Document and test the external two-pass sync contract: copy immutable `objects/`, `manifests/` and `client/` before `head.json`, delete unreferenced files only after the new `head.json` is live (`rsync --delete-after` two-pass recipe), and serve `head.json` with revalidation and hashed objects as immutable.
- Add `-short` fixtures and `TestMain` setup to the surviving `publish`, `state`, `tree`, `build`, `cmd/tsuri` and `tests/querydriver` suites so `make check` runs in under 3 minutes on 2 cores.

Exit: `R1k`/`R5k`/`R10k` full builds and 1-page updates meet P2 wall-time and memory budgets; 1-page update produces identical public digests to an uncached full rebuild; record line-count reductions across `build`, `state`, `tree`, `index` and `publish`; crash, GC and two-pass sync tests pass; `make check` finishes in `< 3 min`.

### P4 — Format Major 3: index packing and balanced cold-query transfer

- Replace the single cross-language manifest (`140 KiB` at 2.5k pages, ~560 KiB at 10k) with a compact top-level manifest / `head.json` profile map (~1–2 KiB) pointing to one content-addressed `ProfileIndex` per language profile (`en`, `pt`). Single-language queries stop downloading other languages' term directories and page tables while cold bootstrap stays 2 requests (`head.json` + active `ProfileIndex`).
- Delete `ValuesLeaf` (`RoleValues`, unread by queries and `data()`) and `StatsLeaf` (`RoleStats`). Co-locate per-profile document columns inside `ProfileIndex`: sorted `docID`s, fragment digests/sizes, dense `uint16`/varint field word-count columns (~10–15 KiB gzip at 10,000 pages) and a canonical-URL tie-break rank (`uint32` order). This removes 1–3 `StatsLeaf` requests per query and provides $O(1)$ BM25 length and URL tie-break lookups.
- Pack `TermLeaf` and `Posting`: hoist `Analyser` and `Profile` to `ProfileIndex`; replace `Term.Field string` with `uint8` field index; front-code sorted `Term.Key`s within each leaf; store one boundary key per contiguous level-1 routing entry; hoist `Surfaces []string` from `Posting` to `Term.Surfaces` (`0` = implicit `Term.Key`); and delete `Posting.WordCount` so field lengths come from `ProfileIndex` (shrinking millions of postings and stopping 1-word edits from dirtying unchanged term leaves of that page).
- Benchmark role-separated chunk bounds on `R10k`: test `TermLeaf` targets of 16–24 KiB decoded (~5–10 KiB gzip) with bounded `InlineLimit` (16–32 KiB decoded) against 64 KiB leaves, keeping overflow `PostingChunk` and `MemberChunk` targets at 64 KiB. With level-1 routing in `ProfileIndex`, exact-word lookups still read 1 `TermLeaf`, while Zipfian stopwords (`the`, `of`, `and`) spill into dedicated chunks instead of inflating neighbouring rare terms' leaves. Evaluate splitting overflow `Positions` from `(DocDelta, WeightSummary)` chunks for unquoted queries against reviewed vectors, adopting it only if `R10k` traces reduce cold bytes without adding RTT stages.
- Delta-encode `Fragment.Spans` as `(gapDelta, tokenLength)` varints instead of absolute `[Start uint32, End uint32]` pairs (~70–80% smaller span tables across all 10,000 fragments). Compare compact 1-page fragments against 2–4 page fragment bundles on scattered `R10k` query hits, keeping 1-page fragments unless bundling lowers requests without inflating cold transfer bytes.
- Bump `format.Major` to `3`, regenerate `format/record_codec_generated.go` and independent codec goldens, rebuild `client/dist`, and ratify public-index and private-state (`≤ 25%` of public) ceilings on `R10k`.

Exit: `R10k` public index bytes, cold-query transfer kB and 1-page edit bytes improve over P1 while cold request counts stay at or below the P1 baseline; private state ≤ 25% of public output; all independent Major 3 codec and fuzz checks pass.

### P5 — Low-latency query engine, parallel fetch stages and synchronous worker

- Remove unused `poll_oneoff`, `WebAssembly.Suspending` and `WebAssembly.promising` from `client/src/wasm_exec.js` and `client/src/worker.js`. Call `core.wasm` reactor exports synchronously inside the Web Worker and pack `(ptr, len)` buffer descriptors into single `uint64` returns, eliminating ~12 async microtask hops per step and shrinking `wasm_exec.js` from 9.8 KiB to ~1.5 KiB.
- Prefetch the default or requested `ProfileIndex` in `bootstrap.js` / `tsuri.js` in parallel with `core.wasm` and `WebAssembly.compileStreaming`, saving 1 cold RTT before the first query.
- Replace singular `Need` steps in `QueryCursor` and `Reactor` with deduplicated `Needs []Need` batches fetched concurrently in `worker.js` (bounded concurrency 6–8). Issue all clause/field `TermLeaf`, `FilterLeaf` and `SortLeaf` reads in 1 parallel RTT, any overflow `PostingChunk`/`MemberChunk` reads in at most 1 parallel RTT, and all requested `result.data()` fragment reads concurrently in 1 parallel RTT instead of queuing 10 serial requests through `drain`.
- Replace corpus-wide `map[uint32][]occurrence` (`search/matching.go`) and `words map[uint32]uint32` (`search/query.go`) with `docID`-ordered k-way merge scoring over matched posting slices, $O(1)$ `ProfileIndex` word-count lookups, one reused per-document scratch slice for same-slot stem/variant deduplication and phrase adjacency, direct bounded top-$K$ min-heap insertion (`keepCandidate`), and lazy `Locations` extraction only for the $K$ returned hits. Query scratch memory drops from $O(\text{corpus occurrences})$ to $O(K + \text{max tokens in one document})$.
- Benchmark native Worker `crypto.subtle.digest('SHA-256')` + `DecompressionStream('gzip')` feeding raw CBOR into WASM `DecodeRawRecord` (preserving full envelope, size and schema checks) against TinyGo WASM `sha256` + `compress/gzip` on `R10k` leaves; retain the faster verified path.
- Run `make check-browser` across headless Chromium, Firefox and WebKit without cross-origin isolation or JSPI flags, recording cold/warm p95 latency, RTT stages, cold requests, cold transferred kB and peak WASM linear memory on `R10k`.

Exit: cold complete-query execution runs in 2–3 parallel HTTP stages after bootstrap instead of 13–14 serial fetches; Chromium, Firefox and WebKit pass search, field, highlight and HTTP fault-recovery contracts without JSPI; `R10k` cold/warm latency and WASM memory meet P2 budgets.

### P6 — Synchronous `search.Run`, URL tie-breaking and multi-profile search

- Add `search.Run(ctx, fetch, request)` executing `Needs` batches with bounded concurrency for native Go callers and `cmd/tsuri search`.
- Break equal-score and equal-sort ties by canonical URL, then `docID`, using the preloaded URL tie-break rank in `ProfileIndex` (zero extra fetches or bytes); update reviewed ranking vectors.
- Add `Profiles []string` to `search.Request` (defaulting to `Profile` when one is set): fetch requested `ProfileIndex` objects in parallel, rank within each profile and merge results by normalised score against reviewed vectors, reporting cold request and byte costs.

Exit: ranking and multi-profile vectors pass in native Go and the browser worker; `cmd/tsuri search` and `examples/embed` use `search.Run`.

### P7 — Vendored integration readiness

- Keep `gitea.local/rcarmo/tsuri` for Sashimi vendoring; drop or test-isolate remaining `fxamacker/cbor/v2` imports once `build/changes.go` and `internal/documentrecord` use the typed/binary cache codec.
- Record the dependency and licence inventory (`NOTICE`, Snowball, TinyGo/Binaryen build-only provenance) and document Sashimi vendoring updates, `--index-dir` configuration and the two-pass `rsync --delete-after` deployment recipe.
- Trim `AGENTS.md` and `CONTRIBUTING.md` to the P0 workflow and add a short architecture guide for human maintainers.

Exit: `make verify` and `make check-browser` pass on a clean checkout; the example site indexes into `--index-dir`, passes two-pass sync verification and serves search results cleanly.

## Phase order

```text
P0 (gates & primitive tests)
 └─▶ P1 (2,000-word refcorpus & R1k/R5k/R10k baseline)
      └─▶ P2 (SPEC, trust boundary & R10k budgets)
           └─▶ P3 (single local writer, streaming record cache, clean-leaf reuse & --index-dir)
                └─▶ P4 (Format Major 3: ProfileIndex, compact postings/spans & role-tuned chunks)
                     └─▶ P5 (non-JSPI synchronous worker, parallel fetch stages & zero-map scorer)
                          └─▶ P6 (search.Run, zero-fetch URL ties & multi-profile merge)
                               └─▶ P7 (vendored integration & release verification)
```

## Follow-on phase: P9 — Browser bootstrap, pipelining and phrase latency

Measured head-to-head against Pagefind v1.5.2 across Chromium, Firefox and WebKit on loopback and simulated WAN (`25 ms` RTT, `20 Mbps`; see [docs/decisions/browser-performance-comparison.md](decisions/browser-performance-comparison.md)). P0–P8 are complete; P9 targets the remaining cold WAN waterfall and stopword-leading phrase gaps:

- `P9.1` Bootstrap wave collapse and Worker-side WASM compilation: inline `wasm_exec.js` into `worker.js`, declare verified client asset refs in `head.json` so `bootstrap.js` prefetches `tsuri.js`, `worker.js`, `core.wasm`, `Manifest` and the active `ProfileIndex` together in Wave 2 (`[1, 1, 5]` → `[1, 4]`), and move `core.wasm` SHA-256 + `WebAssembly.compile` off the main thread into the Worker.
- `P9.2` `core.wasm` size reduction (`367.3 KiB` → `≤ 220 KiB` gzip): replace reflection-based `encoding/json` in `internal/browsercore` with a reflection-free wire codec and replace oversized Unicode tables in the WASM build with compact generated UAX #29 word-break tables verified differentially against `uniseg`.
- `P9.3` Single-wave snippet retrieval and Worker concurrency `16`: resolve `PageLeaf` descriptors for the returned top-`K` page inside `QueryCursor` alongside `posJobs` so `ResultReference` includes verified `Fragment` descriptors and `dataBatch` fetches all 10 fragments in one parallel wave (`[7, 10]` → `[10]`), and raise `MAX_CONCURRENCY` in `client/src/worker.js` from `8` to `16`.
- `P9.4` Parallel `selection` batching and single-level `Terms` routing: run `FilterLeaf` / `SortLeaf` cursors concurrently with `activeMatchers` using deduplicated `Needs []Need` batches instead of serial `enqueueSingleNeed` steps (`filtered_sort` `15` waves → `2` waves), and keep `Terms.Level == 1` on `R10k` to drop the `KindNode` hop.
- `P9.5` Minimum-`DF` phrase evaluation: load `TermLeaf` metadata for all words of a phrase in one parallel wave, evaluate the lowest-`DF` word first to populate `phraseFilterIDs`, and route remaining phrase words with `routeSpan{IDs: phraseFilterIDs}` (`110 ms` → `< 5 ms` warm on stopword-leading phrases such as `"the peend"`).

Exit: cold WAN (`25 ms` RTT, `20 Mbps`) end-to-end `boot + search + 10 snippets` beats or matches Pagefind across all six query classes (`≤ 450 ms` on `R1k`), warm `exact_phrase` p50 `≤ 10 ms`, `dataBatch` executes in `1` HTTP wave, and `make verify` + `make check-browser` pass across Chromium, Firefox and WebKit.
