# Implementation plan

This plan replaces the M0–M10 rewrite plan. It keeps the published format ideas that work (content-defined chunked trees, content-addressed objects, live-only manifests and head-last publication) and removes the costs measured on 5 November 2026:

| Measurement (5,000 synthetic `refcorpus` pages, 2 cores) | Result |
|---|---|
| Full `tsuri update --complete` | 592 s, 1.32 GB peak memory |
| Public output | 94 MB, 14,357 objects, for 67 MB of source HTML |
| Private state | 259 MB |
| One-page incremental `prepare`/`publish` | Exceeded a 2 GiB memory limit and was killed |
| `go test ./...` | `publish` 26 min, `tests/querydriver` 8 min, `cmd/tsuri` 5 min, `tree` 3 min |

Every phase follows spec → Gherkin → failing tests → implementation → verification, as in [AGENTS.md](../AGENTS.md), with the lighter evidence rules from P1. Nothing is deployed without explicit approval.

## Scope changes

- **Production workload.** 10,000 pages averaging roughly 2,000 words: about 20 million source words before analyser variants. Use R10k with that page-length distribution as the reference corpus, a matching R1k for profiling, and R5k as an intermediate checkpoint. R20k remains a later stress run; R65k is withdrawn.
- **Client requests take priority.** Minimise complete-query requests, including displayed result data, accepting larger update deltas and some overfetch. The [controlled 64 KiB test](decisions/chunks-64k-measurements.md) reduced cold requests in all five samples: a common-word query with ten snippets fell from 36 to 22; a single-term query fell from 23 to 18. Use 64 KiB targets for all public tree roles/internal nodes as the leading candidate (16 KiB minimum, 256 KiB maximum), with 16 KiB targets as the comparison baseline. Ratify on the representative workload. These are pre-compression accounting sizes; inline-posting and embedded-root limits stay at 4 KiB.
- **Browser runtime deferred.** The TinyGo/WASI/JSPI client, its toolchain pins and browser budgets leave the release path. `client/dist` stays frozen and unpublished by default until a new browser decision record. Browser suites leave `make check` and `make verify`.
- **One writer (agreed).** Every generation is a full rebuild from cached document analyses. With stable IDs, unchanged codec and unchanged chunk parameters, history independence makes its objects identical to those an incremental edit would produce. Write only missing digests into the output directory so the external sync still transfers a delta.
- **Vendored distribution.** Sashimi will vendor Tsuri. Keep the existing module/import path; public module discovery and `go install` are outside this plan.

## Weak points and owning phase

| Weak point | Phase |
|---|---|
| Chunk-size/delta tradeoff measured at 1,000/2,500 pages; representative R10k × 2,000-word and actual-site measurements remain | P0, P2, P5 |
| Full build 10 min; incremental update over 2 GiB | P0, P3, P4 |
| Two writers (`tree.Build`, `tree.Edit`) and equivalence tests for them | P3 |
| Private `docs`, `keys`, `urls` and `intervals` trees, delta verification, plan spools | P3 |
| Repeated self-verification of in-process objects; per-object fsync | P4 |
| Private state larger than public output; public index larger than source | P5 |
| Publish protocol built for remote hosts with uncertain writes, but output is a local directory | P6 |
| No defined contract for the external sync that copies output to the web host | P6 |
| ID quarantine grows inside the 4 MiB JSON pointer | P3 |
| Tie order depends on ID allocation history | P7 |
| One language profile per query | P7 |
| Resumable cursor search shaped for the deferred browser | P7 |
| Slow, monolithic tests; no resource limits | P1 |
| Evidence pinned to per-file hashes; `TestRepositoryEvidence` failing | P1 |
| No direct tests for `internal/publicfs`, `internal/dirlock`, `internal/stem/*` | P1 |
| Process overhead for one maintainer; agent-oriented contributor docs | P1, P8 |
| Browser JSPI dependency and pinned TinyGo/Binaryen toolchain | Deferred |

## Phases

### P0 — Baseline under resource limits

- Add `make bench-build`: extend `cmd/refcorpus` with a page-length profile averaging roughly 2,000 words while retaining realistic length variation, vocabulary frequencies and language mix. Run matching R1k, R5k and R10k fixtures in stages; compare with actual Sashimi pages when available. Compare the request-minimising all-64 KiB candidate with the 16 KiB baseline; mixed configurations remain secondary. Include p95 compressed object sizes and complete-query fetch counts/bytes, alongside update bytes and file counts; total corpus size alone does not determine the best targets.
- Measure full build, no-op, typo, three-word insertion, page addition/removal and ten-page edits. Report wall/CPU time, peak RSS, objects and compressed bytes per role for public output and private state, plus complete-query requests/bytes. A page-count increase alone does not reproduce the agreed workload.
- Run benchmarks and tests sequentially with `GOMAXPROCS=2`, `GOMEMLIMIT`, `GOFLAGS=-p=1` and a hard memory limit in a separate child cgroup (`memory.oom.group=0`). The workspace's parent has `memory.oom.group=1`: reaching its limit kills every workspace process. `prlimit --as` can add a virtual-address cap but is not a resident-memory budget; allow for Go's virtual reservations.
- Capture CPU and allocation profiles for both operations and record the top costs.

