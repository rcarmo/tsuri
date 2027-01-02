---
title: Tsuri
brand: Tsuri
subtitle: A static-site search engine compiled into content-addressed trees
kind: Architecture book
sections: continuous
edition: Draft 0.1 · January 2027
audience: Engineers building static search, index formats and browser runtimes
description: HTML and JSON Lines records compiled into immutable Format Major 3 objects, incremental rebuilds by leaf splicing, and one synchronous Go query core for native programs and a Web Worker.
---

<!-- summary -->

Tsuri compiles a static site into an index that needs no search server. Native Go programs and browsers share the query code. In the browser it runs as a synchronous WebAssembly reactor in a Web Worker. The writer analyses one document at a time, records term positions within each field and sorts occurrences on disk. It builds immutable, content-addressed B-trees from the sorted keys and encoded item sizes. The query core does no I/O. It returns a batch of distinct object requests and resumes once the host has fetched them in parallel. <!-- claims: T1 T2 T3 T4 -->

<h3>Findings</h3>

A single rename publishes a generation. The SHA-256 digest of the stored bytes names each manifest and index object. Client assets use a build ID. A three-state journal records preparation, object writes and head replacement so recovery selects either the parent or the candidate in full. [Publication and recovery](#publish) <!-- claims: T5 T6 -->

The hash used to cut a leaf depends only on the key, tree role and level. The writer also checks the size of the leaf and the next item. A small edit changes nearby cuts, but the writer can reuse clean leaves by descriptor without reading them. [Content-defined trees](#trees) <!-- claims: T7 T8 -->

Each language profile includes field word counts and canonical URL ranks. With per-document weights for chunked terms, eligible paged single-word queries can score from term leaves and read posting chunks only for the page requested. On R10k over loopback, Chromium took 308 to 508 milliseconds cold and 7.4 to 48.7 milliseconds warm for the top ten results with snippets. A warm repeat transferred no data. [The read path, wave by wave](#readpath) <!-- claims: T9 T10 T48 T49 -->

On R10k a one-word correction wrote 8 objects. Inserting three words wrote 373: every subsequent term in the field changed absolute position, invalidating its leaf. [Write amplification](#amplification) <!-- claims: T11 T12 -->

The browser core has no authority or network stack. An inline bootstrap of at most 4,096 bytes checks the client entry digest. The worker fetches only `head.json` and paths in digest form. The core validates each object before use. [Bootstrap and trust](#trust) <!-- claims: T13 T14 -->

<h3>Limits</h3>

Tsuri matches stems, accent-folded variants, prefixes, exact phrases and contiguous CJK characters. It has no edit-distance correction, proximity or slop operator, Boolean or field-scoped query syntax, vector search or concurrent or distributed indexing. <!-- claims: T15 -->

<!-- /summary -->

<!-- front -->

## Scope and reading order

The writer and both query hosts share one object format. Its layout determines how much data a site has to publish after an edit and how much the browser has to fetch to answer a query. [Sources and versions](#book-sources) lists the repository files cited here.

For changes to the public interfaces, start with the constraints in Part 1. Part 2 follows the data from extraction and linguistic analysis to Format Major 3 objects. It describes how the writer uses private state to update content-defined B-trees and publish them atomically.

Part 3 relates matching and BM25 ranking to browser costs: which objects a phrase or prefix query needs, when the worker fetches them and how many bytes it transfers. It also describes compact results, bootstrap checks and caching. Part 4 compares the cost of edits with the agreed resource budgets and sets out the limits of the design.

The resource budgets specify the reference sites. R10k has 10,000 pages and 19.88 million words. R5k (5,000 pages) is the checkpoint for build costs. The browser request comparisons use R1k (1,000 pages).

In diagrams, blue denotes code and processes, teal stores and trees, and violet documents and terms. Amber denotes admission and verification, green the network and other external effects, and rose refusals and faults.

<!-- /front -->

# Starting points

<!-- part id=part-start tier="Part 1" art=containment deck="Why a static site needs a compiled index, the invariants Tsuri enforces, and the surfaces it exposes." -->

## The problem

<!-- sec id=problem deck="A search index for a static site must be small to fetch, cheap to update and safe to serve from a cache." claims="T1 T16 T58" -->

On a static site the browser runs queries against files on a web host or content delivery network. A single-word query should transfer kilobytes of index data, well under a megabyte. Rewriting an object costs an upload and a cache miss, so editing one page in an archive of 10,000 should change only a small fraction of the index. The indexer also shares memory with the site generator on continuous integration machines. Loading the full corpus can exceed the container limit.

Splitting files by cumulative token count keeps transfers small on modest sites. On a large archive, inserting three words near the start of the alphabet can shift the boundaries of nearly every word file at the next deployment. Tsuri cuts B-tree leaves by content and processes one document at a time. A cached fingerprint of the extracted content saves the cost of analysing terms and encoding fragments for unchanged pages.

Indexing the 1,000-page reference site (R1k), Tsuri peaked at 106.6 MiB. Pagefind v1.5.2 exceeded a 750 MiB cgroup limit. In a 1,050 MiB cgroup it peaked at 806.0 MiB and finished in 4.77 seconds. [[readme:11-19]] [[browser-perf:15-18]]

On two cores, indexing R10k (10,000 pages) took 109.0 MiB of resident memory at peak. Correcting a typo on one page took 5.85 seconds and wrote 8 objects totalling 112.6 KB (0.07% of the public index). An update with no changes took 0.82 seconds and wrote nothing. The R5k build (5,000 pages, 9.91 million words) took 73.5 seconds and used 79.4 MiB of resident memory. [[readme:13-17]] [[readme:83-86]] [[budgets:9-17]]

## Tenets

<!-- sec id=tenets deck="One writer, one format, live documents only, and output that depends only on live inputs." claims="T2 T17 T18" -->

Tsuri supports a single writer and Format Major 3. Readers reject other major versions before decoding the payload. There is no compatibility code for older formats. Local writers take `flock` locks on both the state and index directories. The state, index, source and export directories have no defaults and must not overlap once symbolic links have been resolved. [[agents:35-39]]

For a given set of live documents, configuration and lineage, full and incremental builds produce identical bytes regardless of input order or worker count. The writer sorts collections, cuts trees deterministically and takes worker output in order. It uses canonical CBOR throughout. `tsuri check --deep` checks private state against the current head and manifest, then compares digests after rebuilding the collections without reusing clean leaves.

Deleting a document omits it from the next generation. The public index contains only live documents, with no tombstones, deletion logs or empty leaves. The writer quarantines the identifier in private state for as long as a retained manifest could refer to it.

For data read from disk or the network, Tsuri checks the digest, framing, schema, ranges and counts. For records encoded in the same process and digest-addressed entries in the locked private cache, header checks suffice, saving another call to `DecodeRecord`. Separate Go types in the tree package prevent callers from mixing trusted and untrusted items.

The writer limits memory use by spooling changed documents after the first 64 to scratch files. It also uses fixed buffers and scratch files for term occurrences, external sort runs, candidate records and 4 MiB publication batches. Memory for document summaries, identifier and URL maps and level-one tree entries still grows with the number of documents.

## Surfaces

<!-- sec id=surfaces deck="One Go module provides the library, the command line, the browser loader and the search component." claims="T3 T19 T59" -->

Tsuri is a pure Go module (`CGO_ENABLED=0`). Its external runtime dependencies are `golang.org/x/net/html` for HTML5 indexing and `golang.org/x/text` for Unicode normalisation on both hosts. The browser build links `analysis` (without the HTML parser), `format`, `tree`, `search` and `internal/browsercore` into `core.wasm`. Only native builds include `index`, `state`, `build`, `publish`, `client` and `web`. [[architecture:9-21]] [[architecture:59-67]]

The command-line indexer and verifier, native Go API, headless browser loader, `<tsuri-search>` component and local preview server all use the same Format Major 3 directory.

| Surface | Entry point | Host |
|---|---|---|
| Indexing | `tsuri update` with explicit state and index directories | Local writer |
| Native search | `search.Run` or a long-lived `search.Engine` | Go program |
| Browser search | `TsuriBootstrap.load` then `search` and `result.data()` | Web Worker |
| Search component | `tsuri-search` element | Page |
| Preview | `tsuri serve` | Local HTTP server |

`prepare` reads HTML pages or JSON Lines records as a stream. It skips analysis if the extraction fingerprint matches and stages candidate objects under `--state/staging` without changing `--index-dir`. To make them public, `publish` links the staged batches and atomically renames `head.json`. Use `update` to run both operations.

`check` validates `head.json`, the manifest, profile indexes and every reachable object. With `--deep` it also verifies private state and rebuilds collections without reusing clean leaves. Supply `--site` or `--records` to compare the extracted document count, URLs and fingerprints with the record cache.

`export` copies all verified files reachable from the live head to an empty directory and checks the copy. `gc` lists unreferenced public files and deletes them only with `--apply`. On success each command writes one JSON object to standard output and exits with status 0. Errors go to standard error as a JSON object, with status 2 for usage errors and 1 otherwise. [[cli:7-19]] [[build-deep:113-158]] [[cli-deep:10-63]]

Native Go, the worker and `<tsuri-search>` return identical rankings, totals and excerpts for a generation published by the command line, whether served locally or over a content delivery network. No conversion is necessary. `head.json` names a compatible client entry. Readers reject unknown format majors by code and `tsuri-bootstrap-v1` returns an upgrade error for unknown head schemas.

`<tsuri-search>` supports light and dark themes through CSS custom properties. It debounces typeahead requests and supports keyboard navigation (`ArrowUp`, `ArrowDown`, `Enter`, `Escape`), facet chips and `#anchor` sub-results. The optional `<dialog>` modal starts the bootstrap on pointer hover, focus or the Command-K or Control-K shortcut.

Native Go callers can run a single query with `search.Run` or reuse a `search.Engine`. JavaScript `search()` defaults to `prefix: "auto"` and `limit: 20`. [[browser:5-14]] [[browser-perf:48-50]]

The writer takes explicit state and index paths, a lineage and `--metadata` field names. Changing `--metadata` or the minor format version requires `--complete` input to account for pages omitted from a partial update. Readers can select profiles, pagination, filters, facets, sort field and prefix mode per request.

# Indexing machinery

<!-- part id=part-index tier="Part 2" art=commit deck="Extraction, analysis, the object format, content-defined trees, private state, incremental preparation and atomic publication." -->

## Extraction

<!-- sec id=extraction deck="HTML becomes display text with weighted tokens, anchors and typed fields; attributes provide author controls." claims="T20 T21 T60 T61" -->

The extractor rejects UTF-8 HTML documents larger than 8 MiB with `ErrDocumentTooLarge` before parsing. For each page it produces display text, weighted tokens with byte offsets and positions, anchors for headings and other elements, and typed fields.

`data-tsuri-body` marks a content root. The outermost mark applies. Marks in excluded subtrees have no effect. Without an eligible mark the extractor uses `<body>` or, failing that, the document node.

The extractor ignores text, tokens and anchors in `head`, `style`, `script`, `noscript`, `label`, `form`, `svg`, `footer`, `nav`, `iframe` and `template`. Any value of `data-tsuri-ignore` excludes a subtree. Each `data-tsuri-` attribute has a `data-pagefind-` alias. On the same element the Tsuri spelling takes precedence. [[extraction:16-33]]

![Indexing pipeline](figures/pipeline.json "schematic · architecture")

**Unchanged pages still need extraction.** The writer checks each fingerprint before analysing terms, encoding fragments or sorting occurrences.

A 16-bit style word stores each rune's weight and origin. Temporary storage for styles, including unused slice capacity, cannot exceed four bytes per rune plus 1,024 bytes.

The extractor trims spaces and collapses runs of Unicode `White_Space` (including U+00A0) to one U+0020. It removes U+200B, U+2060 and U+FEFF without splitting tokens, but retains U+200C and U+200D for emoji and scripts that need joiners. Adjacent inline elements run together (`in<span>line</span>` forms one token). Block elements, `br` and `img` insert boundaries. Table headers and rows count as blocks to keep adjacent cells separate. [[extraction:22-27]] [[extraction:38-50]]

Body text has weight 24. Headings `h1` to `h6` have weights 168, 144, 120, 96, 72 and 48 unless an enclosing `data-tsuri-weight` overrides them. The extractor limits the factor to the range 0 to 10 and multiplies by 24. Positive factors give at least 1, invalid values 24. Zero or negative factors give 0 without preventing indexing or highlighting. `data-tsuri-index-attrs` inserts the named attribute values before the content, with the enclosing weight and `attribute` origin. Unlisted attributes (including `img` `alt`) contribute nothing.

A display token is a maximal space-free run containing at least one Unicode letter, number, mark or other symbol (`So`). Its first such rune sets the weight and origin. Punctuation alone stays in the text but takes no position, so phrases can span it. Each Han ideograph, Hiragana or Katakana character (including `々`, `ー` and `ｰ`) forms a token with its trailing combining marks. CJK and fullwidth punctuation delimit these tokens.

Within a content root, the first eligible element with a given non-empty `id` defines an anchor. The extractor strips whitespace and ignores identifiers containing U+0000. `start_position` and `end_position` identify the first tokens starting inside and after the element respectively. They coincide for an empty token range. [[extraction:26-33]] [[analysis:19-19]]

The extractor reads `meta`, `filter` and `sort` attributes in document order, including those outside the content root or in ignored subtrees. A bare `name` takes the normalised descendant text as its value. In `name:value` the first colon separates the parts. The extractor trims Unicode whitespace from both and discards empty strings and values containing U+0000. Filters collect a sorted set of values. Metadata and sort fields retain the first non-empty value.

After trimming, `sortValue` treats a value as numeric only if it matches the ASCII pattern `-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?` and `ParseFloat` returns a finite IEEE 754 double. The canonical form uses `strconv.FormatFloat(v, 'g', -1, 64)` and maps `-0` to `0`. A leading plus, internal whitespace, incomplete decimals or exponents and non-ASCII digits give strings, as does untrimmed whitespace in a caller-supplied `Extraction`.

Titles take precedence in this order: `data-tsuri-meta="title:..."`, an explicit record title, `<title>`, the first non-empty `<h1>` anchor and the URL. Without a `title` metadata attribute, the extractor leaves `Fields.Meta["title"]` unset for the caller. [[extraction:33-48]] [[fields:3-7]]

## Analysis

<!-- sec id=analysis deck="Eleven stemmers, accent variants, compound parts and emoji share one position space per field." claims="T22 T23 T62 T63" -->

The lower-case primary BCP 47 subtag of `<html lang>` selects the language profile used to derive retrieval terms. Missing tags default to `unknown`. Norwegian `nb` and `nn` map to `no`. Chinese, Japanese and Korean have separate profiles without stemming. Unsupported tags use `unknown`, which normalises to NFC, folds case, strips non-spacing marks in NFD and maps Greek final sigma (`ς`) to sigma (`σ`). [[analysis:5-22]]

| Profile | Key derivation |
|---|---|
| `en` | Fold accents (NFD, remove marks, NFC), then stem with Snowball `english` to produce one key. |
| `pt` | Restore accents on `-coes`, `-cao`, `-oes`, `-aes`, `-ao` endings. Map `-ões`, `-ães`, `-ãos` to `-ão`, stem and fold. Add a variant if folding before stemming gives a different key. |
| `de es fr it nl sv no da fi` | Stem the lower-case NFC form and fold the stem. Add a variant if folding first gives a different stem (`Bücher` and `bucher`). |
| `zh ja ko` | No stemming. NFC, folding, per-character CJK tokens. |
| `unknown` | No stemming. NFC, case folding, mark removal, final-sigma folding. |

English folds first because diacritics occur mainly in loanwords. Elsewhere accents affect suffixes. The other ten Snowball profiles add the stem of the folded spelling as a `variant` at the same position if it differs. Both spellings match, but reliance on a variant in document or query halves the occurrence factor. [[analysis:9-15]] [[query:48-48]]

The primary `word` stem, any `variant` and all `compound` parts share a position. The analyser splits at non-word runs and transitions such as `camelCase` or `HTTPServer`. The analyser divides the weight among retained multi-rune parts (minimum 1 if positive). At the same position `emoji` terms retain full weight: these are UAX #29 extended grapheme clusters starting with `So` or a regional indicator.

Lower-case ASCII letters and digits alone need no compound or emoji scan. A 64-slot direct-mapped cache stores `(text, weight)` pairs for the duration of a document. `AnalyseQuery` applies the same rules to queries.

Each field counts positions separately: `body` has index 0 and weight 24, `title` index 1 and weight 48, and configured `--metadata` fields start at index 2 with weight 24. A profile has one `Terms` B-tree keyed by `retrievalKey U+0000 fieldIndex`. Exact and prefix lookups can therefore cover all fields in one wave, but phrases cannot cross fields. Only the highest-scoring occurrence at each `(doc, field, position)` counts. [[fields:3-7]]

## The object format

<!-- sec id=format deck="Ten object kinds in one deterministic envelope; one mutable head names an immutable generation." claims="T24 T25 T64 T65" -->

Each public `.cbor.gz` record consists of one gzip member (`OS = 255`, level 6) containing RFC 8949 deterministic CBOR `["tsuri", 3, 0, kind, payload]`. In the descriptor `[kind, digest, storedSize, decodedSize]`, `digest` is the SHA-256 digest of the compressed bytes. Size limits are 8 MiB stored and 16 MiB decoded.

`DecodeRecord` checks the descriptor, size limits, stored length and SHA-256 digest, then decompresses one gzip member with a size limit and CRC check. It checks the five-element envelope, including `major == 3` and the object kind, before reading the payload. [[encoding:176-198]] [[envelope:41-76]]

TSURI-005 specifies a CBOR round trip. The decoder instead flags non-canonical arguments during an allocation-free schema check. It checks `minor` before allocating row slices, then validates structure and parent context. [[format:9]] [[record-codec:151-194]] [[encoding:199-233]]

Records go under `manifests/` or `objects/`. Only `head.json` can change. It names the active manifest, profile descriptors and verified client entry. On R10k it occupied 620 bytes of the 4 KiB allowance. [[architecture:23-35]] [[format:5-8]] [[budgets:21-28]]

Object kinds run from 1 to 10 and tree roles from 1 to 6. Private `.tsuri` files use a separate binary format. [[format:11-26]]

| Kind | Role | Contents |
|---|---|---|
| 1 Manifest | none | Lineage, revision, analyser and ranking versions, client assets, profile references; 210 bytes on R10k |
| 2 ProfileIndex | none | One language: tree roots, field statistics, document columns |
| 3 Node | 1-6 | Internal B-tree node: role, level, child entries |
| 4 TermLeaf | 1 terms | Front-coded terms with inline postings or chunked summaries |
| 5 PostingChunk | 2 postings | Overflow postings for one high-frequency term |
| 6 FilterLeaf | 3 filters | Filter rows: field, value, count, inline docs or members root |
| 7 MemberChunk | 4 members | Overflow document identifiers for large filter sets; inline limit 4 KiB |
| 8 SortLeaf | 5 sorts | Typed sort rows, number tag 0 or string tag 1 |
| 9 Fragment | none | One page: URL, title, display text, token spans, anchors, metadata, filters |
| 10 PageLeaf | 6 pages | Document identifier deltas to 32-byte fragment digests and sizes |

![Object graph](figures/objects.json "schematic · format")

**Only the head changes in place.** Readers follow digests through the manifest and profile index to reach the other objects in a generation.

A single-language query loads one `ProfileIndex` (limit 128 KiB). On R10k English took 54.1 KiB compressed for 7,062 pages, Portuguese 23.4 KiB for 2,938.

`ProfileIndex` includes the roots of `Terms`, `Filters`, `Sorts` and `Pages`, per-field statistics and parallel columns of delta-coded `DocDeltas`, canonical URL ranks (`URLRanks`, `0..N-1`) and row-major `FieldWords` (`docCount * fieldCount`). BM25 can use field lengths and break ties without fetching anything else.

The 32-byte `Fragment` digests occupy separate `PageLeaf` objects (4 KiB decoded target, 3.0 KiB compressed median). Only snippet requests read them, so `search()` saves a lookup. [[index-layout:11-12]] [[budgets:28-28]]

A `TermLeaf` (20 KiB decoded target, 6.0 KiB compressed median) stores the analyser and profile once. The field takes one byte and document frequency 32 bits. Front coding stores a shared prefix length in bytes at a UTF-8 rune boundary, then the suffix. Each inline term or `PostingChunk` has a dictionary of surface forms that differ from the key (`0` denotes `Term.Key`). Runs of occurrences share a weight, flags and surface index and store positions as deltas. Postings omit word counts.

Above the 24 KiB decoded inline limit, postings go into a `RolePostings` tree. The leaf retains `SummaryDocs`, `SummaryPrimary` and `SummaryVariant` on the `Term` row. Eligible paged single-word queries can then score all documents from `TermLeaf` alone.

A `Fragment` contains one page. For ten results scattered across the site this cost 89.8 KiB in 10 requests. Bundling pages in pairs cost 176.8 KiB and in groups of four 349.3 KiB, for a saving of less than 2.6% on disk. Token spans stored as `[SpanGaps, SpanLens]` varints allow highlighting without tokenising the text again. [[index-layout:9-16]]

## Content-defined trees

<!-- sec id=trees deck="Each key hashes independently of offset while cuts respect leaf size bounds, keeping edits local so clean leaves splice unread." claims="T7 T8 T26 T66" -->

All six collections use the same deterministic B-tree algorithm, `tsuri-cdc-3`. `tree.Hash` hashes `"tsuri-cdc-3"`, a role byte, a level byte and the canonical CBOR key. For `RoleTerms` and `RoleFilters` the key consists of a text header and UTF-8 bytes. Identifier keys use an unsigned integer header. The first four bytes of SHA-256 give a big-endian `uint32`. Text keys must be valid UTF-8 with exactly one U+0000 separator, neither first nor last. Construction fails on zero-size items, duplicate keys or keys out of order. [[chunker:76-88]] [[chunker:117-158]]

The hash is independent of the item's offset. The writer makes no probabilistic cut below `Min` canonical bytes and closes the leaf before an item would exceed `Max`. At or above `Min`, it cuts after an item of at least `Target - Min` bytes, or a smaller item if `hash < (2^32 * itemSize) / (Target - Min)`. Scaling by `itemSize / (Target - Min)` keeps sizes near the target for leaves with many small items or a few large ones, without guaranteeing an exact mean. Beyond a shared cut in the unchanged suffix, parent and edited streams have identical boundaries. [[chunker:160-202]]

![Content-defined cuts and splicing](figures/trees.json "schematic · trees")

**A change in size need not shift every subsequent cut.** Once boundaries coincide, the writer can splice clean parent leaves into the new generation without reading them.

| Collection | Target | Minimum | Maximum |
|---|---:|---:|---:|
| TermLeaf | 20 KiB | 6 KiB | 64 KiB |
| PageLeaf | 4 KiB | 1 KiB | 16 KiB |
| Internal node | 16 KiB | 4 KiB | 64 KiB |
| Posting, filter, member, sort leaves | 64 KiB | 16 KiB | 256 KiB |

Embedding the root in its parent saves a fetch for small collections. The encoded entries must fit in 64 KiB for `RoleTerms` or 4 KiB for other roles. Trees have at most eight levels. Verification rejects a root with more levels than its item count warrants.

The builder checks key order and uniqueness as items arrive. Up to four workers encode and gzip dirty leaves (one for `RolePostings`). A reorder buffer preserves output order, so worker count can change elapsed time without changing the bytes. The builder releases completed subtrees immediately, keeping only level-one `Entry` descriptors in memory.

A new leaf can reuse its parent `Entry` descriptor if no item is dirty and `DirtyRange` finds no deletion in `[Low, High]`. The parent must match `[Low, High, Count]` and the file in `--index-dir` must exist at the recorded `StoredSize`.

`BuildSplicedStream` signals an empty leaf buffer to the callback in `mergeParentProfileTerms`. Once earlier terms are exhausted, the callback can splice a parent leaf unread if its object exists and no update is pending at or before its low key. It also rules out a splice for any dirty key after the preceding leaf's high key and up to and including the following leaf's high key. A missing neighbour leaves that end unbounded. [[stream:105-107,279-305]] [[terms-merge:140-159,197-218]] [[trust:17-17]] [[architecture:44-44]] [[incremental:20-24]]

## Private state

<!-- sec id=state deck="Private state stores fingerprints, packed field keys and quarantined identifiers that the public index omits." claims="T27 T28 T67" -->

Keep private state outside all served roots. The writer uses `os.Root` (0700 directories, 0600 files) and settles the journal each time it takes the `flock` lock. Sharing `--state` across hosts requires POSIX `flock` semantics. [[trust:16-16]] [[fs-trust:5-11]]

| File | Contents |
|---|---|
| `root.json` | Committed lineage, revision, analyser, metadata configuration, live manifest descriptor, `head_tag`, retained manifests |
| `ids.bin` | Next `uint32` identifier counter; quarantined `(DocID, SourceKey, ReleasedRevision)` triples |
| `records.bin` | Deflate-compressed record cache, front-coded term dictionary, per-document records |
| `candidate.*`, `plan.json` | Prepared candidate state awaiting publication |
| `staging/` | Newly encoded public objects awaiting link into `--index-dir` |
| `journal.json` | Three-state crash recovery journal |

The writer stores each public `.cbor.gz` object once in `--index-dir`, with no copy in `--state`. To update a state file atomically it writes a temporary file, calls `fsync` and renames the file. On opening it, decoders check magic bytes, version headers, record lengths and bounds. [[incremental:5-18]]

For each live document `records.bin` stores its `SourceKey`, `DocID`, `URL`, language profile, 32-byte fingerprint, `Fragment` descriptor, `FieldWords`, filters and sorts. Delta-coded indices refer to a shared, front-coded dictionary of retrieval keys. To detect no-op updates, `ReadRecordsLight` skips the packed field keys. Selective reads unpack them only for changed or removed documents. Full reads expand all records. On R10k private state occupied 13.68 MiB (9.0% of the public index).

The writer computes each fingerprint as a streaming SHA-256 digest of canonical CBOR. It includes the analyser version, configuration, URL, title and `Extraction` (`DisplayText`, tokens, anchors and fields). The command line parses HTML files or JSON Lines records as they arrive and passes the extracted data to `PrepareStream` for hashing. A Go caller can supply an `Extraction` directly.

With the same configuration, a match on both URL and fingerprint lets the writer discard the extraction without analysing terms, encoding a fragment or writing scratch data. Changing HTML whitespace can leave the extraction intact. Changing the weight or origin of a token requires fresh analysis. [[cli-input:140-157]] [[cli-input:203-228]] [[cli-input:432-463]] [[incremental:20-23]]

The writer assigns `uint32` identifiers deterministically. On deletion it quarantines `(DocID, SourceKey, ReleasedRevision)` in `ids.bin` while any retained manifest has `revision < ReleasedRevision`. A returning `SourceKey` reclaims its identifier during quarantine. Once all retained manifests reach `ReleasedRevision`, the writer assigns free identifiers in ascending order to documents in `SourceKey` byte order before advancing `Next`. An identifier in both the live and quarantine sets indicates corrupt state and causes the operation to fail. [[deletion:3-7]]

## Incremental preparation

<!-- sec id=prepare deck="Changed documents dirty their old and new keys; clean parent leaves splice, unchanged chunks deduplicate, and no-ops exit without writes." claims="T29 T30 T68" -->

Under the state lock, `PrepareStream` reads one document at a time. The last change for each `SourceKey` takes precedence. With `--complete` the writer removes any live document missing from the input. Otherwise it adds or updates the named documents and removes only those specified by JSON Lines `{"remove": key}` records. A change to `--metadata` or the minor format version requires `--complete`.

Site scans skip hidden names and reject symbolic links and non-regular files. The scanner uses `os.SameFile` to detect replacement of a file as it opens it. A read or parse error stops the scan before any change to state, preventing deletions based on incomplete input. The writer keeps up to 64 changed extractions in memory and spools the rest to a deflate-compressed scratch file. [[cli:23-26]] [[cli-input:165-187]] [[incremental:20-24]]

If nothing changed, preparation returns `Unchanged: true` without writing to disk. Both `head.json` and `root.json` stay intact. On R10k this took 0.82 seconds and 44.7 MiB of resident memory.

Otherwise the writer uses `ids.bin` to allocate and quarantine identifiers. Before staging it checks sort types across all surviving and changed documents. Mixing numbers and strings for one field fails with `sort_type_conflict` and writes nothing. A field loses its type only when no live document has it. Up to four goroutines analyse changes, with results collected in deterministic order. [[budgets:11-19]] [[query:78-85]]

A first build or a change of configuration requires a bounded external sort of occurrences, spooled by profile, with a 32-way heap merge. An incremental build produces the same trees by assembling postings for changed documents and marking all their old and new keys dirty.

`mergeParentProfileTerms` joins the changes to the parent `Terms` tree in `--index-dir` in key order. It splices clean leaves by descriptor without reading them, combines surviving and new postings and drops empty terms. If at most four documents changed in a profile, a chunked term with unchanged `DocPosting` rows for those documents needs no traversal of its posting tree.

The writer reuses clean leaves in `Pages` on the same basis, using the affected `DocID` values. It rebuilds `Filters`, `Sorts`, `ProfileIndex` and `Manifest` from `CachedDoc` records each generation and discards duplicates by digest on output. Streaming `candidate.records.bin` to scratch frees packed `FieldKeys` before the external sort. Peak resident memory for a full R10k build was 109.0 MiB.

## Publication and recovery

<!-- sec id=publish deck="Objects land first, head.json renames last, and a three-state journal settles crashes to a complete generation." claims="T5 T6 T31 T69" -->

`publish.Publish` locks `--state` and checks that `root.json` and `candidate.*` still match `plan.json`. It then locks `--index-dir` and sets `journal.json` to `prepared`. The writer links staged objects and client assets into `--index-dir` in batches of up to 4 MiB or 512 files with file and directory `fsync` barriers. The final batch contains only the `Manifest`. The writer verifies every reachable object and client asset on disk before recording `objects-written`. `ReplaceHead` commits the generation by atomically renaming `head.json`.

Once the journal records `head-replaced`, `PromoteCandidate` renames `candidate.*` over `root.json`, `ids.bin` and `records.bin` and clears staging and the journal. Readers can use the new `head.json` during promotion. On each acquisition of the state lock, `Settle` compares the digest of `head.json` with `journal.HeadTag` in all phases (`prepared`, `objects-written`, `head-replaced`). A match or phase `head-replaced` triggers idempotent promotion and clears the journal. Otherwise `root.json` and the parent generation stay intact. Uncommitted staging can be discarded. `DiscardCandidate` refuses to remove a candidate with a live `HeadTag`. [[incremental:27-34]]

![Publication journal](figures/publish.json "schematic · publication")

**The head rename determines which generation to recover.** All objects must be in place before the switch.

Serve `manifests/`, `objects/` and `client/` with `Cache-Control: public, max-age=31536000, immutable`. For `.cbor.gz` omit `Content-Encoding` so hashes cover stored bytes. Serve `head.json` with `Cache-Control: no-cache, must-revalidate` but no `Last-Modified` to support sub-second updates.

Use `rsync` twice: immutable files, then `head.json`. Retain at least two generations for active reads. `web.Handler` serves regular files only, rejecting hidden paths and symlinks. [[cli:23-27]] [[fs-trust:5-11]]

`publish.GC` cannot run while `journal.json` records a pending publication. It retains the newest `--keep N` committed manifests (default 2, minimum 1) and explicitly pinned manifests. By default it follows their references and reports unreferenced public files. Only `--apply` deletes them and prunes expired `ids.bin` quarantines. Neither `head.json` nor `--state/staging` changes.

`tsuri check --deep` verifies `head.json` and the live manifest against private state and decodes each cached document's `Fragment`. It compares digests after rebuilding `Terms`, `Filters`, `Sorts`, `Pages`, `ProfileIndex` and `Manifest` from `records.bin` and live `Terms` without leaf reuse. With `--site` or `--records` it compares extracted document counts, URLs and fingerprints with `records.bin` without rebuilding postings from source tokens. [[deletion:8-13]] [[build-deep:28-98]] [[build-deep:113-197]] [[cli-deep:10-63]]

# Queries inside

<!-- part id=part-query tier="Part 3" art=host deck="Clause semantics, per-field ranking, phrases and prefixes, need waves, the read path priced in waves and bytes, compact results, trust, the worker, and cold against warm reads." -->

## Clause semantics

<!-- sec id=clauses deck="Every clause must match, each clause matches inside a single field, and phrase words require adjacent token slots." claims="T32 T33 T70 T71" -->

The parser splits on Unicode `White_Space` and CJK delimiters. Each `"` starts or ends a phrase. An unclosed phrase extends to the end of the query. The parser discards words that yield no terms and empty phrases, and treats a one-word phrase as a plain word.

All unquoted words must match, in any order and at any distance. Separate clauses may match in different fields, but a phrase must match in full in one field. Fields with `TotalWords == 0` need no `Terms` lookups. [[syntax-code:50-77]] [[syntax-code:102-133]] [[query:124-128]]

The engine intersects sorted `DocID` lists before allocating scores or positions. Scratch space therefore depends on the number of matches, regardless of the largest `DocID`. The initial candidates come from the clause with the smallest upper bound on the union across fields. The engine tests the other clauses against those candidates, but computes inverse document frequency using each unit's full document frequency before intersection.

Each `fieldMatcher` handles one `(clause, field)` pair. Matchers share request waves. Each clause counts once per matching document, regardless of the number of matching fields. [[query:5-18]]

After matching, the engine applies sparse filters before loading sort rows. It reads only `SortLeaf` intervals for surviving `DocID` values. Within a field it combines `Any`, `All` and `None`. All fields must pass. An unknown field or value has an empty membership set.

Filtering a word query preserves the scores and positions of surviving documents. Without query words, at least one non-empty `Any` or `All` is necessary. Matches then have score 0 and no positions. Negation alone returns nothing.

`Facets` scans the profile's `Filters` tree and counts the entire filtered set before pagination, including values with no matches. `FilterValues` reads row headers without opening `MemberChunk` objects. A count above the profile's document count or at odds with traversal fails as `inconsistent`.

Sort order is numeric (`number`) or by UTF-8 bytes (`string`). Missing values come last in either direction. For equal or missing values and unknown sort fields, ties break in profile request order, then by canonical URL rank (`URLRanks`) and ascending `DocID`. [[selection-code:198-251]] [[query:89-94]] [[selection-code:259-284]] [[selection-code:432-447]] [[ranking:24-32]] [[multi-code:285-320]]

## Ranking

<!-- sec id=ranking deck="Each field runs its own BM25 and the contributions sum; occurrence weights act as term frequency." claims="T9 T10 T34 T72" -->

`tsuri-ranking-v1` sums BM25 scores for each `(clause, matching field, query word)` using `K1 = 1.2`, `B = 0.75` and `BodyWeight = 24.0`. Effective term frequency is the sum of occurrence weights divided by 24. Body text and selected metadata count once, titles twice. Heading weights decrease from 7× for `h1` to 2× for `h6`. These weights enter BM25 before saturation.

Each `(doc, field, position)` contributes once. A non-variant (`1.0`) takes precedence over a variant (`0.5`), then the highest `weight * prefixFactor` wins. [[trees:21-25]] [[query:46-50]]

For a field with document count `N`, unit document frequency `df`, document field length `L` and mean length `avg`:

```
idf   = log1p((N - df + 0.5) / (df + 0.5))
score = idf * tf * (K1 + 1) / (tf + K1 * (1 - B + B * L / avg))
```

With `log1p` the score for a common word stays positive even when `df` exceeds `N / 2`. Phrases have no extra multiplier. Only occurrences in complete adjacent matches count towards each word's score. Conflicting field lengths for a document across postings, or a `NaN`, infinite or negative score, cause the query to fail as `inconsistent`. [[ranking:12-12]] [[ranking:273-292]]

The engine checks pagination before refreshing the snapshot or matching. `Offset` starts at zero and cannot be negative. `Limit` must be in `1..1000` (`0` selects `20`). With `Page == nil` the engine returns all matches.

A worst-first min-heap holds at most `Offset + Limit` candidates, capped at the profile's document count. Only returned hits need their own position and weight slices, with `len == cap` equal to the number of distinct positions. An offset past `Total` gives an empty slice but preserves the full `Total` and `Facets`.

Ties break in memory by profile request order, `URLRanks` and ascending `DocID`. For multiple profiles (`Request.Profiles`) the engine scores each using its own statistics, normalises by its maximum (`score / maxScore`), merges the results and sums `Total` and `Facets`. [[query:120-122]] [[multi-code:265-320]]

## Phrases, prefixes and CJK

<!-- sec id=phrases deck="Phrase candidates intersect before posting chunks open; prefixes match folded surfaces; CJK runs form adjacent phrases." claims="T35 T36 T73" -->

Phrase words must occupy consecutive positions (`p, p+1, …`) in one field. There is no slop parameter. Parts of a compound share a display token, so they cannot match consecutive words. A body phrase can span inline or block boundaries. All complete matches can contribute positions.

To limit reads for phrases with frequent words, `fieldMatcher` defers chunked terms and inline first words with more than 32 postings until it has read each word's `TermLeaf`. It intersects `SummaryDocs` across the phrase and uses `IDs` to open `PostingChunk` objects only for surviving `DocID` values. A word with no documents ends the search for that phrase immediately. [[query:37-42]] [[matching-code:460-469]] [[matching-code:625-658]]

Prefix expansion uses the folded first surface form, regardless of the stem. Trailing `*` characters specify an explicit prefix. Inside quotes the parser strips asterisks without expanding the word.

Automatic `Request.Prefix` modes apply only to unquoted, non-CJK words with at least two runes after folding. `last` expands the final word unless whitespace, a quote or CJK punctuation follows it. `auto` (the JavaScript default) does the same, but also tries a prefix for an earlier or terminated word if no field yields an exact match. `all` expands every eligible word.

Exact occurrences count at factor 1. Expansion includes keys starting with the prefix. A shorter key also qualifies if it is a proper rune prefix of the input and a folded surface starts with the full typed prefix. The factor for expanded matches is `prefixRunes / targetRunes`.

Besides exact lookups the reader fetches `TermLeaf` objects intersecting `[prefix, prefix + "\xff"]` and exact leaves for every proper rune prefix of length `>= 1`. It filters rows by field. With `auto`, fallback costs another wave only on an exact miss. [[syntax-code:78-98]] [[syntax-code:109-142]] [[query-code:402-438]] [[matching-code:260-289]] [[query:22-35]]

The parser treats an unspaced run of CJK characters (`Han`, `Hiragana`, `Katakana`) as one phrase. Chinese and Japanese queries can thus match exact character sequences without a dictionary. A single character counts as a word. CJK tokens skip automatic prefix expansion. Korean words separated by spaces follow the ordinary word rules.

## Need waves

<!-- sec id=waves deck="The core suspends with deduplicated object needs; the host fetches each wave in parallel." claims="T4 T37 T74 T75" -->

The core does no I/O. `QueryCursor` and `DataBatchCursor` return either a complete response or a wave of distinct requests (`[]Need`), each with a path, token and byte limit. The host fetches objects in parallel and supplies bytes or an error once per request. Other callers waiting for the same object use the decoded-object map.

Unexpected, duplicate, stale or mismatched responses fail immediately. Before any row is read, `DecodeRecord` checks the digest, gzip framing, canonical CBOR, envelope, schema and routing bounds set by the parent.

On R1k, cold startup took two waves (`head.json`, then six immutable assets). The measured `search()` calls took one to three waves. For snippets, `result.data()` fetched `PageLeaf` and `Fragment` objects in two more waves. [[browser-perf:28-35,50-51]]

With `CacheBytes > 0` the reader can spend bandwidth to save round trips. It prefetches remaining level-one `TermLeaf` jobs and up to 15 sibling leaves for a single profile or 7 for multiple profiles. For a single profile it can fetch level-one `FilterLeaf` entries in the first matcher wave. Routing `SortLeaf` waits until filtering determines which `DocID` values survive. Default fetch concurrency is 16 in native Go and 24 in the worker.

Browser snapshots expire after ten minutes (`ClientSnapshotLifetime`). If `head.json` has not changed, the reader renews the timestamp without fetching the `Manifest` again or clearing the cache. A new head clears cached objects and invalidates old `ResultReference` values with `inconsistent`. [[query-code:362-399]] [[query-code:670-700]] [[multi-code:180-190]] [[selection-code:432-447]] [[query:108-110]]

`DefaultCacheBytes` sets a 32 MiB limit for the least recently used (LRU) cache of decoded objects. Each entry costs `recordBytes + 512 + len(digest)` in this calculation, which excludes borrowed query scratch space and heap rounding. The engine uses oversize records without caching them. A negative `CacheBytes` disables retention and `0` selects 32 MiB.

During an operation `e.cache` holds new entries provisionally, evicting the oldest as needed to stay within `LimitBytes`. They enter the resident set only if `q.finish` succeeds. Failure, cancellation or replacement removes all pending entries for that operation without restoring earlier evictions.

`q.seen` tracks descriptors across evictions during a request. It rejects conflicting descriptors for the same digest before another fetch. [[objects:1-16]] [[objects:104-134]] [[objects:166-195]] [[objects:227-235]] [[query:104-110]]

A paged single-word clause can use score summaries if it yields one exact key (`Page != nil`, no prefix, compound or variant). The matcher reads `SummaryDocs`, `SummaryPrimary` and `SummaryVariant` from `TermLeaf`. It still scores every matching document, but selection retains at most `Offset + Limit` candidates.

For positions, `posJobs` uses `IDs` to fetch `PostingChunk` objects only for the winning `DocID` values. Reconstructed weights for each document must agree with the summary to within `1e-9`. Unpaged queries need positions for every hit and bypass summaries. [[matching-code:260-289]] [[matching-code:454-465]] [[query-code:441-518]] [[query-code:574-593]]

## The read path, wave by wave

<!-- sec id=readpath deck="In the R1k tests, bootstrap took two waves, search one to three and snippets two more. Transfer depends on the leaves and postings read." claims="T48 T50 T51 T52 T76" -->

Requests in one HTTP wave share a round trip. Each subsequent wave needs descriptors from the previous one, so cold latency depends chiefly on the number of waves, then on bytes transferred.

The R1k test used Chromium on a simulated wide-area link (25 milliseconds round trip, 20 megabits per second) with the earlier 299.2 KiB client (`en` and `pt`). All queries started with `[1, 6]` requests at bootstrap: one request, then six in parallel. Search needed `[1]` for `single_term` and `[3]` for an explicit `prefix` (`peend*`). Other queries needed `[1, 4]` for `common_word`, `[2, 5]` for both `two_words` and `exact_phrase`, and `[2, 1, 3]` for `filtered_sort`.

For two words, round trips alone took at least 50 milliseconds after bootstrap. Including transfer and decoding, search took 187.8 milliseconds. [[browser-perf:17-17]] [[browser-perf:24-35]]

Bootstrap revalidates `head.json` (620 bytes on R10k) with `no-cache`. It then fetches `tsuri.js`, `worker.js`, `wasm_exec.js`, `core.wasm`, the `Manifest` and the active `ProfileIndex` in parallel.

The current client with 11 stemmers and CJK support takes 362.1 KiB compressed, of which `core.wasm` accounts for 351.3 KiB. The extra 62.9 KiB in the core costs about 25 milliseconds at 20 megabits per second. The English `ProfileIndex` on R10k adds 54.1 KiB.

On the `SC-016` test of 10,000 synthetic pages the seven requests for cold bootstrap took 77.5 milliseconds at the median and 95.7 milliseconds at the 95th percentile. A modal `<tsuri-search>` defers all seven until hover, focus or a keyboard shortcut. [[browser-perf:17-17]] [[browser-runtime:20-28]] [[index-layout:11-11]] [[budgets:44-51]]

![Query waves](figures/waves.json "schematic · read path")

**Each dependent wave adds a round trip.** On R1k, bootstrap took two waves, search one to three and snippets two more.

On R1k the mid-frequency word took one `TermLeaf` wave (`[1]`), as did the explicit prefix (`[3]`). `auto` selects an eligible unterminated final word for expansion before reading the leaves. Chunked postings can require further reads. Other eligible words expand only on an exact miss.

The R1k common word (`[1, 4]`), conjunction (`[2, 5]`) and phrase (`[2, 5]`) required `TermLeaf` reads followed by `PostingChunk` reads for winners or candidates. For `filtered_sort` (`[2, 1, 3]`) the worker fetched `TermLeaf` and `FilterLeaf` together, then `SortLeaf` for surviving `DocID` values and `PostingChunk` objects for the winners.

Cold `search()` after bootstrap took 77.9 to 214.8 ms on R1k. Pagefind deferred WebAssembly and `.pf_meta` downloads until the first search. It took 325.5 to 564.0 ms (1.9 to 4.3 times as long per query). [[browser-perf:28-35]] [[query-code:402-438]]

Transfer depends on the keys matched and the size of their leaves and postings. Excluding static client files, a cold R10k query for a mid-frequency word with ten snippets took 236.6 KiB in 24 requests: 2 to open the index, 3 for the query (98.5 KiB) and 19 for page leaves and fragments (137.3 KiB).

With the same exclusions and up to ten snippets, a five-character prefix and an exact phrase (4 hits) each took 28 requests (268.9 and 493.1 KiB respectively). `"the"` took 40 requests and 576.4 KiB (452.5 KiB for the query), two words 41 and 605.7 KiB, filtering and sorting 42 and 658.5 KiB.

The ceilings in `resource-budgets.md` (280 to 700 KiB) exceed measured transfers by 6% to 19%, depending on the class. `SC-072` allows up to 7 dependent stages, 45 cold requests and 700 KiB per class, with no warm requests or bytes. [[budgets:30-42]] [[r10k-gate:122-128]]

Keeping `Fragment` digests in `PageLeaf` objects outside `ProfileIndex` costs an extra wave for cold snippets. Ten snippets on R1k took 14 to 18 requests and 90.3 to 170.2 KiB. Pagefind stores 12-character truncated hashes in `.pf_meta` and fetches snippets in one wave. On five of six R1k classes over the simulated link it took 73.3 to 104.2 milliseconds in 9 to 10 requests, compared with 152.3 to 207.0 milliseconds for Tsuri.

For `common_word`, Pagefind transferred 260.2 KiB and took 246.8 milliseconds. Tsuri transferred 90.3 KiB in 177.1 milliseconds. Including full 32-byte SHA-256 digests for 10,000 pages in `ProfileIndex` would add 320,000 bytes before encoding. With `Fragment` objects cached, Chromium took 2.7 to 12.8 milliseconds for ten excerpts. [[browser-perf:39-51]]

| Stage | R1k waves | Requests, measured | Bytes, measured |
|---|---:|---:|---:|
| Bootstrap | 2 | 7 | Current client 362.1 KiB; R10k English profile 54.1 KiB |
| Single word search | 1 | 3 query requests on R10k | 98.5 KiB query |
| Common word search | 2 | 18 query requests on R10k | 452.5 KiB query |
| Phrase search | 2 | 18 query requests on R10k | within 493.1 KiB total |
| Up to ten snippets | 2 | 14 to 18 on R1k; 8 to 20 on R10k | 90.3 to 170.2 KiB on R1k |
| Warm repeat (R10k) | – | 0 | 0 |

`core.wasm` checks SHA-256 and decompresses each fetched object once before caching it. Passing compressed bytes from JavaScript avoids `ReadableStream` handling and a copy 2.3 times as large. [[browser-runtime:16-16]]

## Compact results and excerpts

<!-- sec id=results deck="Search returns references; page data loads lazily, in batches, against the same generation." claims="T38 T39 T77" -->

`search` returns `DocID` values, scores, per-field positions and effective weights, and a `ResultReference` tied to the generation. It omits the URL, title, excerpt and `Fragment` descriptor. Consequently `QueryCursor` reads no `PageLeaf` or `Fragment` objects.

`Positions` lists distinct counted positions in ascending order. `Weights` gives the maximum `weight * factor` at each position, including variant and prefix adjustments. Weights at one position never add up. Changing the result cannot affect cached records or later queries. [[query:100-100]] [[compact:5-8]]

`result.data()` rejects a stale `ResultReference.Generation` as `inconsistent`. Single and batch cursors check the profile, field names, page membership and fragment identity. [[data:165-223]] [[data-batch:161-181,264-284,348-362]]

`FieldDisplays` compares word counts with display spans derived from the `Fragment`. Neither cursor checks counts against `ProfileIndex.FieldWords`. Valid positions and weights need not come from a search. [[displays:28-79]] [[query:18]]

`MakeWeightedExcerpt` uses the requested window size or 30 tokens if the size is zero or negative. The earliest window with the highest sum of maximum weights per position wins. A 2,176-bit fixed-point accumulator preserves ties. Zero weights allow highlighting without affecting selection. With no positions the window starts at token 0. Shorter fragments fit in full. `…` (U+2026) marks clipped ends. Mismatched, negative or non-finite weights give an empty excerpt. [[excerpt:14-15,70-126]] [[excerpt-sum:8-12]]

Highlighting trims each span to letters, numbers and marks at either end, falling back to the full token. Tokens containing emoji or regional indicators stay whole. Offsets include both UTF-8 bytes and UTF-16 code units for JavaScript slicing.

In a three-token window a single `h1` hit (168) outweighs three body hits (24 each). A weight of 48 ties two body hits, so the earlier window wins. [[query:53-70]]

Only `h1` to `h6` anchors in `Fragment.Anchors` define sections. A section runs from its anchor's start position to the next heading anchor or page end. A matching section yields one `SubResult` with anchor ID, heading title, `#anchor` URL and local weighted excerpt. Matches before the first heading anchor yield none. Title and `meta:<name>` matches have labelled excerpts. Title-only hits leave the body unmarked. [[excerpt:215-254]] [[query:57-67]] [[query:150-160]]

Concurrent `result.data()` calls in one JavaScript microtask share a `dataBatch` worker request. `DataBatchCursor` coalesces duplicate requests for `PageLeaf` and `Fragment` objects. If the batch fails, individual `data` calls preserve per-item error codes.

## Bootstrap and trust

<!-- sec id=trust deck="Trust anchors in the page and the chosen prefix; every later byte is verified against a digest." claims="T13 T14 T40 T78" -->

`head.json` can change and is unauthenticated. The page supplies the trusted inline `tsuri-bootstrap-v1` script (at most 4,096 bytes). The caller sets `trustedOrigin` and `trustedPrefix`.

Bootstrap fetches `head.json` with `cache: "no-cache"`, `credentials: "same-origin"` and `redirect: "error"` and a 4,096-byte limit. It checks the `tsuri-head-v1` schema and the `client/<16-hex>/tsuri.js` path under `trustedOrigin + trustedPrefix`. After checking size and SHA-256 digest it imports `tsuri.js` from a `blob:` URL. A head with `format_major !== 3` fails as `incompatible_format`. An unknown head schema fails as `upgrade_bootstrap`. [[browser:10-14]]

Only a Format Major 3 head permits early prefetch of sibling client files and paths matching `^(manifests|objects)/<64-hex>.cbor.gz$`. An `AbortController` cancels those requests if verification of `tsuri.js` fails.

Before starting the worker, `tsuri.js` checks embedded sizes and SHA-256 digests for `core.wasm`, `worker.js` and `wasm_exec.js`. It compiles the `WebAssembly.Module` once on the main thread and passes it to the worker. Replacement workers reuse the module without another download.

`client/dist/PROVENANCE.json` records the exact TinyGo, Go, LLVM and Binaryen versions, build flags, asset digests and `internal/clientsrc` digest. `go test ./client` fails on stale assets or if `core.wasm` links `net/http`, `crypto/tls`, `regexp`, `encoding/json` or `github.com/rivo/uniseg`. [[browser:5-14]]

In the worker, `tsuriFetch` accepts only `head.json` and paths of the prescribed digest form under `manifests/` or `objects/`, with a byte limit for each request. `WebAssembly.Module.imports` must match an allowlist of 16 synchronous WASI Preview 1 functions. `DecodeRecord` enforces byte limits, checks SHA-256 and requires a single gzip member, canonical CBOR, the correct envelope, valid structure and routing within parent bounds.

Locally, `search.DirFetcher` restricts reads to its root and rejects symbolic links. Both `publish.Publish` and command-line scans reject symbolic links, non-regular files and overlapping directories. In the browser `highlightHTML` escapes all text and wraps only valid UTF-16 ranges in `<mark>`. The interface allows only `http:` and `https:` links. [[trust:11-17]] [[fs-trust:5-11]]

## The worker

<!-- sec id=worker deck="A synchronous TinyGo reactor with host-owned fetching, one operation at a time, and respawn on trap." claims="T41 T42 T79" -->

The build compiles `core.wasm` from `./client/go-core` with TinyGo 0.45.0 (`go1.27.5`, LLVM 22.1.4, `GOEXPERIMENT=nojsonv2`, `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`) and Binaryen 134 (`wasm-opt -Oz --converge`). Disabling the scheduler removes `poll_oneoff`. Only synchronous WASI Preview 1 imports are necessary: clocks, arguments, environment, random data, file descriptor stubs and `EBADF` preopens. The worker runs in Chromium, Firefox and WebKit without JavaScript Promise Integration or `COOP`/`COEP` isolation headers.

At gzip level 9 the bundle takes 362.1 KiB (370,797 bytes): `core.wasm` 351.3 KiB, `tsuri.js` 4.8 KiB, `worker.js` 4.5 KiB and `wasm_exec.js` 1.5 KiB. The host and reactor exchange packed 64-bit `(ptr, len)` spans in bounds-checked linear memory. [[browser-runtime:9-20]]

The reactor exports `open`, `query`, `data`, `analyseDocument`, `analyseQuery`, `profiles`, `filterValues` and `dataBatch`. It runs one operation at a time. `worker.js` queues requests in arrival order, fetches `next_batch` waves with `MAX_CONCURRENCY = 24` and supplies responses in deterministic request order.

Reusing prefetched `head.json`, `Manifest` and `ProfileIndex` bytes on `open` avoids duplicate requests at startup. The reactor receives structured host errors such as `not_found` and `size_limit` unchanged. [[browser:10-14]] [[browser-runtime:12-14]]

A WebAssembly trap or protocol violation stops the worker, cancels outstanding fetches and rejects queued promises with `worker_failed`. Unless the caller set `recover: false`, the next call starts a new worker using the compiled `WebAssembly.Module`.

Native `search.Engine` also runs one operation at a time, with parallel matching and fetching within that operation. Starting a query, data or metadata call closes unfinished work of other kinds. Stale responses and responses for another operation fail without affecting later calls. [[query:156-156]] [[browser:13-13]]

## Cold, warm and cached

<!-- sec id=cold-warm deck="Cold queries include round trips and compilation. Scoring and excerpts dominate warm queries. The R10k repeats fetched no bytes." claims="T49 T53 T54 T80" -->

Cold timings include compilation and worker startup. A warm query uses a running worker with `ProfileIndex` and previously read leaves in its 32 MiB cache. No recorded R10k warm repeat transferred any bytes. [[browser-runtime:20-37]] [[budgets:42-42]]

R10k loopback timings include `search()` for the top ten and ten concurrent `result.data()` calls. Cold medians were 449 to 700 ms in Firefox and 300 to 626 ms in WebKit. In Chromium `filtered_sort` took longest cold. With a warm worker `prefix` was faster than `single_term` or `two_words`. [[browser-runtime:22-39]]

| Chromium | Hits | Cold median (ms) | Warm median (ms) |
|---|---:|---:|---:|
| `prefix` | 1,080 | 308 | 7.4 |
| `single_term` | 1,050 | 309 | 14.3 |
| `exact_phrase` | 4 | 376 | 48.7 |
| `two_words` | 1,050 | 428 | 21.2 |
| `common_word` | 7,062 | 482 | 27.8 |
| `filtered_sort` | 2,068 | 508 | 29.7 |

Warm `exact_phrase` took longest despite matching only four pages. The common word matched every English page. Scoring and excerpt selection accounted for most of the time. Peak worker memory ranged from 3.5 to 14.0 MiB of WebAssembly linear memory. [[browser-runtime:28-37]]

The unpaged synthetic `SC-016` test gave a cold first result in 235.8 milliseconds at the median and 606.2 at the 95th percentile (limit 5,000). Over a wide-area link each sequential wave adds one round trip. [[budgets:44-51]]

During `ClientSnapshotLifetime` (ten minutes) searches need no `head.json` revalidation. The HTTP cache revalidates `head.json` across page loads but can retain immutable objects for a year. The worker's 32 MiB cache saves repeated decompression and decoding. With `CacheBytes > 0` unused sibling and filter prefetches cost bandwidth.

Unpaged queries (`page: null`) allocate positions for every hit. On `SC-016`, 10,000 hits and the first snippet took 160.0 MiB of WebAssembly memory at peak. Contiguous slices of occurrences and slabs of 4,096 result positions avoid quadratic scans by the TinyGo allocator. Pagination avoids allocating all these positions. Returning the top ten results on R10k took at most 14.0 MiB. [[budgets:48-51]] [[browser-runtime:15-15]]

## Where reads are slow

<!-- sec id=slow-reads deck="On R1k, Pagefind leads on warm phrases and rare terms. Tsuri leads on warm common words." claims="T55 T56 T57 T81" -->

The R1k site had 1,000 pages (about 2.0 million words, 70% English and 30% Portuguese), two metadata fields, three filters and two sorts. Tests used a fresh browser context per cold query and 15 warm iterations. Warm rare terms and exact phrases took 1.6 to 4.0 ms in Pagefind and 7.0 to 33.0 ms in Tsuri.

For `exact_phrase` (`"the peend"`), median times in Tsuri and Pagefind were 29.5 and 1.6 ms in Chromium, 33 and 2 in Firefox and 26 and 2 in WebKit. Intersection limits chunk reads, but Tsuri checks adjacency in each candidate's field postings. Format Major 3 has no phrase index or positional skip list. [[browser-perf:15-22]] [[browser-perf:30-35]]

On the simulated R1k link Pagefind initialised its stub in 50.7 to 61.3 milliseconds, leaving the WebAssembly and `.pf_meta` downloads until `search()`. With the earlier 299.2 KiB client for two profiles, Tsuri took 239.0 to 274.7 milliseconds for `[1, 6]` bootstrap, then ran `search()` 1.9 to 4.3 times as fast for the same queries.

Including startup, search and ten snippets on the simulated R1k link, Tsuri finished sooner only for `common_word`. Pagefind had the shorter total time for both the prefix and the exact phrase despite taking longer for the search itself.

| R1k query | Tsuri (ms) | Pagefind (ms) |
|---|---:|---:|
| `common_word` | 577.3 | 872.1 |
| `single_term` | 518.6 | 465.7 |
| `prefix` | 550.4 | 449.5 |
| `exact_phrase` | 622.9 | 515.5 |
| `two_words` | 642.0 | 609.0 |
| `filtered_sort` | 683.8 | 663.9 |

With 11 stemmers, CJK segmentation and the full query core the current bundle takes 362.1 KiB compressed against Pagefind's 155.3 KiB. The increase over the earlier Tsuri client adds about 25 milliseconds at 20 megabits per second. Modal `<tsuri-search>` defers this transfer until hover, focus or a shortcut. [[browser-perf:15-17]] [[browser-perf:28-35,50]] [[pagefind:3-3]]

Cold snippets took longer in Tsuri on every R1k class except `common_word`. The extra wave fetches `PageLeaf` before `Fragment`. Putting truncated hashes in `ProfileIndex` would save a wave only if the format also changed how descriptors store and verify full digests. [[browser-perf:39-51]] [[index-layout:12-12]]

For `"the"` on R1k over loopback, warm search medians ranged from 10.0 to 13.0 ms across Chromium, Firefox and WebKit. Pagefind took 121.0 to 189.0 ms, or 12.1 to 14.5 times as long in matched browser tests. Summaries in `TermLeaf` let the engine rank every document without unpacking all occurrences.

Warm `two_words` took 14.1 to 16 ms in Tsuri and 34 to 52 in Pagefind. For `filtered_sort` the corresponding times were 10.9 to 14 and 36 to 53 ms. Summaries help little with rare terms or adjacency checks. [[browser-perf:28-35]]

Prefix cost grows with the matching range and the number of runes typed: the reader needs exact, range and proper-prefix lookups. In `auto` mode only an unterminated final word expands immediately. Other words need an extra wave only on an exact miss.

On R10k in Chromium the five-character prefix was fastest warm (7.4 milliseconds). Cold, the query read contiguous `TermLeaf` objects and transferred 268.9 KiB in 28 requests, more than a single word (236.6 KiB, 24 requests) but less than a common word (576.4 KiB) or two words (605.7 KiB). The benchmark has no separate class for two-rune prefixes. [[budgets:30-42]] [[browser-runtime:28-37]] [[matching-code:260-289]]

# Assessment

<!-- part id=part-assessment tier="Part 4" art=plain deck="Write amplification, architectural trade-offs, ratified resource budgets and operational limits." -->

## Write amplification

<!-- sec id=amplification deck="A typo writes 8 objects and a three-word insert writes 373; absolute positions explain the gap." claims="T11 T12 T43 T82" -->

Correcting a typo on one R10k page wrote 8 objects totalling 112.6 KB (0.07% of the public index). Inserting three words on one page wrote 373 objects totalling 4.64 MB (2.9%).

![Write amplification](figures/amplification.json "schematic · assessment")

**An insertion shifts every later position in the field.** A one-word replacement leaves those positions intact.

Replacing a word changes postings only for the old and new stems. Other changes affect the page's `Fragment`, `PageLeaf`, ancestor nodes, `ProfileIndex`, `Manifest` and `head.json`.

On a 2,000-word page, inserting words can change position deltas for hundreds of distinct terms. The writer must update each affected `TermLeaf` and rebuild `RolePostings` trees for chunked terms. It discards duplicate `PostingChunk` objects by digest before writing.

The writer marks all old and new keys dirty for an edited document without first comparing postings. For a typo most terms reassemble identically, so the writer reuses parent `TermLeaf` descriptors and writes only 8 objects. A cut can shift into the next leaf. At boundaries flagged by `BuildSplicedStream`, the callback in `mergeParentProfileTerms` checks for updates through the next leaf and for the parent object on disk. [[stream:105-107]] [[terms-merge:197-218]]

The cost depends more on the insertion point than on the number of words inserted. Appending three words costs about as much as a typo. Inserting them at token 0 shifts the entire page. The extra writes reflect more leaves of much the same size: objects averaged 14.1 KB for the typo and 12.4 KB for the insertion.

On a separate 2,500-page corpus the same insertion made Pagefind rewrite 143 of 145 English `.pf_index` files (98.6% of chunks, 4.67 MB). On R10k adding or removing a page took Tsuri 16.7 to 20.4 seconds (limit 24). Editing ten pages took 25.8 seconds (limit 30). [[budgets:11-19]] [[pagefind:39-44]]

Storing exact positions within each field lets Tsuri match phrases without fetching `Fragment` objects, at the cost of rewriting several immutable chunks for an early insertion. Gaps or fractional positions would increase delta sizes and require periodic rebalancing. Positions relative to blocks would complicate phrases spanning blocks.

## Trade-offs

<!-- sec id=tradeoffs deck="What each architectural choice buys, what it costs, and how Tsuri bounds the cost." claims="T44 T45" -->

| Design choice | Benefit | Cost or limit |
|---|---|---|
| Content-defined chunking | Local cuts allow reuse of clean leaves without reads | A shift in boundaries requires one leaf of lookahead |
| Absolute positions in postings | `Terms` supplies positions for phrases and excerpts | Early insertions shift later positions across many leaves |
| Score summaries for chunked terms | `TermLeaf` suffices for scoring eligible paged exact words | The reader checks reconstructed weights against summaries |
| Compact results, lazy `data()` | `search()` skips `PageLeaf` and `Fragment` reads | Cold R1k snippets took two waves (`PageLeaf` then `Fragment`) |
| Eager `[1, 6]` bootstrap | The worker is ready for the first `search()` | Startup takes two waves, which a modal can defer |
| Single writer, journal and head rename | Atomic publication and deterministic recovery | No concurrent or distributed indexing |
| Live documents only | No tombstones to filter at query time | The writer quarantines released `DocID` values in `ids.bin` |
| Synchronous WASI reactor | Native and browser clients share Go code without `COOP`/`COEP` | One operation at a time, with parallel fetches by the host |

Per-field adjacency checks made warm exact phrases the slowest R1k case relative to Pagefind.

`tsuri check --deep` rebuilds public trees from `records.bin` and the live `Terms` tree. With `--site` or `--records` it also checks document counts, URLs and fingerprints against `records.bin`. It cannot detect every error in posting generation because it never rebuilds postings from source tokens.

Further checks include property tests, comparison with independent oracles, crash recovery tests with injected faults, bounded fuzzing of `format` and `analysis`, and tests in Chromium, Firefox and WebKit. [[build-deep:60-98]] [[build-deep:113-197]] [[cli-deep:10-63]] [[agents:23-30]]

## Budgets and limits

<!-- sec id=budgets deck="Agreed limits and measured costs for indexing, storage and browser queries." claims="T46 T47 T83" -->

Indexing and storage budgets assume two cores, a 1 GiB cgroup, no swap and `GOMEMLIMIT=800MiB`. Building and publishing locally took 155.2 s and 109.0 MiB resident on R10k (limits 180 s, 256 MiB), 73.5 s and 79.4 MiB on R5k (90 s, 192 MiB). Including the OS page cache, R10k peaked at 529.4 MiB in the cgroup.

Editing one R10k page took 5.85 to 7.50 s (limit 10 s). Adding or removing a page took 16.7 to 20.4 s (limit 24 s) and updating ten pages took 25.8 s (limit 30 s). A no-op took 0.82 s. It must finish within 1 s and write no objects.

The public index took 151.62 MiB (85.63 MiB of fragments and 65.99 MiB of trees), 0.92 times the HTML size (limit 0.95). Private `.tsuri` state took 13.68 MiB, 9.0% of the index (limit 25%). [[budgets:7-28]]

The 362.1 KiB compressed client met the 380 KiB maintainer target. `browser-budgets.json` sets a hard limit of 3 MiB.

On `SC-016` (10,000 synthetic pages, unpaged), the cold first result took 235.8 ms at the median and 606.2 ms at the 95th percentile (limit 5,000 ms). Warm times were 54.9 and 287.3 ms (95th percentile limit 1,000 ms). Worker WebAssembly memory peaked at 160.0 MiB unpaged and 14.0 MiB on paged R10k queries (limit 512 MiB).

For cold R10k queries, `resource-budgets.md` lists a 280 KiB ceiling and 24 requests for one word with ten snippets, 700 KiB and 42 requests for filtered, sorted results. `SC-072` allows 7 dependent stages, 45 cold requests and 700 KiB, with no warm requests or bytes. Smaller queries can exceed their targets and pass `SC-072`. [[budgets:30-51]] [[r10k-gate:122-128]]

The query parser accepts words, quoted exact phrases, `*` prefixes and contiguous CJK runs. Filters, sorts and facets are request options. There is no edit-distance tolerance, proximity or slop operator, Boolean or field-scoped syntax or vector search. Tsuri supports neither concurrent nor distributed indexing.

HTML input and stored records each have an 8 MiB limit. Decoded records can occupy up to 16 MiB, B-trees can have up to eight levels and explicit page sizes cannot exceed 1,000. On the R20k stress profile (about 20,000 pages and 40 million words) the writer must finish or fail cleanly within a 1 GiB cgroup without corrupting state.
