# TSURI-009 query syntax, phrases, prefixes, excerpts, filters and sorts

This document refines [SPEC.md §5, §6 and §7](../SPEC.md) for the native query engine (package `search`): query syntax, quoted phrases, prefix queries, their ranking under `tsuri-ranking-v1`, and plain excerpts with highlight ranges and heading sub-results (TSURI-004). Metadata fields, filters and sorts are specified separately. It extends [TSURI-006](TSURI-006-index.md), whose layout, routing and ranking formula it uses. `tsuri-ranking-v1` is pre-release; it is frozen at the first tagged release.

## Engine storage contracts

These rules bound query scratch independently of the largest document ID. Phase M6 sets focused allocation bounds for them; they are not a process-memory budget.

- Intersect document IDs across units and clauses before allocating per-document score or location storage. IDF always uses the complete per-unit document frequency, not the intersection size.
- Accumulate scores directly into private per-document records: no intermediate score maps, and no per-clause membership maps. A clause advances a document's clause count once, however many fields match it.
- Exact, prefix and phrase matching write into one owned buffer per term or unit, handed out as disjoint, capacity-limited per-document views. Only complete phrase matches reserve output positions.
- Prefix matching folds each surface and computes its prefix factor once per call.
- Word-count recording validates the same length across every term and chunk for a document, field by field.
- Only selected results (after paging) receive owned public position and weight slices. Mutating one result never affects another result, the cache or a later query.

`Engine.BeginQuery(Request)` returns a staged `QueryCursor`; `Next` returns one stable need or one completed response, and `Supply` accepts only that need. Native `Query` and `Search` drive the same continuation. Query opening refreshes an expired snapshot before matching. A new query or explicit metadata operation replaces unfinished query work. Failed refresh, fetch, validation, cancellation or replacement returns no partial response and admits no new objects. Successful matching, scoring and materialisation precede outer-request admission.

`Request.Profile` selects an exact manifest profile name; an absent name returns no results. Query text and the selected profile name must be valid UTF-8. Page bounds are checked before refresh or matching. Inputs are copied before suspension. Each response reports the pinned generation through its result references; references own their location slices and do not authenticate query membership.

## Query syntax

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.1 | A query is split on Unicode `White_Space`. A double quote (U+0022) toggles phrase mode and also separates words; an unterminated phrase ends with the query. Words inside one pair of quotes form a *phrase*; other words are *plain*. | Tsuri |
| TSURI-009.2 | A plain word ending in one or more `*` is a *prefix word*; the asterisks are removed. Inside a phrase, `*` is removed and has no effect. | Tsuri |
| TSURI-009.3 | Each word is analysed by `AnalyseQuery` rules (TSURI-003.9). Words with no terms are dropped. A phrase with one remaining word is an exact plain word; a phrase with none is dropped. A query with no remaining words returns no results, except for filter-only requests (TSURI-009.19). | Tsuri |
| TSURI-009.4 | Results must match every plain word, prefix word and phrase (AND). | Tsuri |

## Prefix words

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.5 | The *prefix* of a prefix word is the fold (TSURI-003.4) of its first surface. A prefix word matches a document position that holds a term whose key starts with the prefix, or whose key is a proper prefix of the prefix and whose folded surface starts with the prefix. It also matches what the same word matches as an exact plain word. A prefix word whose prefix is empty is an exact plain word. | Tsuri |
| TSURI-009.6 | In each field's term tree, the reader loads every leaf whose range intersects the keys that start with the prefix, plus the leaves holding each proper prefix of the prefix that is at least one character long (inverse-prefix lookup), and the posting chunks of the matching terms. It loads no other term leaf. | Tsuri |
| TSURI-009.7 | An occurrence that the exact word matches has factor 1. Any other matched occurrence has factor `p / s`, where `p` is the rune length of the prefix and `s` the rune length of the occurrence's folded surface when it starts with the prefix, or of its key otherwise. | Tsuri |