Exit: a committed staged baseline report through R10k at roughly 2,000 words per page. Record a resource-limit failure explicitly if a stage cannot complete; do not raise limits or claim scale acceptance to bypass it. The one-page edit completes or fails cleanly within a 1 GiB limit.

### P1 — Tests, evidence and direct coverage

- **Tiers.**
  - `make check` runs unit tests in `-short` mode and must finish in under 3 minutes on 2 cores.
  - `make test-full` runs the property, fault-injection and corpus suites with a per-package timeout.
  - `make verify` runs `test-full`, BDD and release checks.
- **Short fixtures.** Each slow package (`publish`, `tests/querydriver`, `cmd/tsuri`, `tree`, `state`) gets a short-mode fixture set; long property runs move to `test-full`. Shared setup is built once per package with `TestMain`.
- **Evidence.** A run records revision, command, toolchain, result counts and scenario IDs. Remove per-file fixture hashes and witness/assertion tooling that only checks evidence files. Fix the `TestRepositoryEvidence` failure by deleting the stale evidence records.
- **Direct tests.** Add them for `internal/publicfs` (path allowlist, atomic replace, head compare-and-swap, delete), `internal/dirlock` (contention and stale locks) and `internal/stem/*` (reviewed Snowball vectors).

Exit: `make check` within budget; `make test-full` green under P0 limits; no evidence test depends on file hashes.

### P2 — Specification and decisions

- **Index layout.** Update [index layout](decisions/index-layout.md) for R10k × roughly 2,000 words, the agreed single writer and the request-minimising 64 KiB target candidate for public tree roles and internal nodes (16 KiB minimum, 256 KiB maximum). Retain 16 KiB as the comparison baseline and select final bounds from representative P0 measurements. Keep inline/root limits at 4 KiB. The [smaller-corpus measurements](decisions/chunk-size-measurements.md) remain comparative evidence; their 4/16/8 KiB alternative is not the selected starting configuration. Measure R10k and actual-site deltas/query costs, then recheck after P5. Changing bounds causes one-off rechunking.
- **Resource budgets.** Add a resource-budgets decision record. Set production latency, memory and output-size budgets from the representative R10k P0 measurements. The earlier R5k proposals below remain intermediate goals, not R10k promises:

  | Intermediate measure (R5k, 2 cores) | Proposed budget |
  |---|---|
  | Full build | ≤ 30 s, ≤ 512 MiB peak RSS |
  | One-page update, including publish to a local directory | ≤ 10 s, ≤ 512 MiB peak RSS |
  | No-op update | ≤ 5 s, zero objects written |
  | Public output | Report bytes per source byte; set the ceiling after P5 |

- **Trust boundary.** Add a decision record: bytes read from a host or from disk are untrusted and fully validated. Objects built in the same process are trusted after one encode.
- **SPEC.md.** Amend §1, §3, §4, §8 and §11 for the decisions above and for the browser deferral.
- **Scenario map.** Rewrite it for P3–P8. Delete scenarios for removed behaviour.

Exit: `make spec-check` passes; the decisions above are accepted.

### P3 — One writer

- **Record cache.** Replace the private `docs`, `keys` and `urls` trees with a private record cache: source key → document ID, URL, search fingerprint and a content-addressed analysis object. Sparse upserts and explicit removals stay supported. An unchanged fingerprint reuses the cached analysis without reparsing.
- **Rebuild.** Every generation runs `tree.Build` over all live cached analyses. Delete `tree.Edit`, its windowed re-chunking and the incremental equivalence tests. `check --deep` becomes a rebuild-and-compare of the record cache.
- **Publish.** Reuse the new manifest's object closure already present in the local output directory; write only missing digests without touching existing files or mtimes. Materialise the full closure at an empty destination. Detect no-op inputs before rebuilding and leave the head unchanged. Replace delta verification (`publish/transitions.go`) with a closure check against the manifest.
- **GC.** Compute reachability by walking the retained manifests. Delete the `intervals` tree.
- **ID registry.** Keep it as a compact private object: next ID plus released IDs with their release revision. Drop released source keys once no retained generation refers to them. Remove it from the JSON pointer.
- **Input path.** Delete change and plan spools where the record cache makes them redundant.

Exit: P0 benchmarks meet the P2 build budgets. Publishing after a one-page edit uploads the same objects as before this phase (compare object digests). `build`, `state` and `publish` shrink measurably; record line counts.

### P4 — Build performance

- Apply the P2 trust boundary: remove decode-after-encode and re-marshal comparisons (`sameEntry`, `sameRoot`) on in-process objects. Keep full validation in readers.
- Chunk boundaries: hash each key once per level; reuse buffers in `format.Encode` and gzip writers.
- Write objects to a staging directory and sync once per batch: files, then directory, then pointer. Keep the crash-safety tests.
- Stream cached analyses into term construction with bounded batches and merge buffers, spilling sorted runs to private scratch if necessary. A whole body field can cover about 20 million words, so retaining one field's terms is not a fixed memory bound. Keep full rebuild output deterministic.

