# Pagefind architecture audit

Status: repairs in progress. Reference: Pagefind v1.5.2, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`. Baseline: Tsuri `b717b47`.

The failed 10,000-page browser run does not isolate the runtime. Tsuri loads document-value leaves for every text match, retains decoded objects without a bound, decodes through generic CBOR values and performs routed reads sequentially. Fix these architectural costs before deciding whether TinyGo is unsuitable. The earlier runtime recommendation is not an accepted decision.

## Keep the requirements, change the implementation

Pagefind provides a useful separation: compact query metadata, typed postings chunks, and display fragments fetched on demand. Tsuri must adopt that separation without copying a full-rebuild format or losing its incremental guarantees.

Retain stable sparse document IDs, persisted partition boundaries, live-only manifests, digest verification, conditional head-last publication and retained-generation GC. Do not adopt corpus-sized arrays indexed by the maximum ID. Keep explicit prefix syntax, independently specified phrase semantics and Tsuri's reviewed analysis fixtures. Neither project removes stopwords; Pagefind does not provide bounded cache eviction either.

## Findings and repair sequence

| Area | Baseline defect | Required repair and verification |
|---|---|---|
| Worker | Concurrent calls mutate one non-concurrent engine; Promise executors are not released | Serialise engine operations, recover queue after failure, release synchronous executors; test overlapping calls and failure recovery in a browser |
| Result safety | URLs are checked for presence, not safe schemes; anchors append to existing fragments | Validate published links at input and decode boundaries and defend rendering; replace/escape anchor fragments |
| GC | Execution trusts editable expired/deletion lists | Recompute the eligible generations and exact deletion set under the state lock; reject forged plans |
| Query metadata | Every match loads full document values before ranking/filtering | Separate compact ranking/result identity from display data; intersect sparse filter IDs first; measure requests and heap on common terms |
| Codec | Generic CBOR arrays and re-encoding allocate repeatedly | Direct typed decoding with canonical and structural checks; enforce writer/reader limits symmetrically; retain adversarial fixtures |
| Hot keys | One oversized term/filter cannot split across blocks | Persist disjoint ID ranges below an exact key; route all blocks for complete DF/counts; test local split/reuse |
| Searchable fields | Titles and metadata are stored but cannot retrieve pages | Field-local postings and lengths; define title precedence and boost; phrases cannot cross fields; test metadata-only results |
| Relevance | Alternate keys stand in for surface preference; excerpt windows count hits without weights | Preserve spelling similarity and weighted positions through scoring and excerpts; independent ranking/window vectors |
| Extraction | Marked roots can bypass excluded ancestors; mixed emoji highlights lose the match | Respect exclusions during root discovery; preserve occurrence-aware or whole-token emoji highlights |
| Core boundaries | Query imports HTML parsing and filesystem writer packages | Separate extraction and host adapters; move wire constants/key encoding to the format owner; assert dependency exclusions |
| Fetch/cache | Sequential reads, unbounded decoded cache, no core cancellation | Bounded parallel missing-object fetches, request deduplication, byte-accounted eviction and cancellation; failed work cannot poison later queries |
| Incremental state | JSON/gzip cloning and corpus scans; routing nodes repacked globally | Candidate overlays, maintained reverse memberships/statistics, persisted routing topology and path-copy updates; honest work counters |
| Empty vocabulary | Profiles with no body terms lose valid facets | Model profile existence independently of vocabulary; test filter-only termless documents |
| Compatibility | Strict positional arrays cannot accept new fields silently | Explicit public format and private-state version changes; old snapshots retain their matching client; reject unsupported versions |

## Evidence and outstanding decisions

The baseline passes 33 of 36 existing scenarios, which does not cover the defects above. Existing evidence remains historical, not evidence for the revised architecture. Add focused behavioural regressions before each repair and record new revision-linked results.

The 1,000-page browser run passed its checks; the 10,000-page run stalled after high latency and roughly 1.9 GB renderer memory. The native comparison also retained roughly 2 GB. These observations implicate shared loading/decoding as well as the browser runtime; they do not prove which change will meet performance requirements.

After the repairs: run native and browser relevance vectors, publication/GC fault cases, `make check`, the full BDD suite, and the same 10,000-page measurement. Keep proposed benchmark thresholds distinct from measured results. Release and production deployment still require approval.

## Current repair evidence — 5 October 2026

Prefix expansion consumes decoded leaves immediately instead of retaining all prefix-only terms. The matcher retains hit maps and document word counts; exact requested terms can still retain their leaves. Gzip decoding keeps one idle reader with detached input/header references, preserving CRC, size and single-member checks. These are cache/ownership limits, not process-memory bounds.

Native profiles of a 32-leaf, cache-disabled prefix fixture measured 1,691,284 → 124,456 allocated bytes per operation after reader reuse, and 1,617 → 1,389 allocations. Short-run time changed from 988,074 → 606,522 ns/op. Full format/search tests and concurrent decoder recovery under the race detector pass. The allocation ceiling itself fails under race instrumentation (11 vs 7 normal allocations); behavioural race tests are recorded separately. Sources: `.artifacts/prefix-gunzip-progress.md` and its linked profiles/logs.

Production client `d4b6ec453e25eb6d` (2,333,671-byte WASM) passed seven real-browser scenarios / 44 steps, plus three codec/index/filter scenarios / 29 steps. Full BDD reports 33 passed, one failed (SC-016 profile not agreed), and two undefined (SC-002 extraction-profile bindings and SC-017 release verification). `make check` fails stale SC-001 revision-linked client evidence. These gates are not complete.

A separate traced TinyGo build completed four 1,024-result queries. Search times were about 414, 86, 139 and 76 ms; post-engine-drop heap stayed at 17,627,360 bytes. The final retaining-edge trace exceeded its 2,048-edge cap and cannot support complete root analysis. Diagnostic GC/trace overhead excludes these timings from browser acceptance. Source: `.artifacts/runtime-current-query.json`.

### Browser boundary and global roots

Bounded no-op traces show read-only-data slots participating in first marking of stack-sized allocations under TinyGo's conservative global scan, despite precise heap layouts. A persistent diagnostic operation runner removed 16 stack-sized allocations over 16 no-op operations, but callback resume tasks still allocated. It is not enabled for production dispatch. Initial static bytes explain several pointer-like values; exact dynamic root values and exclusive retention are not proved. Sources: `.artifacts/runtime-counter/retaining-edge-findings.md`, `.artifacts/serial-runner/results.md`.

The recommended application design is a shared explicit plan/fetch/resume state machine, aligned with Pagefind's synchronous core and asynchronous host. Native blocking APIs drive the same state machine. The browser fetches missing dependency frontiers and calls synchronous WASM exports without retaining suspended Go query stacks. Do not restart the full query on each missing object: bounded eviction can repeat work or prevent progress. This design is proposed, not implemented.

A safe global-root repair also needs compiler/interpreter layout provenance and late root-descriptor emission, including pointer-bearing read-only objects and unknown/separately linked inputs. The matching compiler revision is `bdc4a21af007d8f059b5cefe5644b7ee7bda5b2d`. Excluding all read-only data is unsafe. No production toolchain patch has been made.

Hot-key ID blocks, searchable fields, stable incremental routing and cancellable bounded loading still require implementation and verification.

## Staged matcher and filter checkpoint — 5 October 2026

Shared continuations now cover record loading, prefix and exact routing, snapshot metadata, result data, clause matching and filter membership/predicates. Native drivers use the same matching and predicate state machines. Exact/inverse terms remain memoised; forward-prefix terms are consumed leaf by leaf. Filter predicates retain offsets and short-circuit fetch order. Sparse IDs, exact counts and separate result-data refresh/commit phases are unchanged.

Two audits before execution caught matcher helper/error/visitor defects and request-free native filter regressions. Reviewed tests reproduced ten matcher defect cases and five filter assertions in each of two engine states, then passed after repair and two re-audits. The unchanged matcher allocation ceiling, wider native/race suites and 14 selected scenarios / 99 steps pass. Client `69a92675f53e123a` contains 2,386,300 WASM bytes built with TinyGo 0.42.0 and asyncify. CPU/allocation profiles include fixture construction; browser performance acceptance needs a new measured run.

The full BDD run has 33 passing scenarios, one failed scenario (SC-016's proposed benchmark profile) and two undefined scenarios (SC-002/SC-017). `make check` rejects stale SC-001 provenance. Work is uncommitted on `1c4dbd1`; candidate hashes, audits, red/green logs and profiles are recorded in `.artifacts/matcher-filter-verification.md`. Complete facet/query staging, the external host-supply ABI, memory remeasurement, hot-term blocks, searchable fields and revision-linked release evidence remain unfinished. The isolated scheduler-free bundled-fixture proof is recorded in the [staged-loading decision](staged-query-loading.md).

## Facet and complete-query checkpoint — 5 October 2026

Membership traversal retains active directory frames and one leaf; facet counting streams sparse deltas and keeps partial counts private. Query and FilterValues now use one explicit refresh/begin/match/filter/value/sort/facet/commit coordinator. Both native APIs drive the same continuation. Query and result-data work share owner identity and borrower-aware cleanup. The removed blocking orchestration is not retained as a second query implementation.

After two source audits per candidate, eight facet close/re-entry cases and eleven query child-close/cancellation-path cases failed meaningfully and passed after fixes and two re-audits. Query child state is checked after context callbacks before cache admission; host cancellation names the active index root. Native baseline, wider native/race checks and 14 selected scenarios / 99 steps pass. Client `397870b978d426d3` is 2,430,591 WASM bytes, TinyGo 0.42.0, still asyncify. Profiles include fixtures and establish no browser resource bound.

Full BDD remains 33 passed, one failed (SC-016 proposed benchmark profile), two undefined (SC-002/SC-017); `make check` rejects stale provenance. Candidate hashes and evidence are in `.artifacts/facet-query-verification.md`, on dirty HEAD `1c4dbd1`. Next is an external host API and scheduler-free reactor using these continuations, followed by real browser memory/latency measurement. Hot blocks, searchable fields, incremental CPU work and clean revision-linked evidence also remain unfinished.

## Earlier profiling checkpoint — dirty source, goal incomplete

HEAD is still `1c4dbd1e6860e96c7c90ddd220e02ce3622ed584`; source changes are uncommitted. This checkpoint records existing evidence only; no code changes, tests, builds or commit were made.

- Pooled postings decoding, 1,024-document native fixture: 3,105 → 35 allocs/op and 226,062 → 217,818 B/op, but 391,245 → 495,413 ns/op. Allocation count improved; this measurement regressed in elapsed time. Sources: `.artifacts/profiles/postings-{before,after}/profile.log` and their `provenance.txt` files.
- The 32-bit Surface-index boundary regression rejects invalid dictionary indices without signed wraparound: `0x80000000` and `0xffffffff` failed before repair in `.artifacts/surface-386-red.log`; `.artifacts/profiles/postings-after/386-green.log` records the passing bounds/postings selection. This is native 386 evidence, not a current WASM run.
- Recorded native code checks pass for format, index, search, build and publish (`.artifacts/profiles/postings-after/native.log`). The earlier full `make check` failed `TestRepositoryEvidence` on stale SC-001 client provenance (`.artifacts/check-exact-lifecycle.log`); focused passes do not establish full acceptance.
- The 1,024-page diagnostic drop run holds 388,985 bytes (~0.389 MB) in the decoded cache. After 16 calls, `HeapAlloc` is 30,409,168 bytes after query GC; dropping the engine/cache and collecting twice leaves 30,409,360 bytes (~30.4 MB), with cache absent. Cache removal did not materially reduce that heap. Sources: `.artifacts/runtime-1024-drop.{json,log}` (diagnostic build `3d7e9a6961ba2e9c`).
- Count-only diagnostics still retain 17,695,968 bytes (~17.7 MB) after 16 calls and query GC; engine drop plus two collections leaves 17,696,592 bytes. Source: `.artifacts/runtime-1024-count.{json,log}` (build `272f752749aa6c3a`). These arms precede pooled decoding; they do not measure its browser effect.
- Host reference IDs stabilise in the observed windows: drop-arm query-GC IDs 21 with 59 value slots; count-only IDs 18 with 59 slots. Neither an unbounded leak nor a long-run memory bound is proved by these finite runs.
- Historical real-browser selection passed 7 scenarios / 44 steps (`.artifacts/browser-exact-lifecycle.log`). Historical synthetic 10k evidence records cold-first-result p95 3,986.8749997615814 ms, warm p95 18,860.340000152588 ms, gzip client 853,763 bytes and peak WASM linear memory 2,684,354,560 bytes, excluding JS heap (`.artifacts/runtime-10k-report.json`; run 939.24 s in `.artifacts/runtime-10k.log`). Proposed budgets were unratified; execution PASS was not performance acceptance.
- Latest dist client `af5c574a9b8ee4a5` is obsolete after the diagnostic no-op and pooled-decoder source changes. Rebuild later, then rerun browser and provenance-linked acceptance checks. Older browser/10k logs do not validate current dirty source.

Hot-term splitting, title/searchable-metadata retrieval and core cancellation/deadlines remain incomplete. Resolve runtime retention/latency, refresh evidence and agree budgets before architecture or runtime acceptance. The full goal is not done.
