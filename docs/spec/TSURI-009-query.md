# TSURI-009 query syntax, phrases, prefixes, excerpts, filters and sorts

This document refines [SPEC.md §5, §6 and §7](../SPEC.md) for the native query engine (package `search`): query syntax, quoted phrases, prefix queries, their ranking under `tsuri-ranking-v1`, and plain excerpts with highlight ranges and heading sub-results (TSURI-004). Metadata fields, filters and sorts are specified separately. It extends [TSURI-006](TSURI-006-index.md), whose exact-word rules are unchanged. `tsuri-ranking-v1` is pre-release; it is frozen at the first tagged release.

## Field ranking storage

Private field-ranking work uses owned contiguous work and field-slot buffers for candidate IDs from the first clause. Each document's field-slot slice has its capacity restricted to its own range. Candidates that fail unit or clause conjunction are removed as before. This changes no scoring, location ownership or page-selection semantics. A focused 10k-document body/title regression permits at most 11,000 allocations for private ranking work, excluding public result materialisation.

Multi-unit BM25 ranking intersects document IDs before allocating score and location storage. IDF still uses the complete per-unit document frequency, not the intersection size, and terms are accumulated in their original order. A focused 10k-to-one intersection uses at most 100 allocations while retaining exact scores and owned merged positions.

Field ranking intersects clause membership before constructing per-document work. Clause membership is the union of each field's complete unit intersection, so different clauses may match different fields. Field-local IDF retains full unit frequencies. A focused 10k-body-to-one-title cross-clause regression allocates at most 512 KiB, excluding public materialisation.

Clause tracking uses the clause count on each private ranking record, without a separate document-membership map per clause. Multiple matching fields add their scores and locations but advance that record's clause count only once. Missing clauses still exclude a document. A focused single-clause, two-field 10k fixture permits at most 4,000,000 bytes of private ranking allocations, excluding public materialisation; this is a fixture bound, not a total query-memory budget.

Single-unit field scores accumulate directly into private document records without constructing an intermediate score map. IDF uses the complete field unit frequency, including documents excluded by other clauses. Borrowed matching positions remain private until owned result materialisation; repeated-clause merges copy before mutation. The focused 10k/two-field private ranking fixture permits at most 2,500,000 allocated bytes for this path. Multi-unit scoring retains its unit-intersection and merged-location rules.

Matcher word-count storage reserves the first non-empty postings block's document count before recording its lengths. Later blocks still enforce exact cross-term length equality and may extend sparse membership; reservation does not cap membership. A focused 10k sparse-ID first-block fixture permits at most 200,000 allocated bytes for length recording and rejects a subsequent conflicting length without replacing the established entry.

Forward-prefix matches reserve disjoint, capacity-limited document views in one term-local occurrence buffer, as exact matches do. Prefix factors, variants, sparse IDs, repeated-position merging and public ownership remain unchanged. Inverse-prefix matching does not reserve unmatched documents. A focused 10k forward-prefix fixture permits at most 11,000 allocations for matching, excluding fixture construction, and verifies neighbour isolation and repeated-prefix deduplication.

Prefix matching folds each term-block surface and derives its prefix factor once per call, reusing those factors across document runs. Forward fallback uses the term-key rune length; inverse matching excludes surfaces without the prefix. Run weights and variant factors are still applied independently. A mixed Unicode/variant/fallback 10k fixture permits at most 250 forward-matching allocations and checks handwritten forward and inverse factors.

Phrase-unit output packs complete phrase matches into disjoint capacity-limited document slices, with one owned occurrence buffer per phrase unit. Only complete matches reserve output positions. Overlapping phrases retain each eligible position once per unit, including its counted variant and weight. A focused overlapping two-unit/10k-document fixture permits at most 500 allocations, excluding input construction; mutation must not affect inputs, neighbours or another phrase unit. Position overflow and missing units still produce no matches.

Multi-unit ranking reserves merged-position capacity only for surviving document IDs, in one request-owned buffer with disjoint capacity-limited document views. Capacity is bounded by the sum of those documents' unit-position counts. Merging preserves sorted unique positions and maximum excerpt weights without mutating input hits; full unit frequencies and scoring order are unchanged. A focused overlapping two-unit/10k-document ranking fixture permits at most 250 allocations and checks handwritten scores and neighbour/input isolation.

Multi-unit field ranking accumulates into existing document records without an intermediate score map. Each field accepts only document IDs present in every unit; full per-unit frequencies and original scoring order are retained. Merged positions use owned disjoint field-local buffers before repeated-clause merging. A focused overlapping two-unit/10k-document field fixture permits at most 1,900,000 allocated bytes and checks handwritten scores, maximum overlap weights and neighbour/input isolation.