Exit: representative R10k full builds and one-page updates meet the P2 production budgets. Record R5k intermediate results; run R20k only as a later resource-capped stress test.

### P5 — Request count and storage size

- **Result-data requests.** Larger chunks still leave one fragment request per displayed result. Compare co-located statistics/values and packed result-data objects. Include scattered result IDs, compressed overfetch and invalidation on edits; packing alone does not guarantee fewer requests. Preserve query-dependent excerpts, highlighting and phrase semantics. Prefer the lowest measured complete-query request count over the smallest byte delta.
- Private state stores records, the registry, the pointer and the journal. Public objects live in the output directory only, and the store refers to them by digest.
- Measure the public index by role with P0 tooling, then reduce the largest contributors:
  - repeated `analyser/profile/field` strings in each leaf (move them to the parent descriptor context);
  - per-posting surface strings (deduplicate per term);
  - repeated `Posting.WordCount` (also stored in statistics): even a tail append currently rewrites every term posting for that page. Keep the duplication unless statistics lookups can avoid additional client requests, for example through co-located/preloaded data;
  - positions in postings (evaluate a layout that limits edit amplification, preserving phrase matching, occurrence deduplication and scoring; accept only with reviewed vectors and measured query costs);
  - fragment span tables.
- Re-ratify chunk parameters if object counts change.

Exit: private state ≤ 25% of public output on representative R10k; public ceiling set in the budgets record; codec goldens updated with a new format major.

### P6 — Local publication and sync contract

Tsuri writes its output into a predefined path inside Sashimi's static output directory. A separate sync, outside Tsuri, copies that tree to the web host. Tsuri has no remote adapter.

- **Simplify publication.** The output directory is the only host. Head replacement is an atomic rename under `internal/dirlock`, so its outcome is never uncertain. Remove `ErrUncertain`, ETag preconditions and the `head-swap-pending` and `head-visible-unverified` journal states. Keep `prepared → objects-written → head-replaced`. Keep the `Host` interface only if a test fake still needs it.
- **Index directory parameter.** `--index-dir` (CLI) and `Options.IndexDir` (Go) set the index directory inside the site output, for example `public/_tsuri/`. It is required when publishing; Tsuri has no built-in default path. The client takes the matching URL prefix. All object and head URLs are relative to it.
- **Sync contract.** Document what the sync must do so readers never see a head whose objects are missing:
  1. copy new objects before `head.json`;
  2. delete unreferenced objects only after the new `head.json` is live;
  3. serve objects as immutable and `head.json` with revalidation.

  `rsync` with `--delete-after` and `head.json` excluded from the first pass meets the contract; document that recipe.
- **GC grace.** GC keeps objects from the last N generations (default 2), so a sync that ignores the deletion order still leaves a working index for clients that loaded the previous head.
- Tests: crash between object writes and head replacement; GC retention; a scripted two-pass sync to a second directory, with a reader checking every published head resolves.

Exit: publish and GC tests pass against the local directory; the sync recipe is documented and tested.

### P7 — Search API and ranking

- Add a synchronous native API, `search.Run(ctx, fetch, request)`, over the existing cursors. CLI and Go callers use it. The cursor API is frozen until the browser decision.
- Tie order: break equal scores and equal sort values by canonical URL, then document ID, so order does not depend on ID allocation history. Update ranking vectors and measure metadata reads: do not introduce a URL fetch per matched document; resolve tie keys through preloaded/co-located data or revise the proposal.
- Multi-language queries: add `Profiles []string` to the request. Rank within each profile and merge by normalised score, with reviewed vectors; one profile remains the default.

Exit: ranking and multi-profile vectors pass; CLI `search` uses `search.Run`.

### P8 — Vendored integration readiness

- Keep `gitea.local/rcarmo/tsuri` as the module path. Sashimi vendors an identifiable revision; no public module-path migration or `go install` release gate.
- Record the dependency/licence inventory and document the vendoring update procedure. Test the Go integration with a parameterised index directory.
- Trim [AGENTS.md](../AGENTS.md) and [CONTRIBUTING.md](../CONTRIBUTING.md) to the P1 workflow and write a short architecture guide for human contributors.

Exit: `make verify` passes at a tagged revision; a fresh checkout on a clean machine builds, indexes the example site and serves it.

### Deferred — Browser runtime

A new decision record reopens this work. It must cover JSPI availability in Firefox, WebKit and mobile browsers, a fallback or explicit exclusion, toolchain pins and budgets measured on representative R10k. Until then, `client/` receives no feature work and no release gate depends on it.

## Order

```text
P0 → P1 → P2 → P3 → P4 → P5 → P6, P7 (independent) → P8
```

P1 can start alongside P0. P6 and P7 depend on P3 only; P6 is small and can merge into P3. P5 changes the format major, so it lands before P8.

## Open decisions

- Posting-position split and any later tuning of the agreed 16 KiB starting targets (P2, P5).
- Public index size ceiling (P5).
- GC retention count (P6).
- Score normalisation for multi-profile queries (P7).