## Phrases

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.8 | A phrase of words `w0 … wn` matches a document at position `p` when each `wi` matches position `p + i` as an exact word (TSURI-003.10). Positions are display-token slots, so compound parts of one token never satisfy two phrase words, and a phrase may cross element boundaries within the body. Stemmed keys and diacritic variants match as for exact words. | Tsuri |
| TSURI-009.9 | A phrase word's occurrences count for ranking and highlighting only at positions that belong to a phrase match. | Tsuri |

## Ranking

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.10 | Each plain word, prefix word and phrase word is scored with the BM25 formula of TSURI-006 (k1 = 1.2, b = 0.75). Its document frequency counts the distinct documents it matches. At each matched position one occurrence counts: a non-variant one before a variant one, then the greatest weight × factor. An occurrence matched only through a variant key (TSURI-003.4a), whether the query term or the document term is the variant, has its factor halved; this prefers the spelling the user typed. Term frequency is the sum of weight × factor / 24 over counted occurrences. Every postings entry for a document must give the same word count; otherwise the query fails with `inconsistent`. | Tsuri |
| TSURI-009.11 | Equal scores are ordered by ascending document ID, as in TSURI-006. Initial results contain document ID, score, matching positions and weights, and a generation-bound retrieval reference; they contain no URL or fragment descriptor. Text queries obtain word counts from validated postings, without loading the values tree or fragments. URLs and display fields are resolved only through lazy result-data access. `Result.Positions` lists every counted position in ascending order. `Result.Weights` is a directly typed `[]float64` aligned with those positions: the maximum counted effective weight (`hit.value`, including prefix and variant factors) across query words at that position. Variants and shared positions are never summed for excerpts. | Tsuri |

For SC-030, the independent three-page fixture contains `heron bird heron` at body weight 24. Matching body positions are `[0, 2]`, both with weight 24 and a word count of 3. The deferred-data assertion follows the manifest's numeric stats and values routes for the selected DocID and then its fragment descriptor; no other page fragment is fetched. Owned references preserve body and field-local locations independently of result-array mutation, and paged selection retains the full filtered total. Its positive filter-only page reads membership, not stats, values or fragments, and leaves all matching locations empty.

## Excerpts and sub-results

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.12 | `search.MakeExcerpt(fragment, positions, window)` selects `window` consecutive display tokens (default 30). With no positions inside the fragment it starts at token 0. Otherwise it starts where the window holds the most distinct positions, earliest on a tie, and never past `n − window`. A fragment of at most `window` tokens is used whole. A fragment that fails validation (TSURI-005) gives an empty excerpt and no sub-results. | Tsuri |
| TSURI-009.13 | The excerpt text is the fragment text from the first selected span's start to the last selected span's end, with `…` (U+2026) before it when tokens precede the window and after it when tokens follow. Each position in the window is highlighted once, as a range over its span without leading and trailing characters that are not letters, numbers or marks; when none remain, the whole span. Tokens containing emoji symbols or regional indicators also use the whole span because position-only matches cannot identify the matched grapheme. | Tsuri |
| TSURI-009.14 | Highlights are returned twice: as UTF-8 byte offsets and as UTF-16 code-unit offsets into the excerpt text. Clients slice JavaScript strings only with the UTF-16 ranges. Text is plain: callers render it as text or escape it. | Tsuri |
| TSURI-009.15 | A heading anchor is an anchor whose element is `h1`–`h6`. Its section runs from its start position to the next heading anchor's start, or to the end. `search.SubResults(fragment, positions, window)` returns one sub-result per section holding a position, in document order: anchor ID, heading text, URL with `#` and the anchor ID, and an excerpt chosen as in TSURI-009.12 within the section. Positions before the first heading anchor produce no sub-result. | Tsuri |

### Weighted selection

