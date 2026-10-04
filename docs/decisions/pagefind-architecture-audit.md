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
