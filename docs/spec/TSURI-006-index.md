# TSURI-006 index generation, loading and ranking

This document refines [SPEC.md §4, §6 and §7](../SPEC.md) for a complete (non-incremental) build, the manifest and head, segmented loading by a native reader, and the first ranking profile. Incremental builds, private state, filters, sorts, prefixes, phrases, excerpts, the browser client and publication are specified separately.

Package `index` writes a generation. Package `search` reads one through a `Fetcher`.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-006.1 | `index.Build` takes documents with caller-assigned `uint32` IDs, canonical URLs, titles and extractions. IDs and URLs must be unique and URLs non-empty. A build with no documents fails. | Tsuri |
| TSURI-006.2 | Each document is analysed with `analysis.AnalyseDocument`. Postings are built per analysis profile with `index.Postings`. Every live profile has a language root, including termless profiles; its postings descriptor is zero when no terms exist, while filter-only queries and facets remain available. | Tsuri |
| TSURI-006.3 | A generation is a set of files under one root: `head.json`, `manifests/<sha256>.json`, `objects/<sha256>.cbor.gz` and `fragments/<sha256>.cbor.gz` (TSURI-005). Building the same documents with the same options gives identical bytes. | Tsuri |
| TSURI-006.4 | Postings terms are cut into leaves in key order. A leaf takes terms while its encoded payload stays within `LeafBytes` (default 128 KiB); a single larger term forms its own leaf. Query values and fragment references use fixed logical buckets `docID / DocsPerLeaf` (default 256), separately by profile; sort values also partition by field. Sparse gaps allocate no rows. Each document has one fragment. | Tsuri, proposal |
| TSURI-006.5 | A directory lists at most `Fanout` entries (default 256). Postings directory ranges are the first and last key of each leaf; document-value ranges are the first and last ID written as ten decimal digits. When there are more children than `Fanout`, directories are grouped into a parent level until one root remains. | Tsuri, proposal |
| TSURI-006.6 | The manifest is the JSON object below, written compactly with a final newline. It contains no digest of itself and no build time or path. | Tsuri |
| TSURI-006.7 | `head.json` is `{"schema":"tsuri-head-v1","format_major":1,"manifest":{"path","digest","size"}}`. The manifest path is `manifests/<digest>.json`. The client entry is added with the browser client (SC-022). | Tsuri |
| TSURI-006.8 | `Output.Write` writes objects, fragments and the manifest that differ from the files present, then `head.json` last through a uniquely named temporary file and rename. When `head.json` already holds the same bytes, it is not written at all. `Output.Write` is a local, single-writer exporter: it has no parent precondition, journal or receipt, and is not a publication implementation (TSURI-007). | Tsuri |
| TSURI-006.9 | A `Fetcher` receives a byte limit with each request and must fail with `size_limit` rather than return or read more than one byte beyond it: 4 KiB for the head, 1 MiB for the manifest and the descriptor's stored size for objects. `search.Open` verifies the manifest's size and SHA-256 against the head, rejects unknown fields and unsupported schema or format versions, and requires the manifest's analyser and ranking versions to equal its own (`incompatible_analyser`, `incompatible_ranking`). | Tsuri |
| TSURI-006.10 | A query loads only the routed postings, statistics and filter objects it needs. Compact text results do not load query-value, fragment-reference or fragment records. Explicit sorting loads only the requested sort field. A result's data request loads its query-value and reference paths and fragment. See [compact query results](../decisions/compact-query-results.md). | Tsuri |
| TSURI-006.11 | Each object is decoded with `format.DecodeRecord` and then checked in the context that referenced it (TSURI-006.13). Objects first loaded by a request are cached, under their full descriptor (kind, digest, stored and decoded size), only when the whole request succeeds; after any failure they are discarded and fetched again by a later request. A reference whose descriptor differs from a cached object with the same digest fails with `descriptor` and is never served from the cache. Cached objects are checked again in each new context. Resident and pending objects share a byte-accounted LRU bound: 32 MiB by default, configurable with `Options.CacheBytes` (zero selects default; negative disables caching). Oversized records remain uncached. Evicted records are fetched and verified again. The bound covers retained cache ownership, not query-held references or verifier working maps. | Tsuri |
| TSURI-006.12 | Any fetch, decoding or consistency failure ends the request with a `search.Error` naming the path and code, and no results or fragment. A missing directory range, key or language is not a failure: it matches nothing. | Tsuri |
| TSURI-006.13 | Each object is checked in context when loaded. A directory in the postings tree holds only directories and postings leaves, and one in the document tree only directories and document-value leaves. A child directory's first `low` and last `high` equal its parent entry's range. A postings leaf's first and last keys equal its entry's range, and it names the manifest's analyser and its language root's profile. A document-value leaf's first and last IDs, written as ten digits, equal its entry's range; document-tree ranges must be ten decimal digits. A fragment's document and URL equal its document values. A document value's profile and word count must equal those in the postings that matched it. Failures are `inconsistent`, `incompatible_analyser` or `descriptor`. A filter leaf's first and last filter keys equal its entry's range. | Tsuri |
| TSURI-006.15 | Prefix expansion consumes each validated postings leaf before visiting the next leaf. It retains accumulated hits and cross-term document word counts, but no collection of decoded prefix-only terms outside the byte-bounded cache. Exact-key lookups may retain their requested terms for the current query. Cache eviction or disabled caching must not change complete results, scores, positions or late-object error handling. This bounds prefix-decoder ownership, not the complete hit/result set. | Tsuri |
| TSURI-006.14 | `search.Verify` loads the whole generation with the checks of TSURI-006.13, and also requires each language root's document count and total words to equal its document values, every postings word count to equal the document's value, and every postings document to have values in that profile. A filter tree holds only directories and filter leaves; each membership's documents have values in that profile, and the fragment of each document lists exactly the filter values whose memberships hold it. Every document's sort fields have the manifest's types, and every manifest sort field is used by a document. | Tsuri |