`MakeWeightedExcerpt(f *format.Fragment, positions []uint32, weights []float64, window int) Excerpt` selects the earliest window with the greatest sum of distinct-position weights. Duplicate positions use their maximum weight. Weights are aligned with the input positions before sorting. Nil weights give unit weights; a non-nil slice of a different length, negative weight or non-finite weight gives an empty excerpt (and no weighted sub-results). Zero weights remain highlightable but do not affect window selection. Positions outside the fragment or section are ignored. Default length, clipping, text, emoji tokens and byte/UTF-16 ranges follow TSURI-009.12–14.

`WeightedSubResults(f *format.Fragment, positions []uint32, weights []float64, window int) []SubResult` applies weighted selection independently within each heading section. `Result.Excerpt(f *format.Fragment, window int) Excerpt` uses the result positions and weights for native callers. Browser `data()` uses both weighted helpers. `MakeExcerpt` and `SubResults` use unit weights.

For a three-token window, position 1 with heading weight 168 beats body positions 6, 7 and 8 with weight 24 each. Weight 48 at position 1 ties positions 6 and 7 with weight 24 each; the window starting at 0 wins.

Reference: Pagefind v1.5.2, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, `pagefind_web_js/lib/excerpt.ts`, `calculate_excerpt_region`, sums `balanced_score` in a sliding window. Tsuri uses the maximum counted effective weight per position and the earliest tied start; Pagefind accumulates location scores and chooses a tied-region midpoint.

## Filters and sorts

`search.Request{Text, Profile, Filters, Sort, Facets}` is passed to `Engine.Query`, which returns `Response{Results, Facets}`. `Engine.Search(ctx, text, profile)` is `Query` with only text and profile.

| ID | Requirement | Basis |
|---|---|---|
| TSURI-009.16 | A document's fields are its metadata (`key → value`), filters (`field → set of values`) and sorts (`field → typed value`), taken from `Extraction.Fields` (TSURI-002.12). Field names and values are non-empty UTF-8 without U+0000. Metadata and filters are stored in the fragment and the filters tree; sort values in the profile's sort trees. Fields are covered by the search fingerprint. | Tsuri |
| TSURI-009.17 | A sort value has type `number` or `string`. A number is held as the canonical text of a finite IEEE 754 double: Go `strconv.FormatFloat(v, 'g', -1, 64)`, with `-0` written as `0`. While any live document has a sort field, every document's value for it must have the same type; an update that gives a field a second type fails with `sort_type_conflict` and builds nothing. A field's type is free again once no live document has it. The manifest lists each live sort field and its type. | Tsuri |
| TSURI-009.18 | `Filter{Field, Any, All, None}` selects documents whose values for `Field` include at least one of `Any` (when `Any` is non-empty), every value of `All`, and none of `None`. A request's filters all apply (AND). An unknown field or value is a value no document has. | source-derived |
| TSURI-009.19 | With words, filters remove documents from the matches; scores and positions are unchanged. With no remaining words (TSURI-009.3) and at least one non-empty `Any` or `All`, the results are the documents that pass the filters, with score 0 and no positions. With no remaining words and no `Any` or `All`, there are no results: negation alone never selects the whole index. | Tsuri |
| TSURI-009.20 | Filter memberships are stored per profile in the filters tree, keyed `field U+0000 value`, with large member sets chunked (TSURI-006.5). A filtered query loads only the routes of the keys its filters name. A profile with no live documents is absent from the manifest, so none of its documents is selected. | Tsuri |
| TSURI-009.21 | `Sort{Field, Descending}` orders results by the field's value: numbers numerically, strings by UTF-8 bytes, ascending unless `Descending`. Documents without the field follow all documents with it, in either direction. Equal values, and documents without the field, are ordered by document ID ascending. Without a sort, TSURI-009.11 applies. | Tsuri, from SPEC §6 |
| TSURI-009.22 | When `Facets` is true, `Response.Facets` gives, for every filter field and value in the profile, the number of results that have it, including zero counts. This loads the whole filters tree of the profile. `Engine.FilterValues(ctx, profile)` gives each field and value with its count over all live documents of the profile. | source-derived |
| TSURI-009.23 | A document removed or changed by an update contributes nothing to the new generation's filter leaves, facet counts, negated filters or sort order (TSURI-008). | Tsuri |

