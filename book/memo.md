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

Tsuri compiles a static site into immutable, content-addressed objects and answers queries from those objects without a search server. The writer streams documents one at a time, extracts and analyses text into field-local terms with positions, sorts occurrences externally, and cuts each collection into a content-defined B-tree from its sorted keys and encoded item sizes. Native Go callers and a synchronous WebAssembly reactor in a Web Worker run the same query core. The core performs no input or output; it suspends by returning deduplicated batches of object needs that the host fetches in parallel waves. <!-- claims: T1 T2 T3 T4 -->

<h3>Findings</h3>

1. **The index is an immutable generation published by one rename.** Manifests and index objects are named by the SHA-256 digest of their stored bytes; client assets live under a build ID. A three-state journal tracks preparation, object writing and head replacement, so a crash recovers to either the parent generation or the candidate, never a mixture. [Publication and recovery](#publish) <!-- claims: T5 T6 -->
2. **Leaf cuts combine a key-local hash with leaf size bounds.** Each item's cut hash depends only on its role, level and key, while cut decisions also use the accumulated size and the next item’s size. A small edit re-cuts only leaves near the change, and clean leaves splice into the next generation by descriptor, unread. [Content-defined trees](#trees) <!-- claims: T7 T8 -->
3. **Profile columns and term summaries bound read waves.** Each language profile embeds field word counts and canonical URL ranks, and chunked terms store per-document weight summaries, so eligible paged single-word clauses score from term leaves and open posting chunks only for the returned page. On R10k in Chromium on loopback, top-10 search with ten snippets runs in 308 to 508 milliseconds cold and 7.4 to 48.7 milliseconds warm; a warm repeat fetches zero bytes. [The read path, wave by wave](#readpath) <!-- claims: T9 T10 T48 T49 -->
4. **Absolute positions drive insert write amplification.** A one-word typo on R10k writes 8 objects; a three-word insert writes 373, because absolute field-local positions shift for every later term on the page and each shifted term dirties its leaf. [Write amplification](#amplification) <!-- claims: T11 T12 -->
5. **The browser core holds no authority and no network stack.** An inline bootstrap of at most 4,096 bytes verifies the client entry by digest, the worker fetches only `head.json` and digest-shaped paths, and the core validates every supplied object before use. [Bootstrap and trust](#trust) <!-- claims: T13 T14 -->

<h3>Limits</h3>

Tsuri matches stems, accent-folded variants, prefixes, exact phrases and contiguous CJK character runs. It implements no edit-distance typo tolerance, proximity or slop operator, boolean or field-scoped query syntax, vector search, or concurrent or distributed indexing. <!-- claims: T15 -->

<!-- /summary -->

<!-- front -->

## Scope and reading order

This book explains how Tsuri works at the level an engineer needs to modify it: the object format, the indexing pipeline, the incremental writer, the query engine and the browser runtime. Statements about behaviour cite the repository files listed in [Sources and versions](#book-sources). Measurements come from the reference corpora defined in the resource budgets: R10k has 10,000 pages and 19.88 million words, R5k has 5,000 pages for build-budget checkpoints, and R1k has 1,000 pages for browser waterfall comparisons.

Part 1 covers the static-search problem, the engineering invariants and the public surfaces. Part 2 covers indexing: extraction, linguistic analysis, the Format Major 3 envelope, content-defined B-trees, private state, incremental preparation and atomic publication. Part 3 covers query execution and read performance: clause matching, BM25 ranking, phrases and prefixes, need waves, the read path priced by wave and byte, compact results, bootstrap trust, the WebAssembly worker, caching and the slow query classes. Part 4 covers write amplification, architectural trade-offs, ratified budgets and operational limits.

Diagrams use fixed semantic roles: blue for code and processes, teal for stores and trees, violet for documents and terms, amber for admission and verification, green for external effects and the network, and rose for refusals and faults.

<!-- /front -->

# Starting points

<!-- part id=part-start tier="Part 1" art=containment deck="Why a static site needs a compiled index, the invariants Tsuri enforces, and the surfaces it exposes." -->

## The problem

<!-- sec id=problem deck="A search index for a static site must be small to fetch, cheap to update and safe to serve from a cache." claims="T1 T16 T58" -->

A static site has no query server. Search runs in the browser tab against files on a static host or content delivery network. Transfer sets the first constraint: typing one word must fetch kilobytes, not megabytes. Update churn sets the second: editing one page of a 10,000-page archive must rewrite a small fraction of the index, because every rewritten object costs an upload and a cache miss. Build memory sets the third: indexing runs on continuous-integration machines alongside site generation, where loading the whole corpus into memory exceeds container limits.

Cumulative-token chunking keeps transfer small on modest sites and breaks incremental deploys on large archives: inserting three words near the start of the alphabet shifts cut points across almost every word file on the next deploy. Measured on the 1,000-page R1k corpus, Pagefind v1.5.2 exceeded a 750 MiB cgroup and peaked at 806.0 MiB inside a 1,050 MiB cgroup, finishing in 4.77 seconds; Tsuri peaked at 106.6 MiB on the identical site. Tsuri cuts B-tree leaves by content, streams documents one at a time, and caches an extraction fingerprint per document so unchanged pages skip term analysis and fragment encoding. [[readme:11-19]] [[browser-perf:15-18]]

On R10k, indexing 10,000 pages peaks at 109.0 MiB of resident memory on two cores. A one-page typo edit finishes in 5.85 seconds and writes 8 objects totalling 112.6 KB, 0.07 percent of the public index. A no-op update finishes in 0.82 seconds and writes zero bytes. The 5,000-page, 9.91-million-word R5k profile builds in 73.5 seconds at 79.4 MiB resident. [[readme:13-17]] [[readme:83-86]] [[budgets:9-17]]

## Tenets

<!-- sec id=tenets deck="One writer, one format, live documents only, and output that depends only on live inputs." claims="T2 T17 T18" -->

Tsuri maintains one writer and one format: Format Major 3. Readers reject unsupported format majors before decoding payloads, and no legacy shim exists. Local mutations serialise through `flock` file locks over both the state and index directories. State, index, source and export directories have no defaults and must be pairwise disjoint after symlink resolution. [[agents:35-39]]

Published output depends only on the live document set, configuration and lineage: full and incremental builds emit byte-identical objects across input orders and worker counts. Canonical CBOR encoding, sorted collections, deterministic tree cuts and ordered worker sinks preserve that invariant. `tsuri check --deep` verifies private state against the live head and manifest and rebuilds collections without clean-leaf reuse to confirm digest identity.

Published generations contain live documents only. The writer emits no tombstones, deletion logs or empty leaves; removing a document omits it from the next generation. Private state quarantines each released identifier while any retained manifest could still reference it.

Bytes crossing a disk or network read boundary are untrusted until digest, framing, schema, range and count checks pass. Bytes encoded in the current process and entries inside the locked private cache skip redundant `DecodeRecord` passes after header checks. In the tree package, trusted and untrusted items have distinct Go types so callers cannot mix them.

Spooling bounds writer memory. Changed documents after the first 64, term occurrences, external-sort runs, candidate records and 4 MiB publish batches stream through scratch files with fixed buffers. Resident structures scale with document count: per-document summaries, identifier and URL maps, and level-one tree entries.

## Surfaces

<!-- sec id=surfaces deck="One Go module provides the library, the command line, the browser loader and the search component." claims="T3 T19 T59" -->

Tsuri is a pure Go module (`CGO_ENABLED=0`) with two runtime external dependencies: `golang.org/x/net/html` for HTML5 indexing and `golang.org/x/text` for Unicode normalisation in both hosts. Package boundaries follow the host split: `analysis` (excluding HTML parsing), `format`, `tree`, `search` and `internal/browsercore` link into `core.wasm`, while `index`, `state`, `build`, `publish`, `client` and `web` stay native-only. [[architecture:9-21]] [[architecture:59-67]]

The module exposes five operational surfaces over the same Format Major 3 directory: a command-line indexer and verifier, a native Go query API, a headless browser loader backed by a Web Worker, a `<tsuri-search>` custom element, and a local preview server.

| Surface | Entry point | Host |
|---|---|---|
| Indexing | `tsuri update` with explicit state and index directories | Local writer |
| Native search | `search.Run` or a long-lived `search.Engine` | Go program |
| Browser search | `TsuriBootstrap.load` then `search` and `result.data()` | Web Worker |
| Search component | `tsuri-search` element | Page |
| Preview | `tsuri serve` | Local HTTP server |

The command line separates preparation from publication. `prepare` streams inputs, extracts HTML pages or JSON Lines records, skips unchanged fingerprints before analysis and stages candidate objects under `--state/staging` without modifying `--index-dir`; `publish` links staged batches and atomically renames `head.json`; `update` runs both. `check` validates `head.json`, the manifest, profile indexes and every reachable object; adding `--deep` verifies private state, rebuilds collections without clean-leaf reuse, and -- when `--site` or `--records` is supplied -- checks extracted source document counts, URLs and fingerprints against the record cache. `export` copies the verified live closure into an empty directory and verifies the destination. `gc` reports unreferenced public files and deletes them only with `--apply`. Every command writes one JSON object to standard output on exit 0, or a JSON error object to standard error with exit 2 for usage errors and 1 otherwise. [[cli:7-19]] [[build-deep:113-158]] [[cli-deep:10-63]]

A generation published by the command line serves native Go callers, the worker and `<tsuri-search>` without conversion, returning identical rankings, totals and excerpts from a local directory or a content delivery network. `head.json` names a compatible client entry, readers reject unknown format majors by code, and `tsuri-bootstrap-v1` rejects unknown head schemas with an upgrade error.

The `<tsuri-search>` element provides light and dark CSS custom properties, debounced typeahead, keyboard navigation (`ArrowUp`, `ArrowDown`, `Enter`, `Escape`), facet chips, `#anchor` sub-results and an optional `<dialog>` modal bound to Command-K or Control-K; modal instances defer bootstrap until pointer hover, focus or shortcut. Native Go callers use one-shot `search.Run` or a reusable `search.Engine`, while JavaScript `search()` defaults to `prefix: "auto"` and `limit: 20`. [[browser:5-14]] [[browser-perf:48-50]]

Writer options -- state and index paths, lineage and `--metadata` field names -- define the index configuration; changing `--metadata` or the format minor version requires `--complete` input so unmentioned pages are accounted for. Reader options -- profiles, pagination, filters, facets, sort field and prefix mode -- apply per request.

# Indexing machinery

<!-- part id=part-index tier="Part 2" art=commit deck="Extraction, analysis, the object format, content-defined trees, private state, incremental preparation and atomic publication." -->

## Extraction

<!-- sec id=extraction deck="HTML becomes display text with weighted tokens, anchors and typed fields; attributes provide author controls." claims="T20 T21 T60 T61" -->

Extraction converts one UTF-8 HTML document into display text, weighted tokens with byte offsets and positions, heading and element anchors, and typed fields. Input above 8 MiB fails with `ErrDocumentTooLarge` before parsing. Content roots are elements with `data-tsuri-body`; a marked element nested inside another belongs to the outer root, and root discovery skips excluded subtrees so an excluded mark cannot suppress eligible content. Without an eligible mark, extraction uses `<body>` and falls back to the document node. Eleven elements contribute no text, tokens or anchors: `head`, `style`, `script`, `noscript`, `label`, `form`, `svg`, `footer`, `nav`, `iframe` and `template`. `data-tsuri-ignore` excludes any other subtree regardless of attribute value. Every `data-tsuri-` attribute accepts a `data-pagefind-` alias, with the Tsuri spelling winning when both appear on one element. [[extraction:16-33]]

![Indexing pipeline](figures/pipeline.json "schematic · architecture")

**Finding.** HTML inputs stream one document at a time through extraction into the fingerprint check; unchanged fingerprints skip term analysis, fragment encoding and sorting.

Display text accumulates rune by rune alongside a packed 16-bit style word (weight and origin), bounded at four bytes of temporary style data per rune including unused slice capacity plus a 1,024-byte allowance. Runs of Unicode `White_Space`, including U+00A0, collapse to one U+0020 with leading and trailing spaces stripped. U+200B, U+2060 and U+FEFF are removed without splitting tokens; U+200C and U+200D stay intact for emoji and scripts that require joiners. Adjacent inline elements concatenate (`in<span>line</span>` forms one token), whereas block elements, `br` and `img` insert boundaries; table headers and rows are blocks so adjacent cells never fuse. [[extraction:22-27]] [[extraction:38-50]]

Body text has weight 24. Headings `h1` through `h6` take weights 168, 144, 120, 96, 72 and 48 unless enclosed by an explicit `data-tsuri-weight`. Weight factors clamp to 0 through 10 and multiply by 24: positive factors yield at least 1, zero or negative factors yield 0 (indexed and highlightable without contributing score), and unparseable values fall back to 24. `data-tsuri-index-attrs` prepends named attribute values before element content at the enclosing weight with `attribute` origin; other attributes, including `img` `alt`, are ignored.

A display token is a maximal space-free run containing at least one Unicode letter, number, mark or other symbol (`So`), taking the weight and origin of its first such rune. Punctuation-only runs stay in display text without consuming a position, allowing phrases to span them. Each Han ideograph, Hiragana or Katakana character (plus `々`, `ー` and `ｰ`), together with trailing combining marks, forms its own token, delimited by CJK and fullwidth punctuation. Eligible elements with a non-empty `id` inside a content root record an anchor on their first occurrence after stripping whitespace and ignoring identifiers containing U+0000; `start_position` is the first token starting inside the element and `end_position` the first token starting after it, equal when the element has no tokens. [[extraction:26-33]] [[analysis:19-19]]

Field attributes (`meta`, `filter`, `sort`) are read on every element in document order, inside or outside the content root and inside ignored subtrees. Each attribute is `name` or `name:value`, split at the first colon with Unicode whitespace trimmed from both parts; without a colon, extraction uses the element's normalised descendant text and trims surrounding whitespace the same way. Empty strings and values containing U+0000 are discarded. Filter values accumulate as a sorted set, while metadata and sort fields keep the first non-empty value. After that trim, `sortValue` classifies a value as numeric only when an ASCII scanner matches `-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?` and `ParseFloat` yields a finite IEEE 754 double, canonicalised with `strconv.FormatFloat(v, 'g', -1, 64)` with `-0` normalised to `0`; a leading plus, internal whitespace (or untrimmed whitespace in a caller-constructed `Extraction`), an incomplete decimal or exponent, or non-ASCII digits makes it a string. Title resolution prefers `data-tsuri-meta="title:..."`, then an explicit record title, `<title>`, the first non-empty `<h1>` anchor and the URL; when no `title` metadata attribute is present, extraction leaves `Fields.Meta["title"]` unset for the caller to supply. [[extraction:33-48]] [[fields:3-7]]

## Analysis

<!-- sec id=analysis deck="Eleven stemmers, accent variants, compound parts and emoji share one position space per field." claims="T22 T23 T62 T63" -->

Analysis derives retrieval terms from display tokens under a language profile chosen from the lower-cased primary BCP 47 subtag of `<html lang>`, defaulting to `unknown`. Norwegian `nb` and `nn` map to `no`. Chinese, Japanese and Korean receive dedicated unstemmed profiles; unsupported tags use `unknown`, which normalises to NFC, folds case, strips nonspacing marks in NFD and maps Greek final sigma (`ς`) to sigma (`σ`). [[analysis:5-22]]

| Profile | Key derivation |
|---|---|
| `en` | Fold accents (NFD, strip marks, NFC), then stem with Snowball `english`. One key. |
| `pt` | Restore unaccented `-coes`, `-cao`, `-oes`, `-aes`, `-ao` endings, map `-ões`, `-ães`, `-ãos` to `-ão`, stem, fold; emit a variant key when the folded surface stems elsewhere. |
| `de es fr it nl sv no da fi` | Stem the lower-cased NFC surface, fold the stem; emit a variant key when the folded surface stems elsewhere (`Bücher` and `bucher`). |
| `zh ja ko` | No stemming. NFC, folding, per-character CJK tokens. |
| `unknown` | No stemming. NFC, case folding, mark removal, final-sigma folding. |

English folds before stemming and emits one key because English diacritics appear mainly on loanwords. The ten other Snowball profiles stem first, because accents affect suffixes, and emit the folded-surface stem as a `variant` term at the same position whenever it differs. Both spellings retrieve the occurrence; matching only through a variant key -- on the document side or the query side -- halves the occurrence factor so exact accent matches rank higher. [[analysis:9-15]] [[query:48-48]]

Up to three term kinds share a display-token position: the primary `word` stem (plus any `variant`), multi-rune `compound` parts split on non-word runs and `camelCase` or `HTTPServer` transitions with token weight divided across kept parts (minimum 1 when positive), and `emoji` terms from UAX #29 extended grapheme clusters starting with `So` or regional-indicator runes at full weight. Lower-case ASCII alphanumeric tokens bypass compound and emoji scanning, and a 64-slot direct-mapped cache memoises `(text, weight)` pairs within a document. `AnalyseQuery` applies identical rules to query text.

Token positions are field-local: `body` at field index 0 (weight 24), `title` at index 1 (weight 48), and each configured `--metadata` field from index 2 (weight 24). Every field of a profile shares one `Terms` B-tree keyed by `retrievalKey U+0000 fieldIndex`, letting exact and prefix lookups across fields share one wave while keeping positions disjoint so phrases never cross field boundaries. Multiple terms at one `(doc, field, position)` slot compete during scoring; only the highest-valued occurrence counts. [[fields:3-7]]

## The object format

<!-- sec id=format deck="Ten object kinds in one deterministic envelope; one mutable head names an immutable generation." claims="T24 T25 T64 T65" -->

Every public `.cbor.gz` record is a single gzip member (`OS = 255`, level 6) holding RFC 8949 deterministic CBOR `["tsuri", 3, 0, kind, payload]`. Descriptors are `[kind, digest, storedSize, decodedSize]`, where `digest` is SHA-256 over the compressed bytes, capped at 8 MiB stored and 16 MiB decoded. `DecodeRecord` validates in strict order before allocating row slices: descriptor validity, size limits, exact stored byte count, SHA-256 digest, bounded single-member gunzip with CRC, five-element envelope identity (`major == 3` checked before payload decode, `minor` after), allocation-free schema preflight, canonical CBOR round-trip equality, and structural plus parent-context invariants. Records sit under `manifests/` or `objects/`. The sole mutable public file is `head.json` (620 bytes measured on R10k against a 4 KiB ceiling), naming the active manifest, per-profile descriptors and the verified client entry. [[architecture:23-35]] [[format:5-10]] [[budgets:21-28]]

Format Major 3 defines ten public object kinds, numbered 1 to 10, across six tree roles, numbered 1 to 6; private `.tsuri` state uses dedicated binary files, with no private object kinds in this envelope. [[format:11-26]]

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

**Finding.** One mutable head names an immutable generation; every other object is reached by digest through the manifest and profile index.

`ProfileIndex` is the reader's entry point for one language: 54.1 KiB compressed for 7,062 English pages on R10k and 23.4 KiB for 2,938 Portuguese pages, beneath a 128 KiB ceiling. Single-language queries load only that language's `ProfileIndex`. It embeds the roots of the `Terms`, `Filters`, `Sorts` and `Pages` trees, per-field statistics, and three parallel columns: delta-coded `DocDeltas`, canonical-URL tie-break ranks (`URLRanks`, `0..N-1`), and row-major `FieldWords` (`docCount * fieldCount`). BM25 length lookup and tie-breaking read those columns in memory with zero extra fetches. Full 32-byte `Fragment` digests live in `PageLeaf` objects (4 KiB decoded target, 3.0 KiB compressed median), untouched during `search()` and routed only for hits whose snippets are requested. [[index-layout:11-12]] [[budgets:28-28]]

`TermLeaf` targets 20 KiB decoded (6.0 KiB compressed median). It hoists the analyser and profile, stores the field as one byte, front-codes keys on UTF-8 rune boundaries as shared byte length plus suffix, records 32-bit document frequency, dictionary-codes non-key surfaces per inline term or per `PostingChunk` (`0` denoting `Term.Key`), and omits per-posting word counts. Occurrences pack into runs by weight, flags and surface index with delta-coded positions. Terms whose encoded postings exceed the 24 KiB decoded inline limit spill into a `RolePostings` tree and retain `SummaryDocs`, `SummaryPrimary` and `SummaryVariant` on the `Term` row, allowing eligible paged single-word queries to score every document from `TermLeaf` alone.

Each `Fragment` holds one page. On scattered top-ten queries, one-page fragments transferred 89.8 KiB across 10 requests against 176.8 KiB for two-page bundles and 349.3 KiB for four-page bundles, while bundling saved under 2.6 percent on disk. Token spans pack as `[SpanGaps, SpanLens]` varints so excerpt highlighting never re-tokenises text. [[index-layout:9-16]]

## Content-defined trees

<!-- sec id=trees deck="Each key hashes independently of offset while cuts respect leaf size bounds, keeping edits local so clean leaves splice unread." claims="T7 T8 T26 T66" -->

All six collections share one deterministic B-tree chunked by `tsuri-cdc-3`. `tree.Hash` hashes `"tsuri-cdc-3"`, one role byte, one level byte and the canonical CBOR key -- a text header plus UTF-8 bytes for `RoleTerms` and `RoleFilters`, or an unsigned integer header for identifier-keyed roles -- and reads the first four SHA-256 bytes big-endian as a `uint32`. Text keys must be valid UTF-8 with exactly one U+0000 separator neither first nor last; zero-size items, duplicate keys and unordered keys fail construction. [[chunker:76-88]] [[chunker:117-158]]

While each item's cut hash depends only on its role, level and key, cut placement also depends on the canonical encoded bytes accumulated in the current leaf. Below `Min` bytes no probabilistic cut fires; if adding the next item would exceed `Max`, the current leaf closes before it. Once accumulated size is at least `Min`, an item of `Target - Min` bytes or larger always cuts, and smaller items cut when `hash < (2^32 * itemSize) / (Target - Min)`. Scaling the threshold by `itemSize / (Target - Min)` keeps leaves of many small items and leaves of few large items near the target band without guaranteeing an exact expected mean; once an edited stream shares a cut boundary with its parent, downstream cuts realign. [[chunker:160-202]]

![Content-defined cuts and splicing](figures/trees.json "schematic · trees")

**Finding.** Key hashes are position-independent and cuts realign after local size shifts, so clean parent leaves splice into the next generation unread.

| Collection | Target | Minimum | Maximum |
|---|---:|---:|---:|
| TermLeaf | 20 KiB | 6 KiB | 64 KiB |
| PageLeaf | 4 KiB | 1 KiB | 16 KiB |
| Internal node | 16 KiB | 4 KiB | 64 KiB |
| Posting, filter, member, sort leaves | 64 KiB | 16 KiB | 256 KiB |

Roots stay embedded in their parent record while encoded entries fit within 64 KiB for `RoleTerms` or 4 KiB for other roles, so small collections need no extra fetch. Tree height caps at eight levels, and verification rejects roots with more levels than item count warrants.

Tree construction streams in key order, checking monotonicity and uniqueness on arrival. Up to four workers encode and gzip dirty leaves (`RolePostings` uses one worker) and emit them strictly in sequence order through a reorder buffer, so worker count affects wall time without changing bytes. Completed subtrees release immediately; only level-one `Entry` descriptors stay in memory.

A freshly cut leaf reuses its parent `Entry` descriptor when it contains no dirty item, `DirtyRange` reports no deleted key inside `[Low, High]`, a parent entry matches `[Low, High, Count]` exactly, and the stored file exists in `--index-dir` with the recorded `StoredSize`. During incremental term merge, `BuildSplicedStream` splices whole clean parent leaves at leaf boundaries without reading or decompressing them whenever a one-leaf lookahead confirms no dirty key can shift the boundary. [[trust:17-17]] [[architecture:44-44]] [[incremental:20-24]]

## Private state

<!-- sec id=state deck="Private state stores fingerprints, packed field keys and quarantined identifiers that the public index omits." claims="T27 T28 T67" -->

The state directory holds private writer records and is never published. It sits outside every served root, confined by `os.Root` with 0700 directory and 0600 file modes and serialised by `flock`; journal settlement runs on every lock entry. Sharing `--state` across hosts without POSIX `flock` semantics is unsupported. [[trust:16-16]] [[fs-trust:5-11]]

| File | Contents |
|---|---|
| `root.json` | Committed lineage, revision, analyser, metadata configuration, live manifest descriptor, `head_tag`, retained manifests |
| `ids.bin` | Next `uint32` identifier counter; quarantined `(DocID, SourceKey, ReleasedRevision)` triples |
| `records.bin` | Deflate-compressed record cache, front-coded term dictionary, per-document records |
| `candidate.*`, `plan.json` | Prepared candidate state awaiting publication |
| `staging/` | Newly encoded public objects awaiting link into `--index-dir` |
| `journal.json` | Three-state crash recovery journal |

Public `.cbor.gz` objects live once in `--index-dir` and are never duplicated inside `--state`. State files update atomically via temporary file, `fsync` and rename, and decoders validate magic bytes, version headers, record lengths and bounds on open. [[incremental:5-18]]

`records.bin` stores, per live document, its `SourceKey`, `DocID`, `URL`, language profile, 32-byte fingerprint, `Fragment` descriptor, `FieldWords`, filters, sorts and delta-coded indices into a shared front-coded retrieval-key dictionary. Three readers keep common operations cheap: `ReadRecordsLight` skips packed field keys for no-op detection, selective mode unpacks keys only for changed or removed documents, and full mode expands all records. On R10k, private state measures 13.68 MiB, 9.0 percent of the public index.

Each document's fingerprint is a streaming SHA-256 over canonical CBOR for the analyser version, configuration, URL, document title and `Extraction` (`DisplayText`, tokens, anchors and fields). In the command line, HTML files and JSON Lines records are parsed and extracted as they stream in so `PrepareStream` can compute that hash; a Go caller holding a pre-built `Extraction` passes it directly. When fingerprint and URL match the cached record under an unchanged configuration, the writer drops the extraction immediately and skips term analysis, fragment encoding and scratch spooling. An HTML whitespace edit that leaves the extraction unchanged is a no-op. A change to a token’s weight or origin triggers analysis. [[cli-input:140-157]] [[cli-input:203-228]] [[cli-input:432-463]] [[incremental:20-23]]

Document identifiers are deterministic `uint32` integers. Removing a document places its `(DocID, SourceKey, ReleasedRevision)` in `ids.bin` quarantine while any retained manifest has `revision < ReleasedRevision`, keeping a retained identifier bound to the same source key. If the same `SourceKey` returns during quarantine, it reclaims its identifier; once all retained manifests reach `ReleasedRevision`, freed identifiers reallocate lowest-first in `SourceKey` byte order before `Next` advances. Any overlap between live and quarantined identifiers fails as corrupt state. [[deletion:3-7]]

## Incremental preparation

<!-- sec id=prepare deck="Changed documents dirty their old and new keys; clean parent leaves splice, unchanged chunks deduplicate, and no-ops exit without writes." claims="T29 T30 T68" -->

`PrepareStream` consumes changes one document at a time under the state lock, applying last-wins per `SourceKey`. With `--complete`, unmentioned live documents are removed; without it, streams upsert named documents and apply explicit JSON Lines `{"remove": key}` records. Changing `--metadata` or format minor requires `--complete`. Site scans skip hidden names, reject symlinks and non-regular files, verify opened-file identity with `os.SameFile` against concurrent replacement, and abort before mutating state on any read or parse error so a partial scan never triggers mass deletion. Changed extractions stay in memory up to 64 documents and spill to a deflate-compressed scratch file beyond that. [[cli:23-26]] [[cli-input:165-187]] [[incremental:20-24]]

When every document is unchanged, preparation exits with `Unchanged: true` and zero writes, leaving `head.json` and `root.json` untouched (0.82 seconds and 44.7 MiB resident on R10k). Otherwise `ids.bin` allocates and quarantines identifiers, and sort-field types are checked across all surviving and changed documents before staging: a live sort field given both numeric and string values fails with `sort_type_conflict` and writes nothing, freeing its type only when zero live documents hold that field. Up to four worker goroutines analyse changed documents while results sink in deterministic order. [[budgets:11-19]] [[query:78-85]]

Two term-assembly paths produce identical trees. A first build or configuration change streams occurrences to per-profile spools and runs bounded external sort with 32-way heap merge. An incremental build assembles postings for changed documents and marks every old key and new key of every touched document as dirty. `mergeParentProfileTerms` merge-joins dirty updates against the parent `Terms` tree in `--index-dir`: clean leaves splice by descriptor unread, dirty terms rebuild from surviving plus new postings, empty terms drop out, and when at most four documents in a profile changed, a chunked term whose touched `DocPosting` rows are unchanged passes through without walking its posting tree.

`Pages` trees reuse clean parent leaves the same way, keyed on touched `DocID`s. `Filters`, `Sorts`, `ProfileIndex` and `Manifest` rebuild from `CachedDoc` records each generation and deduplicate unchanged blobs by digest at the sink. `candidate.records.bin` streams to scratch and releases packed `FieldKeys` before external sorting begins, holding full-build R10k resident memory to 109.0 MiB.

## Publication and recovery

<!-- sec id=publish deck="Objects land first, head.json renames last, and a three-state journal settles crashes to a complete generation." claims="T5 T6 T31 T69" -->

`publish.Publish` locks `--state`, confirms that `root.json` and `candidate.*` still match `plan.json`, locks `--index-dir`, and writes `journal.json` in phase `prepared`. Staged objects and client assets link into `--index-dir` in batches capped at 4 MiB (or 512 files) with file and directory `fsync` barriers, writing the top-level `Manifest` last in its own batch and verifying every reachable object and client asset on disk before advancing the journal to `objects-written`. `ReplaceHead` then atomically renames `head.json`, the journal advances to `head-replaced`, and `PromoteCandidate` renames `candidate.*` over `root.json`, `ids.bin` and `records.bin` before clearing staging and the journal. That `head.json` rename is the single commit point.

![Publication journal](figures/publish.json "schematic · publication")

**Finding.** Objects land first and the head rename commits last; recovery settles to a whole generation on either side of the rename.

Crash recovery (`Settle`) runs automatically on every state-lock acquisition. Across `prepared`, `objects-written` and `head-replaced`, settlement hashes `head.json` on disk against `journal.HeadTag`: if the live head already matches (or phase is `head-replaced`), candidate state promotes idempotently and the journal clears; otherwise `root.json` and the parent generation stand untouched while uncommitted staging awaits discard. `DiscardCandidate` refuses to remove candidate state once its `HeadTag` is live. [[incremental:27-34]]

Remote deployment follows the same order. `manifests/`, `objects/` and `client/` send `Cache-Control: public, max-age=31536000, immutable` and serve pre-compressed `.cbor.gz` bytes without `Content-Encoding` so the client hashes stored bytes directly; `head.json` sends `Cache-Control: no-cache, must-revalidate` with `Last-Modified` suppressed so sub-second publications revalidate cleanly. A two-pass `rsync` uploads immutable files first and `head.json` second while retaining at least two generations, keeping in-flight reads of retained generations valid. `web.Handler` serves regular files only, rejecting hidden segments and symlinks at every path component. [[cli:23-27]] [[fs-trust:5-11]]

Garbage collection (`publish.GC`) blocks while `journal.json` records a pending publication; otherwise it keeps the newest `--keep N` committed manifests (default 2, minimum 1) plus explicitly pinned retained manifests, walks their reachable closure, reports unreferenced public files by default, and with `--apply` deletes them and prunes expired `ids.bin` quarantines without touching `head.json` or `--state/staging`. `tsuri check --deep` verifies `head.json` and the live manifest against private state, decodes every cached document's `Fragment`, and rebuilds `Terms`, `Filters`, `Sorts`, `Pages`, `ProfileIndex`es and `Manifest` without clean-leaf reuse from `records.bin` and the live `Terms` tree to confirm byte-for-byte digest identity; when `--site` or `--records` is supplied, the CLI also extracts the inputs and checks live document count, URLs and fingerprints against `records.bin`, without rebuilding postings from source tokens. [[deletion:8-13]] [[build-deep:28-98]] [[build-deep:113-197]] [[cli-deep:10-63]]

# Queries inside

<!-- part id=part-query tier="Part 3" art=host deck="Clause semantics, per-field ranking, phrases and prefixes, need waves, the read path priced in waves and bytes, compact results, trust, the worker, and cold against warm reads." -->

## Clause semantics

<!-- sec id=clauses deck="Every clause must match, each clause matches inside a single field, and phrase words require adjacent token slots." claims="T32 T33 T70 T71" -->

Query parsing splits on Unicode `White_Space` and CJK delimiters, toggling phrase mode on `"` (an unclosed quote runs to the end of the query). Words that analyse to zero terms drop out, a one-word phrase becomes a plain word, and an empty phrase drops. Unquoted words form independent AND clauses whose order and distance do not matter, and distinct clauses may match in different fields; a multi-word phrase must complete within a single field. Fields with `TotalWords == 0` issue no `Terms` lookups. [[syntax-code:50-77]] [[syntax-code:102-133]] [[query:124-128]]

Candidate generation intersects sorted `DocID`s across clauses before allocating score or position slices, sizing scratch from the matched-document count, independent of the maximum `DocID`. The clause with the smallest cross-field union upper bound seeds intersection while remaining clauses test completeness against those candidates; inverse document frequency still uses each unit's full pre-intersection document frequency. One `fieldMatcher` runs per `(clause, field)` pair and merges object needs into shared parallel waves, advancing a document's matched-clause count at most once per clause across all fields. [[query:5-18]]

Filters, facets and sorts run after matching, applying sparse filter predicates before loading sort rows and routing `SortLeaf` intervals only for surviving `DocID`s. Within a field, `Any`, `All` and `None` combine; across fields, predicates combine with AND, and an unknown field or value has an empty membership set. With query words present, filters remove non-matching documents without altering scores or positions; with no words and at least one non-empty `Any` or `All`, passing documents return with score 0 and empty positions; negation alone returns nothing. `Facets` counts the full filtered match set before pagination -- including zero-count values -- by scanning the profile's `Filters` tree, whereas `FilterValues` reads row headers without opening `MemberChunk`s; counts exceeding profile documents or disagreeing with traversal fail as `inconsistent`. Sort values compare numerically (`number`) or by UTF-8 bytes (`string`), placing documents with the field ahead of documents missing it in both directions; equal values, missing values and unknown sort fields break ties by profile request order across multiple profiles, then canonical URL rank (`URLRanks`), then ascending `DocID`. [[selection-code:198-251]] [[query:89-94]] [[selection-code:259-284]] [[selection-code:432-447]] [[ranking:24-32]] [[multi-code:285-320]]

## Ranking

<!-- sec id=ranking deck="Each field runs its own BM25 and the contributions sum; occurrence weights act as term frequency." claims="T9 T10 T34 T72" -->

`tsuri-ranking-v1` computes BM25 per `(clause, matching field, query word)` and sums the contributions, with `K1 = 1.2`, `B = 0.75` and `BodyWeight = 24.0`. Effective term frequency is summed occurrence weight divided by 24: body occurrences count 1×, titles 2×, `h1` through `h6` 7× down to 2×, and selected metadata 1×, placing field and heading emphasis inside BM25 saturation instead of multiplying scores afterward. At each `(doc, field, position)` slot, one occurrence wins: non-variant (`1.0`) ahead of variant (`0.5`), then maximum `weight * prefixFactor`. [[trees:21-25]] [[query:46-50]]

For a field with document count `N`, unit document frequency `df`, document field length `L` and mean length `avg`:

```
idf   = log1p((N - df + 0.5) / (df + 0.5))
score = idf * tf * (K1 + 1) / (tf + K1 * (1 - B + B * L / avg))
```

`log1p` stays positive when `df` exceeds `N / 2`, so common words contribute small positive scores instead of zeroing or inverting. Phrases receive no extra multiplier: after adjacency filtering, each phrase word scores on occurrences belonging to complete phrase matches. Conflicting per-document field lengths across postings, or a `NaN`, infinite or negative score, fail the query as `inconsistent`. [[ranking:12-12]] [[ranking:273-292]]

Page bounds validate before snapshot refresh or matching: zero-based non-negative `Offset`, `Limit` in `1..1000` (`0` defaults to `20`), and `Page == nil` returning all matches. Selection maintains a worst-first min-heap of at most `Offset + Limit` candidates (capped by profile document count) and materialises owned position and weight slices -- with `len == cap` equal to distinct positions -- only for returned hits. Offsets past `Total` return an empty slice alongside full `Total` and `Facets`. Equal relevance scores break ties in memory by profile request order, `URLRanks` and ascending `DocID`. Multi-profile requests (`Request.Profiles`) score within each profile's statistics, divide by that profile's maximum score (`score / maxScore`), merge globally, and sum `Total` and `Facets`. [[query:120-122]] [[multi-code:265-320]]

## Phrases, prefixes and CJK

<!-- sec id=phrases deck="Phrase candidates intersect before posting chunks open; prefixes match folded surfaces; CJK runs form adjacent phrases." claims="T35 T36 T73" -->

Phrase matching requires exact slot adjacency (`p, p+1, …`) within one field, with no slop parameter. Because positions index display tokens, compound parts of one token never satisfy consecutive phrase words, while body phrases may cross inline or block boundaries. Every complete match can supply counted positions. To bound I/O on stopword phrases, `fieldMatcher` defers chunked terms -- and inline first words exceeding 32 postings -- until every phrase word's `TermLeaf` is read, intersects `SummaryDocs` across all words in the phrase, and opens `IDs`-routed `PostingChunk`s for surviving candidate `DocID`s only; any word with zero documents short-circuits the remaining words. [[query:37-42]] [[matching-code:460-469]] [[matching-code:625-658]]

Prefix expansion matches the folded first surface, never the stem. Trailing `*` characters mark an explicit prefix word; inside quotes, asterisks are stripped with no effect. Automatic `Request.Prefix` modes apply to unquoted non-CJK words whose folded surface has at least two runes: `last` expands a trailing word not followed by whitespace, a quote or CJK punctuation; `auto` (the JavaScript default) expands that trailing unterminated word immediately and falls back to prefix matching when an earlier or delimiter-terminated word matches zero documents across all fields; `all` expands every eligible unquoted word. Matching selects exact occurrences at factor 1 plus any term whose key starts with the prefix, or whose key is a proper rune prefix of the typed prefix while a folded surface starts with it, weighted by `prefixRunes / targetRunes`. In addition to the exact term lookups, the reader loads `TermLeaf`s intersecting `[prefix, prefix + "\xff"]` plus exact leaves for each proper rune prefix of length `>= 1`, filtering rows by field; under `auto`, zero-hit fallback adds an extra wave only when exact matching returns nothing. [[syntax-code:78-98]] [[syntax-code:109-142]] [[query-code:402-438]] [[matching-code:260-289]] [[query:22-35]]

Contiguous unspaced CJK characters (`Han`, `Hiragana`, `Katakana`) parse into one adjacent-phrase clause so multi-character Chinese and Japanese queries match exact character sequences without a dictionary; a single CJK character forms a plain single-word clause, CJK tokens skip automatic prefix expansion, and whitespace-delimited Korean words follow the ordinary word path.

## Need waves

<!-- sec id=waves deck="The core suspends with deduplicated object needs; the host fetches each wave in parallel." claims="T4 T37 T74 T75" -->

The query core performs no I/O. `QueryCursor` and `DataBatchCursor` return either a finished response or a deduplicated `[]Need` wave naming each required path, token and byte limit; the host fetches the wave concurrently and supplies each need once with bytes or an error, resolving duplicate waiters from the decoded-object map. Unexpected, duplicate, stale or mismatched supplies fail immediately, and `DecodeRecord` validates digest, gzip framing, canonical CBOR, envelope, schema and parent routing bounds before any row is read.

Browser execution groups reads into a small number of sequential waves: two waves for cold bootstrap (`head.json`, then six immutable assets), one to three waves for `search()` across parallel clause and field matchers, and two waves (`PageLeaf`s then `Fragment`s) when `result.data()` resolves snippets.

When `CacheBytes > 0`, speculative prefetch trades extra bytes for fewer round trips: remaining level-one `TermLeaf` jobs, up to 15 sibling leaves on single-profile routes and 7 on multi-profile routes, and level-one `FilterLeaf` entries alongside the first single-profile matcher wave (`SortLeaf` routing waits until filtering fixes the surviving `DocID`s). Default host fetch concurrency is 16 in native Go and 24 in the worker. Browser snapshots expire after ten minutes (`ClientSnapshotLifetime`): an unchanged `head.json` renews the timestamp without refetching `Manifest` or dropping cached objects, while a new head clears cached objects and rejects `ResultReference`s from the old generation with `inconsistent`. [[query-code:362-399]] [[query-code:670-700]] [[multi-code:180-190]] [[selection-code:432-447]] [[query:108-110]]

`DefaultCacheBytes` bounds the decoded-object LRU at 32 MiB, charging `recordBytes + 512 + len(digest)` per entry; borrowed query scratch and heap rounding sit outside that accounting budget. Records larger than the limit are used without caching, negative `CacheBytes` disables retention, and `0` selects 32 MiB. Admission is request-atomic: objects decoded during an active operation enter `e.cache` as pending entries -- evicting oldest entries when needed to stay within `LimitBytes` -- and become resident only when `q.finish` succeeds. A failed, cancelled or replaced operation aborts and removes all of its pending entries so none remain cached, without restoring older resident entries evicted while staging. `q.seen` preserves descriptor identity across mid-request evictions, rejecting conflicting descriptors for the same digest before another fetch. [[objects:1-16]] [[objects:104-134]] [[objects:166-195]] [[objects:227-235]] [[query:104-110]]

Chunked-term score summaries shortcut chunk reads only for paged single-word clauses whose word yields one non-variant exact term key (`Page != nil`, one word, no prefix, one non-compound, non-variant exact key). Eligible matchers consume `SummaryDocs`, `SummaryPrimary` and `SummaryVariant` directly from `TermLeaf`, selection keeps up to `Offset + Limit` candidates, and `posJobs` then opens `IDs`-routed `PostingChunk`s for winning `DocID`s only, verifying reconstructed per-document weights against the summary within `1e-9`. Unpaged queries disable summaries because every hit needs positions, and paged scoring still scans all matching documents. [[matching-code:260-289]] [[matching-code:454-465]] [[query-code:441-518]] [[query-code:574-593]]

## The read path, wave by wave

<!-- sec id=readpath deck="Bootstrap takes two waves, search takes one to three, and snippets take two; transfer depends on the postings and leaves the query needs." claims="T48 T50 T51 T52 T76" -->

Cold read latency is governed first by sequential HTTP waves and second by transferred bytes: parallel requests inside one wave share a round trip, whereas successive waves wait on descriptors decoded from the wave before. On the R1k simulated wide-area link (25 milliseconds round trip, 20 megabits per second), captured with the earlier two-profile (`en` and `pt`) 299.2 KiB client build, recorded wave shapes are `[1, 6]` for bootstrap on every class, then search `[1]` for `single_term`, `[3]` for explicit `prefix` (`peend*`), `[1, 4]` for `common_word`, `[2, 5]` for `two_words` and `exact_phrase`, and `[2, 1, 3]` for `filtered_sort`. A two-word search after bootstrap therefore pays at least two round trips -- 50 milliseconds of network floor -- before transfer and decoding bring the measured search leg to 187.8 milliseconds. [[browser-perf:17-17]] [[browser-perf:24-35]]

![Query waves](figures/waves.json "schematic · read path")

**Finding.** Bootstrap takes two waves, search one to three, and snippets two; sequential wave count sets the cold latency floor on a wide-area link.

Bootstrap takes two waves. Wave one fetches `head.json` (620 bytes on R10k) with `no-cache` revalidation. Wave two fetches six immutable files in parallel: `tsuri.js`, `worker.js`, `wasm_exec.js`, `core.wasm`, `Manifest` and the active `ProfileIndex`. The current 11-stemmer and CJK client bundle is 362.1 KiB compressed (`core.wasm` is 351.3 KiB; the update added 62.9 KiB to the core and about 25 milliseconds of transfer at 20 megabits per second), and the R10k English `ProfileIndex` is 54.1 KiB. On the `SC-016` 10,000-page synthetic gate, cold bootstrap measures 77.5 milliseconds at the median and 95.7 milliseconds at the 95th percentile across seven requests; modal `<tsuri-search>` defers all seven until hover, focus or shortcut. [[browser-perf:17-17]] [[browser-runtime:20-28]] [[index-layout:11-11]] [[budgets:44-51]]

Search waves start with `TermLeaf`s. A single mid-frequency exact word completes in one wave (`[1]`) from inline postings or chunked summaries, and an explicit or trailing unterminated `auto` prefix over inline terms completes in one wider wave (`[3]`); under `auto`, an earlier or delimiter-terminated word that misses exact matching adds a fallback prefix wave. Common words (`[1, 4]`), two-word conjunctions (`[2, 5]`) and phrases (`[2, 5]`) take two waves -- `TermLeaf`s then winning or candidate `PostingChunk`s -- while `filtered_sort` takes three (`[2, 1, 3]`): `TermLeaf` plus prefetched `FilterLeaf`, then `SortLeaf` for surviving `DocID`s, then winning `PostingChunk`s. Across all six R1k wide-area classes, cold `search()` after bootstrap runs in 77.9 to 214.8 milliseconds against 325.5 to 564.0 milliseconds in Pagefind (2.0 to 4.3 times faster), because Pagefind defers WASM and `.pf_meta` downloads into the first search. [[browser-perf:9-9]] [[browser-perf:30-35]] [[query-code:402-438]]

The reader fetches routed leaves and postings, so transfer grows with their encoded sizes and the number of matching keys. On R10k (excluding static client files), cold search plus up to ten snippets transfers 236.6 KiB over 24 requests for a single mid-frequency word (2 open, 3 query and 19 page-leaf and fragment requests: 98.5 KiB query, 137.3 KiB snippets), 268.9 KiB over 28 requests for a five-character prefix, 493.1 KiB over 28 requests for an exact phrase with 4 hits, 576.4 KiB over 40 requests for `"the"` (452.5 KiB query), 605.7 KiB over 41 requests for two words, and 658.5 KiB over 42 requests when filtered and sorted. `resource-budgets.md` lists per-class ceilings from 280 to 700 KiB (about ten percent above measured), whereas the automated `SC-072` R10k check enforces one uniform outer cap across all classes of at most 7 dependent round-trip stages, 45 cold requests and 700 KiB, plus zero warm requests and bytes. [[budgets:30-42]] [[r10k-gate:122-128]]

Snippet resolution takes two waves because `Fragment` digests live in `PageLeaf`s outside `ProfileIndex`, costing 14 to 18 requests and 90.3 to 170.2 KiB for ten snippets on R1k. Pagefind inlines 12-character truncated fragment hashes in `.pf_meta`, fetches snippets in one wave, and is faster cold on five of six R1k wide-area classes (73.3 to 104.2 milliseconds over 9 to 10 requests against 152.3 to 207.0 milliseconds in Tsuri); on `common_word`, Pagefind transfers 260.2 KiB against 90.3 KiB and takes 246.8 milliseconds against Tsuri's 177.1 milliseconds. Inlining full 32-byte SHA-256 digests for 10,000 pages would add 320,000 raw bytes to `ProfileIndex` before encoding. With `Fragment`s cached, ten excerpts took 2.7 to 12.8 milliseconds in Chromium. [[browser-perf:39-51]]

| Stage | Waves | Requests, measured | Bytes, measured |
|---|---:|---:|---:|
| Bootstrap | 2 | 7 | 362.1 KiB bundle + 54.1 KiB profile |
| Single word search | 1 | 3 query requests on R10k | 98.5 KiB query |
| Common word search | 2 | 18 query requests on R10k | 452.5 KiB query |
| Phrase search | 2 | 18 query requests on R10k | within 493.1 KiB total |
| Ten snippets | 2 | 14 to 18 on R1k; 8 to 20 on R10k | 90.3 to 170.2 KiB on R1k |
| Warm repeat | 0 | 0 | 0 |

SHA-256 and gunzip validation run inside `core.wasm` over the compressed bytes once per fetched object before cache admission, avoiding `ReadableStream` plumbing and a 2.3× larger uncompressed copy across the JavaScript-to-WASM boundary. [[browser-runtime:16-16]]

## Compact results and excerpts

<!-- sec id=results deck="Search returns references; page data loads lazily, in batches, against the same generation." claims="T38 T39 T77" -->

`search` returns matching `DocID`s, scores, owned per-field positions and effective weights, and a generation-bound `ResultReference`; no URL, title, excerpt or `Fragment` descriptor is included, and `QueryCursor` reads zero `PageLeaf` or `Fragment` objects. `Positions` lists distinct counted positions ascending, paired in `Weights` with the maximum counted effective weight (`weight * factor`, including variant and prefix scaling, never summed across shared positions). Mutating a returned result never affects cached records or subsequent queries. [[query:100-100]] [[compact:5-8]]

`result.data()` checks `ResultReference.Generation` against the active manifest (rejecting stale generations as `inconsistent`) and verifies claimed field names and word counts against `ProfileIndex.FieldWords` and the loaded `Fragment` before returning data, never caching a forged reference. `MakeWeightedExcerpt` picks the earliest 30-token window with the greatest exact sum of distinct-position maximum weights (computed in a 2,176-bit fixed-point accumulator so float rounding cannot shift ties); zero weights stay highlightable without moving the window, empty position lists start at token 0, fragments of at most 30 tokens return whole, `…` (U+2026) marks clipped ends, and mismatched, negative or non-finite weights yield an empty excerpt. Highlight spans trim leading and trailing runes outside letters, numbers and marks, falling back to the full token span and keeping tokens with emoji or regional-indicator runes whole. Offsets return in both UTF-8 bytes and UTF-16 code units for JavaScript slicing. In a three-token window, one `h1` hit at weight 168 beats three body hits at 24 each, and weight 48 ties two body hits with the earliest window winning. [[query:53-70]]

Heading anchors (`h1`–`h6`) partition the fragment from each heading's `StartPosition` to the next heading or the end of the page. Each section containing a match produces a `SubResult` with anchor ID, heading title, `#anchor` URL and section-local weighted excerpt; matches before the first heading produce none. Title and `meta:<name>` matches produce field-labelled excerpts without inventing body highlights on title-only hits. [[query:57-67]] [[query:150-160]]

Concurrent `result.data()` calls in the same JavaScript microtask coalesce into one `dataBatch` worker request. `DataBatchCursor` deduplicates `PageLeaf`s in wave one and `Fragment`s in wave two, falling back to per-item `data` calls on batch error so individual error codes survive.

## Bootstrap and trust

<!-- sec id=trust deck="Trust anchors in the page and the chosen prefix; every later byte is verified against a digest." claims="T13 T14 T40 T78" -->

Because `head.json` is mutable and unauthenticated, trust anchors in the inline `tsuri-bootstrap-v1` script (at most 4,096 bytes) and the caller's `trustedOrigin` and `trustedPrefix`. Bootstrap fetches `head.json` with `cache: "no-cache"`, `credentials: "same-origin"`, `redirect: "error"` and a 4,096-byte cap, validates the `tsuri-head-v1` schema and `client/<16-hex>/tsuri.js` path under `trustedOrigin + trustedPrefix`, checks size and SHA-256 digest, and imports `tsuri.js` from a `blob:` URL; `format_major !== 3` fails as `incompatible_format` and unknown head schemas fail as `upgrade_bootstrap`. [[browser:10-14]]

Wave-two prefetches pre-start only on Format Major 3 heads for sibling client files and `^(manifests|objects)/<64-hex>.cbor.gz$` paths, aborting via `AbortController` if `tsuri.js` fails verification. `tsuri.js` verifies baked-in sizes and SHA-256 digests for `core.wasm`, `worker.js` and `wasm_exec.js` before starting the worker, compiles `WebAssembly.Module` once on the main thread, and transfers it so worker respawns re-download nothing. `client/dist/PROVENANCE.json` pins TinyGo, Go, LLVM and Binaryen versions, build flags, asset digests and the `internal/clientsrc` digest; `go test ./client` fails if assets are stale or if `core.wasm` links `net/http`, `crypto/tls`, `regexp`, `encoding/json` or `github.com/rivo/uniseg`. [[browser:5-14]]

Inside the worker, `tsuriFetch` permits only `head.json` and digest-shaped `manifests/` or `objects/` paths with per-need byte caps, and `WebAssembly.Module.imports` must match a 16-function synchronous WASI Preview 1 allowlist. `DecodeRecord` then enforces byte limits, SHA-256, single-member gunzip, canonical CBOR, envelope identity, structural invariants and parent routing bounds. Local filesystem paths enforce matching boundaries: `search.DirFetcher` confines reads beneath its root and rejects symlinks, `publish.Publish` and CLI scans reject symlinks, non-regular files and overlapping directories, and `highlightHTML` escapes all text, wraps only validated UTF-16 ranges in `<mark>` and restricts UI links to `http:` and `https:`. [[trust:11-17]] [[fs-trust:5-11]]

## The worker

<!-- sec id=worker deck="A synchronous TinyGo reactor with host-owned fetching, one operation at a time, and respawn on trap." claims="T41 T42 T79" -->

`core.wasm` compiles from `./client/go-core` with TinyGo 0.45.0 (`go1.27.5`, LLVM 22.1.4, `GOEXPERIMENT=nojsonv2`, `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`) and Binaryen 134 (`wasm-opt -Oz --converge`). Disabling the scheduler eliminates `poll_oneoff`, leaving only synchronous WASI Preview 1 imports (clocks, args, env, random, fd stubs and `EBADF` preopens) so the worker runs across Chromium, Firefox and WebKit without JavaScript Promise Integration or `COOP`/`COEP` isolation headers. The gzip-9 bundle totals 362.1 KiB (370,797 bytes): `core.wasm` 351.3 KiB, `tsuri.js` 4.8 KiB, `worker.js` 4.5 KiB and `wasm_exec.js` 1.5 KiB, communicating over bounds-checked linear memory via packed 64-bit `(ptr, len)` spans. [[browser-runtime:9-20]]

The reactor exports eight operation kinds: `open`, `query`, `data`, `analyseDocument`, `analyseQuery`, `profiles`, `filterValues` and `dataBatch`. One operation executes at a time; `worker.js` serialises incoming requests through a FIFO queue, fetches `next_batch` waves at `MAX_CONCURRENCY = 24`, supplies responses in deterministic need order, and consumes prefetched `head.json`, `Manifest` and `ProfileIndex` bytes on `open` so bootstrap needs no duplicate requests. Structured host errors such as `not_found` and `size_limit` pass into the reactor intact. [[browser:10-14]] [[browser-runtime:12-14]]

Any WASM trap or protocol violation terminalises the worker, aborts in-flight fetches and rejects queued promises with `worker_failed`; unless `recover: false` was set, the next call spawns a fresh worker from the compiled `WebAssembly.Module`. Native `search.Engine` concurrency follows the same single-operation contract: parallelism happens inside one operation across matchers and host fetches, starting a new query, data or metadata call closes unfinished work of the other kinds, and stale or foreign supplies fail without corrupting subsequent calls. [[query:156-156]] [[browser:13-13]]

## Cold, warm and cached

<!-- sec id=cold-warm deck="Cold queries pay wave round trips and compilation, warm queries pay scoring and excerpts, and repeat queries fetch zero bytes." claims="T49 T53 T54 T80" -->

The end-to-end cold measurements include worker startup and compilation. A warm query runs against a live worker with `ProfileIndex` and previously visited leaves resident in the 32 MiB cache. Every recorded R10k warm repeat fetched zero bytes. [[browser-runtime:20-37]] [[budgets:42-42]]

On R10k loopback with top-10 `search()` plus ten concurrent `result.data()` snippets, Chromium cold medians span 308 milliseconds for `prefix` (1,080 hits), 309 for `single_term` (1,050 hits), 376 for `exact_phrase` (4 hits), 428 for `two_words` (1,050 hits), 482 for `common_word` (7,062 hits, every English page) and 508 for `filtered_sort` (2,068 hits); Firefox spans 449 to 700 milliseconds and WebKit 300 to 626. On the `SC-016` synthetic unpaged gate, cold first result measures 235.8 milliseconds at the median and 606.2 milliseconds at the 95th percentile beneath a 5,000-millisecond ceiling. Over a wide-area network each sequential wave adds one round trip. [[browser-runtime:22-39]] [[budgets:44-51]]

When the worker is warm, scoring and excerpt selection dominate: the same six R10k classes run at medians of 7.4 milliseconds (`prefix`), 14.3 (`single_term`), 21.2 (`two_words`), 27.8 (`common_word`), 29.7 (`filtered_sort`) and 48.7 (`exact_phrase`) in Chromium, peaking at 3.5 to 14.0 MiB of worker WASM linear memory. Because `ClientSnapshotLifetime` is ten minutes, interactive sessions issue zero `head.json` revalidations between searches inside that window. [[browser-runtime:28-37]]

Caching operates at two layers: the browser HTTP cache retains immutable digest-named objects across page loads for a year while revalidating `head.json`, and the worker's 32 MiB decoded-object LRU avoids gunzip and CBOR decoding within a session. Speculative sibling and filter-leaf prefetch runs only when `CacheBytes > 0`, trading extra bandwidth on misses for fewer wide-area round trips.

Unpaged queries (`page: null`) materialise positions for every match: on `SC-016`, returning 10,000 hits plus a first snippet peaks at 160.0 MiB of WASM memory against 14.0 MiB for paged top-10 R10k queries. Contiguous occurrence slices and 4,096-position result slabs prevent quadratic TinyGo allocator walks on the unpaged path, while paged queries avoid bulk materialisation altogether. [[budgets:48-51]] [[browser-runtime:15-15]]

## Where reads are slow

<!-- sec id=slow-reads deck="On R1k, Pagefind leads on warm phrases and rare terms. Tsuri leads on warm common words." claims="T55 T56 T57 T81" -->

Warm exact phrases and low-document-frequency terms are slower than in Pagefind. On R1k -- 1,000 pages, about 2.0 million words, 70 percent English and 30 percent Portuguese, two metadata fields, three filters, two sorts, a fresh browser context per cold query and 15 warm iterations -- Pagefind answers warm rare-term and exact-phrase queries in 1.6 to 4.0 milliseconds against 7.0 to 33.0 milliseconds in Tsuri. Warm `exact_phrase` (`"the peend"`) medians are 29.5 milliseconds in Chromium against 1.6, 33 in Firefox against 2, and 26 in WebKit against 2. Candidate intersection bounds which chunks open, yet each candidate document still runs per-field occurrence-list adjacency checks, and Format Major 3 stores no phrase index or positional skip list. [[browser-perf:15-22]] [[browser-perf:30-35]]

Eager bootstrap trades startup time for a faster first search leg. Pagefind initialises its lazy stub in 50.7 to 61.3 milliseconds and defers WASM and `.pf_meta` downloads into `search()`; Tsuri spends 239.0 to 274.7 milliseconds on its `[1, 6]` bootstrap (captured with the 299.2 KiB two-profile client) and then runs `search()` 2.0 to 4.3 times faster. Summing bootstrap, search and ten snippets on the R1k wide-area link, Tsuri finishes faster end-to-end on `common_word` (577.3 against 872.1 milliseconds). Pagefind leads on the other classes: `single_term` (518.6 against 465.7 milliseconds), `prefix` (550.4 against 449.5), `exact_phrase` (622.9 against 515.5), `two_words` (642.0 against 609.0) and `filtered_sort` (683.8 against 663.9); the current 362.1 KiB bundle adds about 25 milliseconds at 20 megabits per second. Modal `<tsuri-search>` avoids bootstrap on pages where nobody searches, while the static payload still reflects 11 stemmers, CJK segmentation and the full query core (362.1 KiB compressed against Pagefind's 155.3 KiB). [[browser-perf:11-17]] [[browser-perf:28-35]] [[pagefind:3-3]]

Cold snippet retrieval pays two waves (`PageLeaf` then `Fragment`) against Pagefind's single wave, trailing at 152.3 to 207.0 milliseconds against 73.3 to 104.2 milliseconds on five of six R1k wide-area classes and leading only on `common_word` (177.1 milliseconds and 90.3 KiB against 246.8 milliseconds and 260.2 KiB). Inlining truncated fragment hashes into `ProfileIndex` would save that wave only if the format also changed how descriptors store and verify full digests. [[browser-perf:39-51]] [[index-layout:12-12]]

High-frequency words reverse the warm gap: `"the"` runs in 10.0 to 13.0 milliseconds across Chromium, Firefox and WebKit against 121.0 to 189.0 milliseconds in Pagefind (9.7 to 14.5 times faster), because `TermLeaf` score summaries rank every document without unpacking occurrences. Warm `two_words` (14.1 to 16 milliseconds against 34 to 52) and `filtered_sort` (10.9 to 14 against 36 to 53) also lead. Paying bootstrap and summary generation up front bounds query work on dense match sets without helping sparse or adjacency-bound queries. [[browser-perf:9-11]] [[browser-perf:30-35]]

Prefix cost grows with matched key-range width and prefix rune length, since exact, range and proper-prefix lookups all run. Under `auto`, a trailing unterminated word expands immediately, whereas earlier or delimiter-terminated words skip range scans when exact matching hits and pay an extra wave only on zero exact matches. On R10k in Chromium, a five-character prefix is the fastest warm class at 7.4 milliseconds and transfers 268.9 KiB cold over 28 requests -- above the 236.6 KiB single-word class (24 requests) and well below the 576.4 KiB common-word and 605.7 KiB two-word classes, because the range scan reads contiguous `TermLeaf`s. The reference benchmark has no separate two-rune prefix class. [[budgets:30-42]] [[browser-runtime:28-37]] [[matching-code:260-289]]

# Assessment

<!-- part id=part-assessment tier="Part 4" art=plain deck="Write amplification, architectural trade-offs, ratified resource budgets and operational limits." -->

## Write amplification

<!-- sec id=amplification deck="A typo writes 8 objects and a three-word insert writes 373; absolute positions explain the gap." claims="T11 T12 T43 T82" -->

On R10k, a one-page typo edit writes 8 objects totalling 112.6 KB (0.07 percent of the public index), whereas a one-page three-word insert writes 373 objects totalling 4.64 MB (2.9 percent). Absolute token positions cause the jump.

![Write amplification](figures/amplification.json "schematic · assessment")

**Finding.** A typo writes 8 objects and a three-word insert writes 373, because absolute positions shift for every later term in the page.

Replacing one word with another leaves later token positions unchanged, so only the old and new stems alter their postings alongside the page's `Fragment`, `PageLeaf`, ancestor nodes, `ProfileIndex`, `Manifest` and `head.json`. Inserting words shifts every subsequent token position in the field: on a 2,000-word page, hundreds of distinct terms change their position deltas, dirtying every `TermLeaf` that holds one of them and rebuilding `RolePostings` trees for chunked terms among them (though unchanged `PostingChunk`s deduplicate by digest at the sink).

Two implementation details widen merge work before deduplication narrows disk writes. First, incremental preparation marks every old and new key of a touched document dirty instead of diffing per-key postings up front; on a typo most dirty terms reassemble identically and reuse parent `TermLeaf` descriptors, keeping output at 8 objects. Second, content-defined re-cutting can shift a leaf boundary into an adjacent leaf, handled by a one-leaf lookahead on each side during `BuildSplicedStream`.

Insertion offset matters more than insertion length: appending three words at the end of a page costs roughly a typo edit, while inserting at token 0 shifts the entire page. Mean written object size stays stable -- about 14.1 KB per object on the typo and 12.4 KB on the insert -- so the insert writes more leaves at similar size. On the 2,500-page comparison corpus, the same three-word insert caused Pagefind to rewrite 143 of 145 English `.pf_index` files (98.6 percent of chunks, 4.67 MB). On R10k, adding or removing one page takes 16.7 to 20.4 seconds against a 24-second ceiling, and a ten-page edit takes 25.8 seconds against a 30-second ceiling. [[budgets:11-19]] [[pagefind:39-44]]

Alternative position encodings trade insert churn against read or storage cost: resolving positions from `Fragment`s at query time would turn phrase matching into fragment fetches; gapped or fractional positions inflate deltas and require periodic rebalancing; block-relative positions complicate cross-block phrases. Tsuri keeps immutable content-addressed chunks and exact field-local positions, accepting multi-leaf rewrites on early-page inserts.

## Trade-offs

<!-- sec id=tradeoffs deck="What each architectural choice buys, what it costs, and how Tsuri bounds the cost." claims="T44 T45" -->

| Design choice | Guarantee gained | Cost and compensating mechanism |
|---|---|---|
| Content-defined chunking | Edits re-cut nearby leaves; clean leaves splice unread | Boundary shifts require one-leaf merge lookahead |
| Absolute positions in postings | Phrase and excerpt queries resolve inside `Terms` | Early-page inserts shift later terms and dirty leaves |
| Score summaries on chunked terms | Paged single-key exact words score from `TermLeaf` | Summaries must match chunks; winner reconstruction is checked |
| Compact results, lazy `data()` | `search()` skips `PageLeaf` and `Fragment` reads | Cold snippets pay two waves (`PageLeaf` then `Fragment`) |
| Eager `[1, 6]` bootstrap | First `search()` runs against a compiled, warm worker | Initial load pays two waves; modal UI defers until intent |
| Single writer, journal, head rename | Atomic generation switch and deterministic crash recovery | No concurrent or distributed indexing |
| Live-only generations | Zero tombstone filtering during queries | Deleted `DocID`s quarantine in private `ids.bin` |
| Synchronous WASI reactor | Shared Go engine in native and browser without `COOP`/`COEP` | One operation at a time; host drives parallel wave fetches |

Warm exact-phrase search is Tsuri's weakest measured class against Pagefind because per-field occurrence-list adjacency checks cost more CPU than Pagefind spends on R1k. `tsuri check --deep` rebuilds public trees from `records.bin` and the live `Terms` tree -- and when given `--site` or `--records`, verifies extracted document counts, URLs and fingerprints against `records.bin` -- without re-deriving postings from source tokens, so it cannot detect every error in posting generation. Property suites, differential checks against independent oracles, crash-recovery fault injection, bounded `format` and `analysis` fuzzing, and Chromium, Firefox and WebKit suites cover that gap. [[build-deep:60-98]] [[build-deep:113-197]] [[cli-deep:10-63]] [[agents:23-30]]

## Budgets and limits

<!-- sec id=budgets deck="Ratified ceilings and measurements for indexing, storage and browser queries, followed by architectural limits." claims="T46 T47 T83" -->

Indexing and storage budgets are ratified on two CPU cores inside a 1 GiB cgroup with swap disabled and `GOMEMLIMIT=800MiB`. Full build and local publication on R10k have ceilings of 180 seconds and 256 MiB resident and measure 155.2 seconds and 109.0 MiB resident (529.4 MiB cgroup peak including OS page cache); on R5k the ceilings are 90 seconds and 192 MiB and measure 73.5 seconds and 79.4 MiB. On R10k, a one-page edit must finish within 10 seconds (measured 5.85 to 7.50 seconds), a one-page add or remove within 24 seconds (measured 16.7 to 20.4 seconds), a ten-page update within 30 seconds (measured 25.8 seconds), and a no-op update within 1 second with zero written objects (measured 0.82 seconds). Public index bytes must stay within 0.95 times source HTML and measure 0.92 times (151.62 MiB: 85.63 MiB fragments and 65.99 MiB search trees); private `.tsuri` state must stay within 25 percent of public bytes and measures 9.0 percent (13.68 MiB). [[budgets:7-28]]

Browser gates in `browser-budgets.json` cap the compressed client bundle at a 3 MiB hard limit alongside a 380 KiB maintainer target (measured 362.1 KiB), cold first result on the `SC-016` 10,000-page synthetic unpaged suite at 5,000 milliseconds at the 95th percentile (measured 606.2 milliseconds; median 235.8), warm 95th percentile at 1,000 milliseconds (measured 287.3; median 54.9), and peak worker WASM memory at 512 MiB (measured 160.0 MiB unpaged and 14.0 MiB on paged R10k queries). For R10k cold transfer, `resource-budgets.md` lists per-class ceilings from 280 KiB and 24 requests (single word with ten snippets) to 700 KiB and 42 requests (filtered and sorted), whereas the automated `SC-072` harness enforces one shared outer cap across every query class: at most 7 dependent round-trip stages, 45 cold requests and 700 KiB, plus zero warm requests and bytes. Regressions in smaller query classes that stay beneath 700 KiB and 45 requests violate the documented per-class target without tripping `SC-072` directly. [[budgets:30-51]] [[r10k-gate:122-128]]

Query syntax is bounded to words, quoted exact phrases, `*` prefixes and contiguous CJK runs, with filters, sorts and facets passed as request options. Tsuri implements no edit-distance typo tolerance, proximity or slop operator, boolean or field-scoped query syntax, vector search, or concurrent or distributed indexing. Hard format and runtime limits cap HTML inputs at 8 MiB, stored records at 8 MiB, decoded records at 16 MiB, B-tree height at eight levels and explicit page limits at 1,000. On the R20k stress profile -- about 20,000 pages and 40 million words -- the writer must either complete or fail cleanly inside a 1 GiB cgroup without corrupting state.
