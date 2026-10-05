# Implementation sequence

Status: the native Go library implements extraction, analysis, the public format, index build and query, incremental builds with private state and head-last publication, live-only deletion with retention and garbage collection, and filters and sorts ([docs/spec](spec/README.md): TSURI-002, 003, 005, 006, 007, 008, 009). Scenarios with red/green evidence are listed in `tests/evidence`. The CLI, directory scanning, browser client and bootstrap are implemented with scenario evidence. The [Pagefind architecture audit](decisions/pagefind-architecture-audit.md) is the current repair sequence; compact query metadata, hot-key blocks, searchable fields, bounded loading and incremental routing remain incomplete. Full release verification (TSURI-014) and the external consumer profile (TSURI-011) remain separate gates. The sizing and performance values in [SPEC.md](SPEC.md) remain proposals.

Shared [staged query loading](decisions/staged-query-loading.md) now covers records, prefix and exact routing, snapshots, result data, clause matching, filter predicates, facet traversal and complete Query/FilterValues operations. Focused native/race checks and 14 selected scenarios / 99 steps pass with client `397870b978d426d3`. The exported host API passes native/race checks and an external-fetch reactor proof covering Open, Query, FilterValues and Data. The synchronous bulk-buffer reactor has replaced asyncify in the source, but the scheduler-free TinyGo 10,000-page run trapped at 2.5 GiB. A separate stock-Go JSPI candidate now passes non-isolated 603-operation inline-driver probes in Chromium, Firefox and WebKit, and a non-isolated 10,000-page assembled-worker run in Chromium: 138 MiB peak WASM capacity, 2,123.30 ms cold-first-result p95, 833.80 ms warm p95 and 2,128,995 gzip client bytes. These diagnostics exceed all three proposed budgets. Production integration, suspendable-worker lifecycle tests, full parity and allocation/layout repairs are unfinished; see [runtime measurements](decisions/browser-runtime.md). The previously identified full-gate blockers are stale SC-001 provenance, undefined SC-002/SC-017 bindings and SC-016's proposed benchmark profile; the full gate has not been rerun for this candidate.

## First slice

1. Read the spec and use small synthetic fixtures.
2. Refine the first independently testable extraction/analysis requirement (`TSURI-002`, then `TSURI-003`/`004`). Add focused scenarios alongside the broad existing `SC-002`/`003`; preserve existing IDs.
3. Bind the scenarios to a real Go Gherkin runner such as Godog. Establish the active traceability/evidence schema separately from the planning seed. Keep external scenarios excluded from standalone acceptance.
4. Commit independently reviewed expected text, terms, weights and positions for a tiny fixture. Use the pinned Pagefind source to derive rules; label source-derived expectations distinctly from observed upstream outputs.
5. Run a meaningful behavioural assertion red, then implement the smallest pure-Go extraction/analysis slice. Run it green and record the exact revision, fixture hashes, environment and assertion results.
6. Extend to EN/PT Snowball provenance, Unicode/spans, codec goldens, a minimal full writer, browser query/loading and then incremental state. Keep the milestone gates in SPEC.md; a no-stemming one-shard smoke test does not complete the full writer milestone.

API/schema details must precede implementation. Test failure paths as part of each slice, not as an end-stage task. The release gate stays red until all required suites genuinely pass; scaffold/unit CI can be green independently.

## Fixtures and resource use

Use Pagefind v1.5.2 source at `bf17396721be637cc67c8ed7ead1dc7b8ac43d96` as an algorithm reference. Ratify Tsuri's own format and client against its invariants, independent fixtures and measurements.

Label source-derived expectations separately from measured Tsuri results. Browser tests exercise Tsuri's client; native/browser and full/incremental differential tests are required. Large-corpus tests and extra tooling must identify their resource needs and affected gate.

Use the Go version declared in `go.mod`. Pin browser tooling and record runtime versions. Keep fixtures small and bound retained reports and generated index snapshots.

## Current hot-term repair

The isolated sparse-ID postings partitioner and kind-9 exact-key wrapper codec have meaningful red/green regressions. The partitioner baseline crossed logical ID buckets; the wrapper baseline accepted zero DF. Native/race checks pass for `format`, `index`, `search`, `build` and `publish`. Executable SC-025/SC-026 bindings pass 2 scenarios / 21 steps. Optional browser benchmark/runtime diagnostics were skipped in that selected run; it is not browser acceptance.

Profiling exposed geometric `io.ReadAll` buffer growth in gzip decoding. The unchanged <=7 allocation test failed under race instrumentation (11 allocations). A tighter <=4 regression failed natively at 7, then passed after replacing growth with one bounded output buffer while preserving CRC/size/single-member checks. Three native and three race measurements each reported 2 allocations; the full format race suite passes. Wrapper decoding measures about 400 bytes / 9 allocations; latency samples do not establish browser improvements.

See `docs/decisions/hot-term-layout.md` and `.artifacts/hot-term/` for reviewed source identities, profiles and commands. Review passes for the wrapper/loading repair were performed locally. Delegate rejected the Opus model's disclosed alias; its stored report is not counted as approved independent certification. Future delegation is restricted to read-only Opus 5.5 audits; the primary agent writes code/tests.