The field-ranking handoff to the query coordinator uses one owned contiguous candidate-record buffer. Records preserve scores, body lengths and private field-work references; changing a candidate record cannot alter a neighbour, another handoff or the original ranking record. A focused 10k sparse-ID handoff permits at most 100 allocations, excluding ranking construction. Selected-only field/body materialisation and completed-query scratch release remain unchanged.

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
| TSURI-009.6 | The reader loads every postings leaf whose range intersects the keys that start with the prefix, plus the leaves holding each proper prefix of the prefix that is at least one character long (inverse-prefix lookup). It loads no other postings leaf. | Tsuri |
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
| TSURI-009.11 | Equal scores are ordered by ascending document ID, as in TSURI-006. Initial results contain document ID, score, matching positions and weights, and a generation-bound retrieval reference; they contain no URL or fragment descriptor. Text queries obtain profile and word count from validated postings, without loading document/query-values or fragment-reference shards for each match. URLs and display fields are resolved only through lazy result-data access. `Result.Positions` lists every counted position in ascending order. `Result.Weights` is a directly typed `[]float64` aligned with those positions: the maximum counted effective weight (`hit.value`, including prefix and variant factors) across query words at that position. Variants and shared positions are never summed for excerpts. Scores are unchanged; equal-score ordering uses document ID rather than URL. | Tsuri |

## Excerpts and sub-results

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.12 | `search.MakeExcerpt(fragment, positions, window)` selects `window` consecutive display tokens (default 30). With no positions inside the fragment it starts at token 0. Otherwise it starts where the window holds the most distinct positions, earliest on a tie, and never past `n − window`. A fragment of at most `window` tokens is used whole. A fragment that fails validation (TSURI-005) gives an empty excerpt and no sub-results. | Tsuri |
| TSURI-009.13 | The excerpt text is the fragment text from the first selected span's start to the last selected span's end, with `…` (U+2026) before it when tokens precede the window and after it when tokens follow. Each position in the window is highlighted once, as a range over its span without leading and trailing characters that are not letters, numbers or marks; when none remain, the whole span. Tokens containing emoji symbols or regional indicators also use the whole span because position-only matches cannot identify the matched grapheme. | Tsuri |
| TSURI-009.14 | Highlights are returned twice: as UTF-8 byte offsets and as UTF-16 code-unit offsets into the excerpt text. Clients slice JavaScript strings only with the UTF-16 ranges. Text is plain: callers render it as text or escape it. | Tsuri |
| TSURI-009.15 | A heading anchor is an anchor whose element is `h1`–`h6`. Its section runs from its start position to the next heading anchor's start, or to the end. `search.SubResults(fragment, positions, window)` returns one sub-result per section holding a position, in document order: anchor ID, heading text, URL with `#` and the anchor ID, and an excerpt chosen as in TSURI-009.12 within the section. Positions before the first heading anchor produce no sub-result. | Tsuri |

### Weighted selection

`MakeWeightedExcerpt(f *format.Fragment, positions []uint32, weights []float64, window int) Excerpt` selects the earliest window with the greatest sum of distinct-position weights. Duplicate positions use their maximum weight. Weights are aligned with the input positions before sorting. Nil weights give unit weights for compatibility; a non-nil slice of a different length, negative weight or non-finite weight gives an empty excerpt (and no weighted sub-results). Zero weights remain highlightable but do not affect window selection. Positions outside the fragment or section are ignored. Default length, clipping, text, emoji tokens and byte/UTF-16 ranges follow TSURI-009.12–14.

`WeightedSubResults(f *format.Fragment, positions []uint32, weights []float64, window int) []SubResult` applies weighted selection independently within each heading section. `Result.Excerpt(f *format.Fragment, window int) Excerpt` uses the result positions and weights for native callers. Browser `data()` uses both weighted helpers. The existing `MakeExcerpt` and `SubResults` APIs retain unit-weight selection.

For a three-token window, position 1 with heading weight 168 beats body positions 6, 7 and 8 with weight 24 each. Weight 48 at position 1 ties positions 6 and 7 with weight 24 each; the window starting at 0 wins.

Reference: Pagefind v1.5.2, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, `pagefind_web_js/lib/excerpt.ts`, `calculate_excerpt_region`, sums `balanced_score` in a sliding window. Tsuri uses the maximum counted effective weight per position and the earliest tied start; Pagefind accumulates location scores and chooses a tied-region midpoint.

## Filters and sorts

`search.Request{Text, Profile, Filters, Sort, Facets}` is passed to `Engine.Query`, which returns `Response{Results, Facets}`. `Engine.Search(ctx, text, profile)` is `Query` with only text and profile.