## Query loading

| ID | Requirement | Basis |
|---|---|---|
| TSURI-009.24 | Matching reads validated typed posting runs without building an expanded decoded-postings slice. Counted occurrences use sorted unique position storage; exact-term documents may use disjoint capacity-limited views of one term-local array. Run-local position deltas, surfaces, variant flags and weights keep their TSURI-005 meaning. | Tsuri |
| TSURI-009.25 | Text queries apply sparse filter predicates after complete matching and exact DF calculation, before loading sort rows. Filter-only queries apply every predicate to the positive sparse candidate set before loading sort rows. Only surviving IDs are looked up; a shared leaf may also contain excluded IDs. Loaded objects retain descriptor and contextual validation, request-atomic cache admission and snapshot checks. | Tsuri |

Membership candidates use ordered sparse document IDs, never storage indexed by the largest ID. Named membership routes retain only the requested sets. Facets count the final filtered matches before pagination, including zero counts; they do not omit a request's own filter predicates. `FilterValues` uses the counts in filter rows and does not load member chunks. Facet counts and filter-only selection require member chunks where present. A membership whose count exceeds the profile's document count, or whose complete member traversal disagrees with its count, fails with `inconsistent`.

Sort routing selects only child intervals containing surviving candidate IDs. It borrows one sort leaf at a time, checks ownership between rows and releases it before advancing. Absent sort rows represent missing values, not missing documents. Page selection retains only its bounded heap and copies selected string keys before releasing the leaf; it does not retain a sort-value map for every match. Unknown sort fields order all matches by ascending document ID. Filter and sort field names and all predicate values are validated before replacing active work; suspended requests own copies of their predicates and sort options.

Queries do not validate rows in unneeded leaves. Whole-generation validation is the responsibility of `Verify`.

Materialised results own their position and effective-weight slices independently of cached postings, other results and later queries (**TSURI-009.26**). Each slice has length and capacity equal to the distinct matching-position count. Unfiltered results may share request-owned backing arrays through disjoint capacity-limited views; mutation or append must never affect another result or query. Filtered requests allocate occurrence storage only for passing documents. Positions remain ascending, paired to their maximum effective weights. This storage rule is not a process-memory bound. Ranking may borrow single-unit position scratch until materialisation; public results still copy it. Result and candidate storage is sized from the matched-document count, independently of the largest document ID. A request without filters creates no per-document filter predicate. While loading sorted candidate IDs, a query may retain one validated sort or statistics leaf and advance through its rows. It must release that leaf before routing outside its range or ending the operation, check cancellation and request ownership between rows, and reject missing required statistics rows without returning partial results. This borrowed leaf counts as active query scratch even if the decoded cache evicts it.

## Staged request and refresh checkpoints

SC-026 native continuations bind the canonical object, query and data cursors. Descriptor identity is retained for the whole request even after cache eviction; a conflicting descriptor fails before another fetch. Failed or replaced work releases its descriptors, routes, matchers and pending objects without damaging successor work or objects admitted by an earlier successful request.

A successful warmed object lookup, measured separately from cursor creation and request setup, allocates zero bytes for error-path strings. It returns the cached record, performs two cancellation/ownership polls and one supplied parent-context check, and makes no fetch. Cancellation and wrong-context callbacks still fail the operation.

SC-010's refresh continuation checks the exact expiry boundary, sampled refresh time and head-before-manifest order. Early refresh performs no I/O. Failed refresh preserves the committed head, manifest pointer, opening time, active object request, descriptor history and cache accounting. Retrying a changed head commits the new metadata, discards pending and resident object state and aborts the old request; supply tokens continue increasing. An unchanged head renews the opening time without refetching the manifest or discarding object state.

SC-026 lazy data continuation checks admission at the outer boundary. A query may commit its term objects, but a subsequent fragment failure must discard only that data operation's pending dependencies and return no partial result. After repair, the same engine refetches those dependencies and completes owned data. Refresh occurs before each data operation; a failed refresh preserves committed query objects and metadata, and a changed-head retry rejects the stale result reference before reading its data.