Hot-document referencing-context validation now distinguishes lexical keys from canonical uint32 document ranges, requires one matching key/analyser/profile per block, and checks actual bounds and wrapper DF against live profile count. Its meaningful red exposed lexical/doc-role confusion. Successful block validation allocates zero objects after a separate 2-allocation red. Explicit wrapper cache accounting and pending/resident rejection tests pass. Fixture compile and initialisation failures were preserved separately and are not meaningful production red evidence.

The existing staged directory cursor now enumerates a hot-document tree: ordered sparse blocks, stable supply tokens, no-cache progress, excess/insufficient DF failure, depth-32 success/depth-33 failure before fetch, cancellation/stale-supply/late-digest cleanup. The unchanged baseline yielded the three blocks but never counted them and accepted wrong DF; green and full search native/race tests pass. Three small-fixture measurements report 6,456 bytes / 115 allocations per complete uncached enumeration, including engine/request setup and decoding five objects, not fixture compression. These isolated helpers are not a working chunked query path.

Exact, forward-prefix, inverse-prefix and phrase matching now consume hot blocks without flattening decoded postings. Exact-key memoisation keeps the wrapper identity only; repeated lookups and no-cache staged supplies preserve hits. Late corruption/DF failure returns no completed units. Full format/search/index/build/publish native and race suites passed before the cache-policy migration. Three small complete exact-operation samples reported 12,168 bytes / 183 allocations, including engine/request setup and seven decoded objects; this is not large-corpus/browser acceptance.

Column closure verification now follows wrappers and checks exact DF, live profile membership and word counts while including every directory/block in reachability. The previous verifier panicked by casting a wrapper to a leaf; the repaired complete/negative closure cases and full native search suite pass. Race/profile/browser execution for this newest verifier change is not established: workspace free space fell to 274 MiB. No cleanup is authorised.

Maintainer caches and new diagnostics use the portable `<base>/tsuri/worktrees/<stable-key>/` policy in `AGENTS.md`. Explicit override, CI runner/inherited/system, local/absent-workspace and snapshot precedence checks pass; scoped BDD TempDir and client-build compile checks pass. Historical `.artifacts/` source/provenance remain untouched; new logs reside in the resolved worktree root.

**Not integrated:** the directory codec permits wrappers but query context admits them only under proposed `tsuri-manifest-v3`; public manifest validation still rejects that schema and builders emit no wrappers. Before enabling emission, complete build-state/inventory and publication/export/GC validation. Then update one current manifest schema, checked aggregate count conversions, private layout identity, publication/export and retained-root GC. Do not preserve obsolete reader branches or infer complete integration from the codec tests. Current production client assets have not been rebuilt for these changes.

## Current source checkpoint (5 October 2026)

The shared hot-tree assembler passes handwritten sparse closure, descriptor, ownership, deterministic byte and unaffected subtree tests. Fixed numeric grouping now promotes unary hot-block groups; existing column layout keeps its previous grouping. A meaningful allocation regression failed at 1048 allocations before the fix. Repeated native measurements now report 349 allocations, about 39.9 KiB and 0.61–0.70 ms per assembly, compared with 1048 allocations, about 97.9 KiB and 4.25–4.75 ms before. The stable fixture ceiling is 400; this is not browser-performance acceptance.

Full native `index`, `format`, `search`, `build`, `publish` and `state` suites passed before unary pruning; `index`, `build`, `publish` and `search` passed after it. Post-pruning `index` and `search` race suites pass. SC-025/026 pass two scenarios and 21 steps, including the shared assembler's decoded closure. The wrapper-verifier deferred race check also passed after disk recovery.

Harness cleanup uses scoped reusable locked slots. Lightweight tests pass for normal/failing exits, TERM descendants, SIGKILL stale recovery, concurrent ownership, exclusive writers, path reuse, symlink rejection and report/cache preservation. Direct BDD re-entry and a deliberately failing client build leave no scratch slot. Portable override/CI/absent-workspace checks still pass. Raw assembler profiles and their disposable executables were removed after analysis; bounded logs and measurements remain locally.

Independent approval is still outstanding: Delegate model policy/executability rejected attempted reviewers, and a permitted reviewer timed out without a report. Two local source reviews preceded these tests; they do not substitute for independent approval. Production v3 emission, private build-state/publication/export/GC integration, current-source client rebuild, full acceptance, refreshed revision-linked evidence and 10k browser acceptance remain incomplete. Generated diagnostic client assets are not part of this source checkpoint; the committed distribution remains at its prior production identity and is stale relative to changed source. No release-readiness claim is made.

## Open decisions

- Concrete API/CLI signatures, command flags and machine-readable errors.
- Active traceability/evidence schema and BDD/browser drivers.
- Versioned format, occurrence semantics and compression/codec settings.
- Private transactional state backend; Cgo-free SQLite is a proposal, not a chosen dependency.
- Exact Snowball `.sbl` algorithm provenance and supported-language matrix.
- Browser runtime: build the WASM client with TinyGo (Rui, 4 October 2026), measured against the TSURI-012 budgets for SC-016; targets in the spec remain proposed until ratified.
- Verified tagged module retrieval from the forge, including TLS/discovery; no external `replace` paths.

External integration uses a standalone tagged release. Consumers own adapter tests and integration evidence.