### Staged loading (TSURI-006.16)

The shared record loader validates cache hits and supplied bytes under the same referencing context. A request records full descriptors by digest independently of decoded-cache retention; a conflicting descriptor fails with `descriptor` after eviction or with caching disabled. Request completion clears that history even while old cursor/supply handles remain reachable. Replacing a request rolls back its pending objects while preserving accepted resident objects. Interleaved valid supplies for one digest validate each response and referencing context, but retain only one cache node. Supply tokens do not repeat across requests on one engine, including after cache reset.

A prefix directory cursor preserves its ordered frames and offsets across missing-object supply, even with no cache retention. Repeated advance while waiting returns the same need. Wrong, duplicate or stale responses, an ended/replaced request, and cancellation terminate the cursor without committing pending objects. Only the outer successful operation commits its pending cache.

The exact-route cursor preserves inclusive range selection, gap misses and the attempted descriptor on failure. Root depth is zero; directory depth 32 and its selected leaf are valid, while a selected directory at depth 33 fails before loading. Once a directory selects its child, the cursor retains only copied routing metadata, not the ancestor record. The containing leaf is yielded once; row lookup remains the caller's responsibility. Exact and prefix cursors share the engine's supply-token sequence and outer transaction. A required zero root is not a successful miss; existing optional-root guards remain at their callers. Characterisation of the old route is a passing refactor baseline, not defect-red evidence. See [staged query loading](../decisions/staged-query-loading.md) for the proposed complete browser boundary; the implemented slices stage record, prefix and exact-route traversal.

### Hot-block context validation (TSURI-006.21)

The lexical postings tree and a hot key's document-block tree are distinct roles. The latter carries an exact nonempty retrieval key and language profile. Its directories contain only directories and ordinary postings leaves; endpoints are canonical ten-digit uint32 IDs, including zero and `MaxUint32`, never `9999999999`. A block contains exactly one matching key/analyser/profile, and actual first/last absolute IDs equal the parent entry bounds. Cached records undergo the same referencing-context checks. A wrapper can be locally checked only in the lexical role: its key equals both entry bounds, its analyser/profile match, and its positive DF does not exceed the profile live count. Full exact DF and live membership need closure traversal; this context slice does not enable wrapper emission or lexical directory admission.

**A-SC026-018:** handwritten contextual records exercise successful sparse blocks and failures for lexical/doc-role confusion, wrong key/profile/analyser, multiple terms, invalid numeric endpoints, false actual bounds and wrapper DF exceeding live count. Test record validation separately from its referencing context; do not treat a valid digest as a valid reference.

### Hot-block staged enumeration (TSURI-006.22)

Reuse the staged directory cursor to enumerate all leaves under the wrapper's document-range directory, without lexical prefix filtering. Root directory depth is zero; depths through 32 are valid, depth 33 fails before fetching. The cursor yields each context-validated block once, maintains aggregate document count in u64, rejects excess DF immediately and rejects insufficient DF at completion. It may yield blocks internally before final validation; only the owning query may commit or return successful results after complete closure. Retain only active directory frames and current supplied record; no collection of decoded blocks. Wrong/stale supplies, cancellation, request replacement and late invalid descendants clear cursor-owned references without committing the outer cache transaction. **A-SC026-019** covers ordered sparse-ID needs/leaves, disabled caching, stable needs, late DF failure and supply/cancellation cleanup. This is enumeration, not pruning or full live-membership validation.