SC-026 streamed prefix continuation uses independent handwritten posting rows for IDs7 and4294967295. Each of32 matching keys contributes one local occurrence per document; prefix weight is18. Canonical tree construction must select at least two term leaves. Direct and staged matching with retention disabled return exactly32 ordered positions per document, retain no pending objects and release borrowed leaves after completion. Corrupting the last routed term leaf after earlier leaves have contributed must yield a typed digest error at that path, no partial units and no retained work.

SC-026 contextual routing continuation binds the shared public tree cursor, not a result values window. Independent exact/range/Unicode-prefix path oracles, sparse numeric routing, maximum depth, range gaps and forged parent context remain mandatory. Suspended and post-leaf ownership failures release stacks and borrowed records without damaging successor work.

## Optional engine result pages

`Request.Page` is independent of preview display pagination. A nil page returns all compact matches. An explicit page uses a zero-based non-negative offset and a limit from 1 to 1000; limit 0 means 20. Invalid bounds fail before matching. `Response.Total` counts all filtered matches, including when the offset is past the end. Facets count all filtered matches, not just the page. Selection follows the requested typed sort or relevance order and document-ID ties. A worst-first heap retains at most `offset + limit` candidates, capped by profile document count. Only selected matches receive owned position/weight result arrays; the engine must not build complete occurrence results and then slice them. Matching and scoring still scan all matches; this bounds candidate/result storage, not the entire query working set. Publication-date descending order uses an explicitly indexed numeric sort field; no document-ID or index-update-time inference is permitted.

## Field matching

Each clause is matched separately in each field's term tree. Phrase positions are compared only inside one field: positions from title and body never complete one phrase. Exact and prefix clauses follow TSURI-009.5–.10 within each field. Matching returns field-labelled hits and field-local lengths, without loading values or fragments. Missing or corrupt dependencies fail the request with no partial output. A field whose tree is empty needs no fetch.

A document must satisfy every clause, but different clauses may match different fields. Each field and clause pair is scored with BM25 using that field's document count, total words and local length (TSURI-006 ranking). The document score is the sum over clauses and matching fields. Locations keep field identity, local word count, positions and aligned weights. Equal positions in different fields are never merged.

A field matcher uses the outer request's staged need/supply protocol. It consumes one term leaf and, when needed, one nested posting chunk at a time. Exact-key routes, the forward-prefix interval and proper rune-prefix keys select terms; rows outside those selections never contribute hits. Query compound-part terms cannot select an exact key. Duplicate query keys prefer a primary key over a variant key. For a selected key that matches the exact word, the exact factor and variant status apply once, including during prefix expansion.

The matcher records word counts for every posting it consumes, including postings whose surfaces fail an inverse-prefix test. One request shares those counts across clauses within each field; a conflicting count fails with `inconsistent`. A loaded term's DF cannot exceed the field's document count. Successful clause completion leaves objects pending until the outer request succeeds. Failure, cancellation, replacement or closing unfinished matching discards pending objects and returns no units. Repeated needs are stable and wrong or stale supplies fail.

SC-029 measures word-count recording alone for 10,000 postings within 200,000 bytes; later sparse additions preserve recorded lengths and conflicting lengths fail without overwriting established values. Canonical prefix consumption and document views retain 10,000 holders with two positions within 11,000 allocations. A 10,000-holder mixed-surface prefix fixture uses at most 250 allocations while preserving folded Unicode surfaces, rune-length factors, exact-key fallback and variant halving. Overlapping phrase output for 10,000 holders uses at most 500 allocations; missing words and uint32 position overflow never produce a complete phrase. These fixtures retain independently specified positions, weights and ownership; absent or skipped native execution fails the callback.

Per-word occurrence buffers are ordered by document ID and position, deduplicated by TSURI-009.10 and exposed internally through disjoint capacity-limited document views. Phrase output reserves positions only after checking every word at consecutive slots; overlapping complete matches remain eligible. Field identity and lengths stay separate from the occurrence buffers.