| ID | Requirement | Basis |
|---|---|---|
| TSURI-009.16 | A document's fields are its metadata (`key → value`), filters (`field → set of values`) and sorts (`field → typed value`), taken from `Extraction.Fields` (TSURI-002.12). Field names and values are non-empty UTF-8 without U+0000. Metadata and filters are stored in the fragment; sort values in the document values. Fields are covered by the search fingerprint. | Tsuri |
| TSURI-009.17 | A sort value has type `number` or `string`. A number is held as the canonical text of a finite IEEE 754 double: Go `strconv.FormatFloat(v, 'g', -1, 64)`, with `-0` written as `0`. While any live document has a sort field, every document's value for it must have the same type; an update that gives a field a second type fails with `sort_type_conflict` and builds nothing. A field's type is free again once no live document has it. The manifest lists each live sort field and its type. | Tsuri |
| TSURI-009.18 | `Filter{Field, Any, All, None}` selects documents whose values for `Field` include at least one of `Any` (when `Any` is non-empty), every value of `All`, and none of `None`. A request's filters all apply (AND). An unknown field or value is a value no document has. | source-derived |
| TSURI-009.19 | With words, filters remove documents from the matches; scores and positions are unchanged. With no remaining words (TSURI-009.3) and at least one non-empty `Any` or `All`, the results are the documents that pass the filters, with score 0 and no positions. With no remaining words and no `Any` or `All`, there are no results: negation alone never selects the whole index. | Tsuri |
| TSURI-009.20 | Filter memberships are stored per language profile in filter leaves, keyed `field U+0000 value` and routed by a directory like postings. A filtered query loads only the leaves of the keys its filters name. A profile in which no document has a term has no language root (TSURI-006), so it has no filter tree and none of its documents is selected. | Tsuri |
| TSURI-009.21 | `Sort{Field, Descending}` orders results by the field's value: numbers numerically, strings by UTF-8 bytes, ascending unless `Descending`. Documents without the field follow all documents with it, in either direction. Equal values, and documents without the field, are ordered by document ID ascending. Without a sort, TSURI-009.11 applies. | Tsuri, from SPEC §6 |
| TSURI-009.22 | When `Facets` is true, `Response.Facets` gives, for every filter field and value in the profile, the number of results that have it, including zero counts. This loads every filter leaf of the profile. `Engine.FilterValues(ctx, profile)` gives each field and value with its count over all live documents of the profile. | source-derived |
| TSURI-009.23 | A document removed or changed by an update contributes nothing to the new generation's filter leaves, facet counts, negated filters or sort order (TSURI-008). | Tsuri |

## Query loading

| ID | Requirement | Basis |
|---|---|---|
| TSURI-009.24 | Matching reads validated typed posting runs without building an expanded decoded-postings slice. Counted occurrences use sorted unique position storage; exact-term documents may use disjoint capacity-limited views of one term-local array. Run-local position deltas, surfaces, variant flags and weights retain their existing meaning. | Tsuri |
| TSURI-009.25 | Text queries apply sparse filter predicates after complete matching and exact DF calculation, before loading candidate document values. Filter-only queries apply every predicate to the positive sparse candidate set before loading values. Only surviving IDs require value lookup; a shared values leaf may also contain excluded IDs. Counts, scores, positions, facets and ordering are unchanged. Loaded objects retain descriptor and contextual validation, request-atomic cache admission and snapshot checks. | Tsuri |

Queries do not validate values in unneeded leaves. Whole-generation validation remains the responsibility of `Verify`.

Materialised results own their position and effective-weight slices independently of cached postings, other results and later queries (**TSURI-009.26**). Each slice has length and capacity equal to the distinct matching-position count. Unfiltered results may share request-owned backing arrays through disjoint capacity-limited views; mutation or append must never affect another result or query. Filtered requests allocate occurrence storage only for passing documents. Positions remain ascending, paired to their maximum effective weights. This storage rule leaves scores, filters, sorts, counts, cancellation and lazy loading unchanged; it is not a process-memory bound. Ranking may borrow single-unit position scratch until materialisation; public results still copy it. Result and candidate storage is sized from the matched-document count, independently of the largest document ID. A request without filters creates no per-document filter predicate. While loading sorted candidate IDs, a query may retain one validated query-values leaf and advance through its rows. It must release that leaf before routing outside its range or ending the operation, check cancellation and request ownership between rows, and reject missing rows without returning partial results. This borrowed leaf counts as active query scratch even if the decoded cache evicts it.

## Optional engine result pages

`Request.Page` is independent of preview display pagination. A nil page returns all compact matches. An explicit page uses a zero-based non-negative offset and a limit from 1 to 1000; limit 0 means 20. Invalid bounds fail before matching. `Response.Total` counts all filtered matches, including when the offset is past the end. Facets count all filtered matches, not just the page. Selection follows the requested typed sort or relevance order and document-ID ties. A worst-first heap retains at most `offset + limit` candidates, capped by profile document count. Only selected matches receive owned position/weight result arrays; the engine must not build complete occurrence results and then slice them. Matching and scoring still scan all matches; this bounds candidate/result storage, not the entire query working set. Publication-date descending order uses an explicitly indexed numeric sort field; no document-ID or index-update-time inference is permitted.