### Chunked clause matching (TSURI-006.23)

Exact, forward-prefix, inverse-prefix and phrase matching consume complete hot-document blocks through the same staged loader. Keep logical-key identity until every block is consumed; deduplicate logical terms only after completion. Do not flatten all blocks into a retained `TermPostings`; exact lookups may remember a wrapper descriptor, but not its decoded blocks outside the bounded cache. Preserve complete hit positions/weights and per-document word-count agreement; ranking DF remains the union of matched document IDs, not a sum of block DFs. A late corrupt block or DF mismatch fails the whole operation and leaves no successful query output or newly committed cache records.

**A-SC026-020:** use handwritten two-block sparse postings to verify exact, both prefix directions and phrases, including local surfaces, repeated logical-key lookup, disabled caching, stable needs, stale supplies, cancellation, late corruption and wrong DF. Wrappers are admitted into lexical trees only for `tsuri-manifest-v3`; v1/v2 trees reject kind 9 in context even though the isolated directory codec can describe it. Public v3 acceptance requires complete private logical/inventory validation and schema-matched state.

### Hot-wrapper closure verification (TSURI-006.24)

Whole-generation column verification follows each lexical wrapper into its document-range directory, independently validates every referencing context even on cache hits, sums document counts in u64 and requires equality to the wrapper DF. Every posting document belongs to that live profile's query values and its word count matches. Reachability includes wrapper, every inner directory and each block; any late error returns no successful path inventory and rolls back newly loaded records. **A-SC026-021** covers an independently constructed complete closure, wrong DF, foreign document, word-count mismatch and missing/corrupt late block. Public schema acceptance and publication/build-state validation additionally bind the complete logical and sized closure as defined by TSURI-007.

### Shared hot-tree assembly (TSURI-006.25)

A selected hot logical key is assembled by one shared index component: complete document blocks, document-range directories and the kind-9 wrapper. The component returns the root descriptor and complete encoded closure, or no output on failure. Group directory children by numeric document-ID prefixes in the configured fanout, never occupied ordinal; only occupied groups exist. Unary numeric groups may promote their single child rather than encode a chain; the wrapper's block root remains a directory. Each parent range equals its actual first/last descendant IDs. Wrapper DF is checked in u64 before conversion to u32. Callers choose whether a key is hot and separately enable the current manifest schema; the assembler does not publish a head. **A-SC026-022** compares complete independently decoded closure, deterministic bytes, sparse-ID bounds and unrelated-bucket object reuse after an insertion. Full and incremental builders must share this component rather than independently approximate its format.

### Public hot-tree integration (TSURI-006.26)

`A-SC026-025` requires new full and incremental generations to emit `tsuri-manifest-v4`, using the per-profile query/reference/sort column structure. A single key is hot when its complete ordinary posting-leaf payload exceeds the configured soft leaf target. Full and incremental builders use the same predicate and shared deterministic assembler; cold multi-key leaves remain lexically packed. New private states pin `tsuri-hot-postings-v1`; existing states migrate all posting profiles before their first hot generation, including no-op batches, and a subsequent identical batch does not rewrite the head. Termless profiles retain their columns and filters.

Publication validates complete logical postings and exact inventory before switching the head. Its reachability walk follows every wrapper's block directory and descendants; v1/v2 manifests reject wrapper entries. Whole-generation verification and full export follow the same complete closure. Retained-generation inventories include every wrapper dependency; GC protects those dependencies while that generation is retained and never deletes shared current paths. These behaviours require fault and historical-generation tests before emission is accepted.

## Manifest

New builds emit `tsuri-manifest-v4` with hot-key wrappers and per-profile column roots, as defined in [query metadata layout](../decisions/query-metadata-layout.md). Its global `documents` descriptor is zero; `query_stats`, `query_values` and `fragment_refs` are required per profile, and `sort_values` maps fields to optional roots. Numeric routing groups fixed logical buckets by fanout and allows at most 32 directory levels. Whole-generation verification checks exact query/reference membership and every reachable directory, including reused subtrees, against candidate inventory before publication.

Readers retain this v1 representation for older generations:

```json
{"schema":"tsuri-manifest-v1","format":{"major":1,"minor":0},"analyser":"tsuri-analysis-v1","ranking":"tsuri-ranking-v1","lineage":"…","revision":1,"languages":[{"profile":"en","documents":4,"total_words":10,"postings":{"kind":2,"digest":"…","stored_size":…,"decoded_size":…},"filters":{"kind":2,…}}],"documents":{"kind":2,…},"sorts":{"date":"string","rank":"number"}}
```

| Field | Meaning |
|---|---|
| `lineage` | Caller-supplied index lineage name |
| `revision` | Caller-supplied search-content revision |
| `languages` | One entry per analysis profile, in profile order: live document count, total display tokens, postings directory root and, when any of its documents has a filter, filter directory root (TSURI-009.20) |
| `sorts` | Each live sort field and its type (TSURI-009.17); omitted when there are none |
| `documents` | Document-values directory root |

## Ranking: `tsuri-ranking-v1`

A query is analysed with `analysis.AnalyseQuery` under the requested profile. A query word matches an occurrence when any of its keys equals the occurrence's key; compound-part query terms do not match. A document matches when every query word matches at least one occurrence in it. For query word *w* and document *d*:

- the occurrences of *w* in *d* are the distinct `(document, position)` occurrences of all of *w*'s keys (TSURI-005.9);
- tf(*w*, *d*) is the sum of their weights divided by 24, the body weight;
- *n*(*w*) is the number of documents of the profile in which *w* matches;
- *N* is the profile's live document count, and avgdl its total display tokens divided by *N*;
- |*d*| is the document's display-token count.

$$
\mathrm{score}(d) = \sum_{w} \ln\!\left(1 + \frac{N - n(w) + 0.5}{n(w) + 0.5}\right) \cdot \frac{\mathrm{tf}(w,d)\,(k_1 + 1)}{\mathrm{tf}(w,d) + k_1\left(1 - b + b\,\frac{|d|}{\mathrm{avgdl}}\right)}
$$

with *k*₁ = 1.2 and *b* = 0.75. Results are ordered by descending score, then ascending document ID. Each result lists its matched positions in ascending order.

Prefixes, phrases, filters, sorts, excerpts and sub-results are specified in TSURI-009. Searchable title and metadata fields are the next architecture repair.

## Searchable-field manifest contract

The candidate `tsuri-manifest-v5` schema adds `fields` to each language root. V4 emission remains current until public field readers and publication validation are integrated. V1–v4 reject field roots rather than silently treating them as body postings.

Each field root contains `name`, `documents`, `total_words`, `postings` and `query_stats`. Names are sorted and unique: `body`, `title`, or non-empty `meta:<name>` with valid UTF-8 and no NUL. Body and title are required and each covers all profile documents, including empty fields; metadata may cover only documents that contain the selected value. Metadata `title` is reserved. Counts are positive and cannot exceed the profile document count. A field without vocabulary has a zero postings descriptor, not an empty postings object. Every field has a directory-rooted stats tree of URL-free `QueryStats` leaves with field-local lengths. The enclosing field root defines the leaf's field identity; its profile remains the language profile.

`index.BuildFieldTrees` assembles a single profile's independently analysed `FieldDocument` inputs into sorted field roots and their complete object map. It uses the existing hot-key assembler for each vocabulary and fixed logical-ID buckets for stats. Sparse IDs must not allocate gaps; an empty field still has lengths, but no postings object. Duplicate documents/fields, incompatible profiles and invalid options fail with no roots or object map. The assembler does not publish a manifest, retain caller slices or imply incremental delta bounds.

V5 has no language-level postings root: text routing uses field roots, and the legacy root must be zero. Language-level query stats, lazy query values, fragment references, filters and sort columns remain present under their v4 rules. Body `documents` and `total_words` equal the enclosing profile statistics. Other fields have independent lengths and vocabulary. Field-aware compact locations and ranking, lazy field display, state migration and exact publication closure remain pending; schema admission alone is not end-to-end acceptance.

## Acceptance

| Scenario | Check |
|---|---|
| SC-005 | A query whose next required object is defective fails with that object's code, returns no results or fragment, and does not cache the object. The defective objects are the TSURI-005 goldens. |
| SC-026 | A fixture corpus builds identically twice; every reference from the head resolves to a file with the declared digest; reviewed queries return reviewed URLs and scores; a query fetches only its routed objects and no fragment until data is requested. |

SC-026 scores come from `tools/ranking-oracle/oracle.ts`, which applies the formula to hand-counted term frequencies and lengths in `testdata/fixtures/index/expected.json`, without Tsuri's analyser or index.