The query coordinator applies filters, typed sorts, facets, document-ID ties and exact-total pages to these field results. Only selected results receive owned field locations; before page selection, candidates hold scratch only.

SC-029 measures canonical candidate intersection, scoring and selected-result materialisation with matching buffers prepared outside the measurement. A single clause in two fields returns all 10,000 documents within 11,000 allocations. A two-clause conjunction of 10,000 documents and one document uses at most 100 allocations. The cross-field fixture intersects 10,000 body matches with one title match within 512 KiB. Scores use each complete field/unit DF before intersection and each field's own document count, total words and local length. Exact IDs, scores, local positions, maximum weights and capacity-limited owned results must agree with independent vectors; input matching buffers remain unchanged. The required native test must execute and pass; an absent or skipped test cannot satisfy a callback.

Private candidate measurements stop before public location materialisation. For 10,000 matches, two-field single-clause tracking uses at most 4,000,000 bytes, single-field single-clause ranking uses at most 2,500,000 bytes, and two-clause single-field ranking uses at most 1,900,000 bytes and 250 allocations. Candidate handoff and canonical relevance selection use at most 100 allocations for 10,000 IDs. These checks retain complete field/unit frequencies, exact scores and ID ties, unchanged matching buffers and owned candidate records. Public materialisation separately preserves deduplicated local positions, maximum weights and output isolation.

SC-029 prepares three English documents with IDs 0–2, body `heron marsh`, title `heron title` and filter `tag:bird`. The `heron` query at offset 1 and limit 1 reports total 3, facet count 3 and only DocID 1. Its body and title locations have local word count 2, position 0 and weights 24 and 48 respectively. Compact matching reads no values or fragments. Result references own their nested locations; mutating a returned reference cannot change the result or a later query. An offset beyond the matches returns an empty page with the same total and facets. Deep verification returns exactly the independently traversed public closure.

The SC-029 disposable-host fixture selects `description` metadata for one English document: body `body only`, title `heron title`, description `heron marsh`. Durable preparation, native candidate verification and verified receipt commit must publish exactly the reachable public files, including `head.json`, with byte-identical stored objects and no private files. A reopened reader returns both title and metadata locations for `heron`; lazy data resolves `/a` and the selected local lengths. The committed snapshot binds the published manifest, and whole-generation verification agrees with independent descriptor traversal.

**Field references.** A field reference names sorted, unique, known fields, with local word counts and strictly increasing positions and aligned, finite, non-negative weights. Resolution checks each field's membership and exact length against the statistics tree before accepting the reference. A failed check returns no result and never caches a forged reference. A title-only reference needs no body length.

**Field display.** `search.FieldDisplays` derives only matched fields from the lazily loaded fragment:

- body uses its stored text and spans;
- title uses the resolved title;
- `meta:<name>` uses the matching metadata value.

`BeginData(ResultReference)` returns a staged `DataCursor` with `Next`, `Supply` and `Close`; native `Data` drives the same continuation and returns the resolved result and owned fragment. Each operation copies the reference, refreshes expired metadata, rejects a reference whose generation differs from the current manifest with `inconsistent`, then validates the exact profile, field names, position/weight shape and body convenience coordinates. A reference with no locations has no body coordinates or claimed length; it can resolve a filter-only result. A statistics route checks document membership and all claimed field lengths before the values route and fragment are loaded. Missing required rows fail with no partial output. The resolved result adds its URL but no public fragment descriptor. `ResolveReference` stops after statistics and values; `Fragment(Result)` performs the complete checked data operation for the result's reference. An operation admits new cached objects only after all of its requested phases succeed. Invalid structural inputs fail before replacing active work; snapshot-dependent checks follow refresh. Starting a data operation, query or explicit metadata operation replaces unfinished work of the other kinds. Repeated needs are stable; wrong, foreign, duplicate, stale and late supplies fail without harming successor work.