## Candidate field matching

V5 clause matching routes each clause separately through each field root. Phrase positions are compared only inside one field; positions from title and body cannot complete one phrase. Exact and prefix clauses retain the existing linguistic and hot-block rules. The staged matcher returns field-labelled hit units and field-local document lengths, without fetching query values, fragment references or fragments. Missing or corrupt dependencies fail with no completed field output. Empty-vocabulary fields require no postings fetch.

For candidate field ranking, a document must satisfy every parsed clause, but distinct clauses may match distinct fields. Each field/clauses pair is scored with the existing BM25 formula using that field's document count, total words and local lengths; phrase units remain conjunctive within the field. The document score is the sum of these matching field scores over all clauses. Returned locations preserve field identity, local word count, positions and aligned weights. Equal positions from different fields are not deduplicated together. This is the explicit candidate relevance rule; independent numeric vectors are required before query integration. It does not use language-body lengths to normalise title or metadata scores.

The candidate shared query coordinator consumes these field clauses and retains existing filters, typed sort ordering, facets, document-ID ties and exact-total engine pages. Results include owned field-labelled locations and no eager URL. The public v5 reader uses this coordinator with validated field manifests and generation-bound lazy references. Explicit pages retain field-local ranking scratch until selection. Before page selection, candidates have no materialised `FieldLocation` position/weight arrays or duplicate body occurrence arrays. Only selected results receive owned field locations and legacy body arrays; an unpaged query materialises every returned match. Matching/scoring scratch can still grow with the match count. Allocation measurements must distinguish that scratch from public result storage.

Field references name sorted unique known fields, local word counts and strictly increasing positions with aligned finite non-negative weights. Resolution checks each field's document membership and exact length against that field's URL-free stats shard before accepting the reference. Body-only legacy references reject field locations. A title-only reference need not claim a body length; lazy page values supply it. A reference with body locations must agree with the body length and legacy body positions/weights. Failed length validation returns no result and cannot cache a forged reference as successful.

`search.FieldDisplays` derives only matched fields from the lazily loaded fragment: body uses its stored text/spans, title uses non-empty metadata title before fragment title, and `meta:<name>` uses the matching metadata value. Plain-text field tokenisation preserves literal markup and local coordinates. Field display has independently owned text/spans; missing values, mismatched lengths or out-of-range positions fail with no partial field display. This helper does not fetch page data itself or imply browser rendering support.

Whole-generation field verification walks every field stats and postings tree, including unused and empty-vocabulary fields. It checks declared field document/word totals, unique membership in the parent profile, body stats equality with page lengths, postings lengths against field stats and exact hot-wrapper DF. Every fragment must reconstruct the same field-local display length (including empty title/metadata); absent metadata cannot have field membership. Failed verification returns no closure and admits no new cache objects. The public v5 reader admits validated field manifests. Native end-to-end checks cover `Open`, field queries, title-only lazy data, display derivation and `Verify`. Non-dry publication verifies the complete field closure before issuing a verified receipt. Disposable-host recovery, rollback, retention/expiry and full-export checks cover v5 fields. Browser lazy data returns sorted field-labelled excerpts and UTF-16 highlights for matched fields; no field display enters initial results. The legacy body excerpt and heading sub-results remain available. Effective metadata title precedes the supplied title in the display label. Invalid field display derivation fails the entire data operation. Preview renders each matched field with an explicit field label and escaped text; title-only hits highlight title coordinates without inventing body matches. Browser rendering requires separate end-to-end checks.

## Acceptance

| Scenario | Check |
|---|---|
| SC-027 | A reviewed corpus with metadata, filters and number and string sorts gives the reviewed results for any/all/none filters with and without words, filter-only and negation-only requests, sorts in both directions with missing values, facet and whole-profile counts, and loads only the named filter leaves. After an update that edits one page's filters and sorts and removes another, results, counts and order equal the reviewed post-update expectations and those of a full rebuild. A second sort type for a live field fails with `sort_type_conflict`. |
| SC-021 | A reviewed corpus of surface/stem collisions, diacritic variants and compound parts gives the reviewed documents for exact, prefix and quoted queries, the reviewed phrase eligibility, exact matches ranked above prefix-only matches, and highlights on the reviewed surfaces. |

Excerpt and sub-result selection, ellipses and UTF-16 offsets are also covered by unit tests with reviewed expectations; browser rendering is SC-004.