SC-029 measures lazy title display extraction on 300 plain-word tokens. It preserves exact byte coordinates and owned spans within 500 allocations per call, without term analysis or stemming. Reviewed Unicode, literal markup and selected metadata vectors retain their field-local coordinates. Malformed lengths, missing metadata and invalid positions return no partial display. The browser-linked query core excludes `net/http`, `crypto/tls`, `regexp` and `regexp/syntax` from its WASI dependency graph.

Plain-text tokenisation keeps literal markup and local coordinates. Displays own their text and spans. Missing values, mismatched lengths or out-of-range positions fail with no partial display. Browser `data()` returns sorted field-labelled excerpts with UTF-16 highlights, plus the body excerpt and heading sub-results. The preview renders each matched field with an explicit label and escaped text, and never invents body matches for title-only hits.

## Acceptance

SC-029 executes the declared fuzz, differential, cross-build and asset gates. Fuzz logs must show active record-decoder and plain-text analyser executions. Differential checks require the native ranking oracle, analysed-language/phrase/isolated-field matching, typed sorts and independent codec goldens, plus real-WASM native parity and handwritten vectors in Chromium, Firefox and WebKit. Each required native or browser test must run and pass without a skipped child. Cross-build requires all five declared CLI targets with race instrumentation disabled in CGO-free children; it does not establish platform execution. Asset checks require current source provenance, exact embedded bytes, bootstrap/preview checks and the WASI dependency exclusion test. A successful command with no required test execution cannot satisfy these gates.

| Scenario | Check |
|---|---|
| SC-027 | A reviewed corpus with metadata, filters and number and string sorts gives the reviewed results for any/all/none filters with and without words, filter-only and negation-only requests, sorts in both directions with missing values, facet and whole-profile counts, and loads only the descriptor routes for the named filter keys. A separate locality fixture has at least three filter leaves and checks the exact fetched route, including the absence of statistics, values and fragment reads. After an update that edits one page's filters and sorts and removes another, results, counts and order equal the reviewed post-update expectations and those of a full rebuild. A second sort type for a live field fails with `sort_type_conflict`. |
| SC-021 | A reviewed corpus of surface/stem collisions, diacritic variants and compound parts gives the reviewed documents for exact, prefix and quoted queries, the reviewed phrase eligibility, exact matches ranked above prefix-only matches, and highlights on the reviewed surfaces. |

SC-011 publishes the five reviewed differential fixture steps through durable preparation, native candidate verification and verified receipt commit, then compares the final state with a complete build of the three reviewed live documents. Both builds declare the metadata field names found in the final fixture inputs from the outset, keeping one semantic configuration while introducing their values later in the sequence. All 13 independent requests must match their URL, total and facet expectations on both generations. Ordered requests retain their reviewed ordering; unordered observations are canonicalised by URL before comparing field coordinates, excerpts and scores. Finite positive text scores agree within relative tolerance `1e-9`. Profile document/word totals come independently from the final input extractions. The durable key roots must identify the live documents, their ID assignments must differ, and the incremental registry must quarantine removed `p3` without a live key entry.

SC-021 constructs its eight-document generation with `index.BuildGeneration` and runs all 27 reviewed requests in `testdata/fixtures/query/expected.json`. It resolves compact references through `Engine.Data`, checks exact totals and URL sets, and compares the reviewed ordering and surface highlights through both UTF-8 and UTF-16 coordinates. The checked-in HTML and JSON are independent expectations, not generated query output.

SC-027 builds and publishes through the durable store, native candidate verification and verified commit. The incremental generation's profile roots equal a complete build with the same stable document IDs. The locality fixture adds 4096 unrelated filter values to one document; the selected membership is inline and contains only DocID 0. Reviewed HTML, field records, requests, URLs, sort orders and counts stay in `testdata/fixtures/filters/expected.json`.

Excerpt and sub-result selection, ellipses and UTF-16 offsets are also covered by unit tests with reviewed expectations; browser rendering is SC-004.
