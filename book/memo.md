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

Tsuri compiles a static site into a set of immutable, content-addressed objects and answers queries from those objects without a search server. The writer streams documents one at a time, analyses text into field-local terms with positions, sorts occurrences externally, and cuts every collection into a content-defined B-tree whose boundaries are a pure function of its sorted keys. The reader is the same Go code in two hosts: a native library and a synchronous WebAssembly reactor in a Web Worker, and it never performs input or output itself. It suspends by returning batches of object needs, and the host fetches them in parallel waves. <!-- claims: T1 T2 T3 T4 -->

<h3>Findings</h3>

1. **The index is a generation, and one rename publishes it.** Every object except `head.json` is immutable and named by its SHA-256 digest. A journal records preparation, object writing and head replacement, so a crash at any point recovers to the parent generation or the candidate, never a mixture. [Publication and recovery](#publish) <!-- claims: T5 T6 -->
2. **Chunk boundaries follow content, not offsets.** Leaf cuts are decided by a hash of each key and a size-proportional probability, so a small edit re-cuts only leaves near the edit and clean leaves are spliced into the next generation by descriptor, unread. [Content-defined trees](#trees) <!-- claims: T7 T8 -->
3. **Ranking needs no extra fetches, and reads are priced in waves.** Each language profile embeds document lengths, field word counts and canonical URL ranks, and chunked terms hold per-document score summaries, so a paged query scores every match from term leaves alone and opens posting chunks only for the winning page. Measured on R10k, a top-10 search with ten snippets runs 308 to 508 milliseconds cold and 7 to 49 milliseconds warm in Chromium on loopback; a warm repeat fetches zero bytes. [The read path, wave by wave](#readpath) <!-- claims: T9 T10 T48 T49 -->
4. **Positions are the write-amplification term.** A one-word typo writes 8 objects on the reference corpus; a three-word insert writes 373, because absolute token positions shift for every later term in the page and each affected term dirties its leaf. [Write amplification](#amplification) <!-- claims: T11 T12 -->
5. **The browser core holds no authority and no network stack.** A small inline bootstrap verifies the client entry by digest, the worker fetches only digest-shaped paths, and the core validates every supplied object before use. [Bootstrap and trust](#trust) <!-- claims: T13 T14 -->

<h3>Limits</h3>

Tsuri matches stems, accent-folded variants, prefixes, exact phrases and contiguous CJK character runs. It has no edit-distance typo tolerance, no proximity or slop operator, no boolean or field-scoped query syntax, and no vector search. The writer is a single local process; there is no concurrent or distributed indexing. <!-- claims: T15 -->

<!-- /summary -->

<!-- front -->

## Scope and reading order

This book explains how Tsuri works at the level an engineer needs to modify it: the object format, the indexing pipeline, the incremental writer, the query engine and the browser runtime. Statements about behaviour cite the source tree at the revision named in the sources table. Measurements come from the reference corpora defined in the resource budgets: R10k is 10,000 pages and 19.88 million words, and R1k and R5k are the smaller profiles used for browser comparisons.

Part 1 covers the problem, the tenets and the surfaces. Part 2 covers indexing: extraction, analysis, the format, the trees, private state, preparation and publication. Part 3 covers queries and read performance: clauses, ranking, phrases and prefixes, need waves, the read path priced wave by wave, compact results, trust, the worker, cache behaviour and the slow query classes. Part 4 covers write amplification, trade-offs, budgets and limits.

Diagrams use fixed roles: blue for code and processes, teal for stores and trees, violet for documents and terms, amber for admission and verification, green for external effects and the network, and rose for refusals and faults. Solid lines are current behaviour.

<!-- /front -->

# Starting points

<!-- part id=part-start tier="MODEL" art=containment deck="Why a static site needs a compiled index, the rules Tsuri follows, and the surfaces it exposes." -->

## The problem

<!-- sec id=problem deck="A search index for a static site must be small to fetch, cheap to update and safe to serve from a cache." claims="T1 T16 T58" -->

A static site has no query server. Search runs in the browser tab, against files from a static host or a content delivery network. Transfer sets the first limit: typing one word should fetch kilobytes. Update cost sets the second: editing one page of a ten-thousand-page archive should rewrite a small fraction of the index, since each rewritten object is an upload and a cache invalidation. Build memory sets the third: indexing runs on the machines that generate the site, so loading the corpus into memory is out.

Cumulative-token chunking handles transfer on small sites and fails at archive scale. A three-word edit near the start of the alphabet shifts cut points across almost every index file on the next deploy. Measured on a 1,000-page corpus, Pagefind v1.5.2 exceeded a 750 MiB cgroup and peaked at 806.0 MiB in a 1,050 MiB cgroup, finishing in 4.77 seconds; Tsuri peaked at 106.6 MiB on the same corpus. Tsuri instead defines boundaries by content, streams documents one at a time, and caches a fingerprint per document so unchanged pages cost a hash check. [[readme:14-21]] [[browser-perf:15-18]]

On R10k, indexing 10,000 pages peaks at 109.0 MiB of process memory on two cores. A one-page typo edit finishes in 5.85 seconds and writes 8 objects totalling 112.6 KB, 0.07 percent of the public index. A no-op run finishes in 0.82 seconds and writes zero bytes. The smaller R5k profile, 5,000 pages and 9.91 million words, builds in a measured 73.5 seconds at 79.4 MiB. [[readme:18-21]] [[budgets:9-17]]

## Tenets

<!-- sec id=tenets deck="One writer, one format, live documents only, and output that does not depend on the path taken to produce it." claims="T2 T17 T18" -->

One writer, one format. Format Major 3 is the only layout; readers reject other majors by name and no legacy shim exists. Local mutations serialise through file locks over the state and index directories. State, index, source and export directories must be pairwise disjoint after symlink resolution, and state and index paths have no defaults. [[agents:26-33]]

Output depends on the live document set, configuration and lineage, and on nothing else: full and incremental builds produce byte-identical objects, in any input order, at any worker count. Canonical encoding, sorted collections, content-defined cuts and in-order sinking of parallel work hold that line. A deep check rebuilds collections without clean-leaf reuse and compares digests.

Published generations hold live documents only. No tombstones, deletion logs or empty leaves are emitted; deletion is absence from the next generation. A released identifier sits in private quarantine while any retained manifest could still reference it.

Bytes from disk or network are untrusted until digest, framing, schema, range and count checks pass. Bytes the process encoded itself, and digest-addressed private cache entries, skip re-decoding. In the tree layer, trusted and untrusted items are different types, so a caller cannot pass one where the other belongs.

Memory stays bounded by spooling. Changed documents, term occurrences, sort runs, candidate records and publish batches spill to scratch files with fixed buffers. What stays in memory scales with documents, not words: per-document summaries, identifier and URL maps, and level-one tree entry lists.

## Surfaces

<!-- sec id=surfaces deck="One Go module provides the library, the command line, the browser loader and the search component." claims="T3 T19 T59" -->

Tsuri is a pure Go module with `CGO_ENABLED=0` and two runtime dependencies: an HTML5 parser used only during indexing, and Unicode normalisation used in both hosts. The public packages divide by host. Analysis, format, tree and search link into the browser core. Index, state, build and publish are writer-only. Client embeds the browser assets, and web provides a local preview server and a bounded HTTP fetcher. [[architecture:9-21]]

The command line indexes an HTML directory or JSON Lines records, serves a preview, searches an index, checks it and exports it. The browser surface is a headless loader that returns a search function, plus a `tsuri-search` custom element with inline and modal forms, facet chips and heading-anchor links. The Go surface is a request and response pair with a caller-supplied fetcher, so a native program can search a directory, an HTTP host or an embedded copy of an index with the same engine the browser runs.

| Surface | Entry point | Host |
|---|---|---|
| Indexing | `tsuri update` with explicit state and index directories | Local writer |
| Native search | `search.Run` or a long-lived `search.Engine` | Go program |
| Browser search | `TsuriBootstrap.load` then `search` and `result.data()` | Web Worker |
| Search component | `tsuri-search` element | Page |
| Preview | `tsuri serve` | Local HTTP server |

The command line splits preparation from publication. `prepare` streams input, skips unchanged fingerprints and stages candidate objects under the state directory without touching the index directory; `publish` links the staged objects and renames the head; `update` runs both. `check` verifies the head, manifests, profile indexes and every reachable object, and `--deep` rebuilds without clean-leaf reuse. `export` copies the exact live closure into an empty destination and verifies the copy. `gc` lists unreferenced files and deletes them only with `--apply`. Every command prints one JSON object on standard output and exits 0, or a JSON error object on standard error with exit 2 for usage errors and 1 otherwise, so scripts never parse prose. [[cli:5-21]]

A generation written by the command line reads back through the library, the worker and the component with no conversion, and a query over a local directory returns the same ranking, totals and excerpts as the same query over a content delivery network. Version skew surfaces as an error: the head names a compatible client entry, unknown format majors are rejected by name, and a bootstrap schema mismatch asks for a loader upgrade.

The component surface is a `tsuri-search` custom element with light and dark custom properties, debounced typeahead, arrow-key, enter and escape navigation, facet chips, section sub-results and an optional modal dialog on the command-K or control-K shortcut. Modal instances defer loading until hover, focus or shortcut. The Go surface offers a one-shot `search.Run` with a caller fetcher and a long-lived engine holding the decoded-object cache and snapshot; the JavaScript surface defaults to prefix `auto` and a page limit of 20, with profiles, filters, facets and sorts as options. [[browser:10-14]]

Writer options fix the index shape: state and index directories, metadata selection, filter and sort fields, retention count. Changing shape requires complete input on the next update, since a sparse update cannot prove unmentioned documents still match. Reader options -- profiles, page window, filters, facets, sort, prefix mode -- apply per query and cost nothing at index time.

# Indexing machinery

<!-- part id=part-index tier="INFRA" art=commit deck="Extraction, analysis, the object format, content-defined trees, private state, incremental preparation and atomic publication." -->

## Extraction

<!-- sec id=extraction deck="HTML becomes display text with weighted tokens, anchors and typed fields; attributes carry the author controls." claims="T20 T21 T60 T61" -->

Extraction turns one HTML page into display text, a token list with byte offsets and positions, heading anchors, and typed fields. Input over 8 MiB fails with a typed error before parsing. The content root is the outermost element marked as the body; a marked element inside another marked element belongs to the outer root, and root discovery skips excluded subtrees, so an excluded mark cannot suppress eligible content. Without an eligible mark, extraction uses the document body, then the document node. Eleven element kinds never contribute text, tokens or anchors: `head`, `style`, `script`, `noscript`, `label`, `form`, `svg`, `footer`, `nav`, `iframe` and `template`. An ignore attribute excludes any other element, whatever its value, recognised or not. Every author attribute exists in two spellings, `data-tsuri-` and `data-pagefind-`; when both are present the Tsuri spelling wins, so a site marked up for Pagefind indexes without changes. [[extraction:16-33]]

![Indexing pipeline](figures/pipeline.json "schematic · architecture")

**Finding.** Documents stream one at a time; unchanged pages exit at the fingerprint check, and only changed pages pay extraction, analysis and sorting.

Display text is built rune by rune with a packed style per rune, a weight byte and an origin code, at most four bytes of temporary style data per rune including unused capacity and a fixed 1,024-byte allowance. Every run of Unicode whitespace, U+00A0 included, collapses to one U+0020. U+200B, U+2060 and U+FEFF are deleted without splitting tokens; U+200C and U+200D stay, for emoji and scripts that need joiners. Adjacent inline elements join, so `in<span>line</span>` is one token. Block elements, `br` and `img` insert boundaries; table headers and rows count as blocks, so adjacent cells do not fuse into one word. [[extraction:22-27]] [[extraction:38-50]]

Weights are integers on a body unit of 24. Headings take 168, 144, 120, 96, 72 and 48 by level, unless an explicit weight encloses them. A weight attribute multiplies the unit by a factor clamped to 0 to 10; a positive factor yields weight at least 1, zero or negative yields 0 -- indexed, unscored -- and an unparseable value falls back to 24. Values named by an index-attributes list enter the token stream before the element content, at the enclosing weight, with attribute origin; other attributes, `img` `alt` included, are not indexed.

A display token is a space-delimited run holding at least one letter, number, mark or other symbol. A run of punctuation alone stays in display text and takes no position, so a phrase can span it. A token takes the weight and origin of its first such character. Each Han, Hiragana or Katakana character, with trailing combining marks, becomes its own token; CJK and fullwidth punctuation delimit. Anchors record the first occurrence of each element identifier, whitespace stripped, duplicates dropped, identifiers containing U+0000 ignored. Start position is the first token starting inside the element, end position the first token starting after it; an element without tokens has equal start and end. [[extraction:26-33]]

Field attributes are read on every element in the document, inside or outside the content root and inside ignored elements. A value is `name` or `name:value`, split at the first colon, both parts trimmed; without a colon the value is the element text. An empty name or value, or one containing U+0000, contributes nothing. Filter values accumulate as a set; the first metadata or sort value in document order wins. A sort value is a number only when it matches a strict decimal grammar -- optional minus, digits, optional fraction, optional exponent, finite as a double -- so a leading plus, surrounding whitespace, an incomplete decimal and non-ASCII digits all make it a string. Title precedence runs from an explicit metadata title, through a record title and the document title, to the first heading and finally the URL; without a metadata title, extraction leaves the title field unset and the consumer value applies. [[extraction:33-48]] [[fields:3-7]]



## Analysis

<!-- sec id=analysis deck="Eleven stemmers, accent variants, compound parts and emoji share one position space per field." claims="T22 T23 T62 T63" -->

Analysis converts display tokens into retrieval terms, by language profile. Selection uses the lower-cased primary BCP 47 subtag of the document language, taken from the `lang` attribute of the `html` element, or `unknown` when absent. Norwegian `nb` and `nn` map to the `no` profile. Chinese, Japanese and Korean get dedicated unstemmed profiles; any other language falls to `unknown`, which normalises to NFC, folds case, strips combining marks and folds Greek final sigma to sigma. [[analysis:5-22]]

| Profile | Key derivation |
|---|---|
| `en` | Fold accents (NFD, strip marks, NFC), then stem. One key. |
| `pt` | Restore unaccented `-cao`, `-coes`, `-oes`, `-aes`, `-ao` endings, normalise `-ões`, `-ães`, `-ãos` to `-ão`, stem, fold; emit a variant key when the folded surface stems elsewhere. |
| `de es fr it nl sv no da fi` | Stem the lower-cased NFC surface, fold the stem; emit a variant key when distinct, as with `Bücher` and `bucher`. |
| `zh ja ko` | No stemming. NFC, folding, per-character CJK tokens. |
| `unknown` | No stemming. NFC, case folding, mark removal, final-sigma folding. |

English folds first and emits one key because English accents are decoration on loanwords. The other stemmed profiles stem first, since the accent can carry morphology, and emit the folded-surface stem as a variant term at the same position when it differs. An accented word is retrievable from both spellings; a match through a variant key, on either the document side or the query side, scores at half value, which prefers the spelling typed. [[analysis:9-15]] [[query:44-49]]

Up to three term kinds share one display-token position. The word term is the stemmed key. Compound parts split the token at non-word runs and case transitions, including the `HTTPServer` boundary, so an identifier is findable by its parts, weight divided among them. Emoji terms come from UAX #29 extended grapheme clusters starting with an other-symbol or a regional-indicator flag, at full token weight. Pure lower-case ASCII tokens skip compound and emoji analysis, and a small direct-mapped cache memoises repeated tokens within a document. Query text passes through the identical code.

Positions are field-local: body at index 0 and weight 24, title at index 1 and weight 48, each selected metadata field from index 2 at weight 24. All fields of a profile share one terms tree keyed by retrieval key plus field index, so exact and prefix lookups across fields run in one wave while positions stay disjoint and a phrase cannot cross a field boundary. Several terms at one position compete during scoring; one occurrence counts. [[fields:3-7]]

## The object format

<!-- sec id=format deck="Ten object kinds in one deterministic envelope; one mutable head names an immutable generation." claims="T24 T25 T64 T65" -->

Every public record is a single gzip member, OS byte 255, level 6, containing deterministic CBOR of the shape `["tsuri", 3, 0, kind, payload]`: magic, major 3, minor 0, kind, payload. A descriptor is `[kind, digest, stored size, decoded size]`, the digest being SHA-256 over the stored bytes, with hard caps of 8 MiB stored and 16 MiB decoded. Decoding runs in a fixed order and allocates no row slices early: descriptor validity, byte limits, exact stored length, digest, bounded single-member gunzip with CRC, envelope identity, allocation-free schema preflight, canonical CBOR round-trip check, then structural and parent-context validation. An unsupported major is rejected by name before the payload is decoded. Objects live under `manifests/` or `objects/` by kind. The only mutable public file is `head.json`, 620 bytes measured against a 4 KiB ceiling, naming the active manifest, per-profile descriptors and the compatible client entry. [[architecture:23-37]] [[format:5-10]] [[budgets:21-28]]


Ten kinds, numbered 1 to 10, and six tree roles, numbered 1 to 6. There are no private CBOR kinds; private state uses binary files of its own. [[format:11-26]]

| Kind | Role | Contents |
|---|---|---|
| 1 Manifest | none | Lineage, revision, analyser and ranking versions, client assets, profile references; about 210 bytes |
| 2 ProfileIndex | none | One language: tree roots, field statistics, document columns |
| 3 Node | 1-6 | Internal B-tree node: role, level, entries |
| 4 TermLeaf | 1 terms | Sorted terms with inline postings or score summaries |
| 5 PostingChunk | 2 postings | Overflow postings for one frequent term |
| 6 FilterLeaf | 3 filters | Filter rows: field, value, count, inline members or a members root |
| 7 MemberChunk | 4 members | Overflow document identifiers for large filter sets; inline limit 4 KiB |
| 8 SortLeaf | 5 sorts | Typed sort rows, number tag 0 or string tag 1 |
| 9 Fragment | none | One page: URL, title, display text, token spans, anchors, metadata, filters |
| 10 PageLeaf | 6 pages | Document ranges to 32-byte fragment digests and sizes |

![Object graph](figures/objects.json "schematic · format")

**Finding.** One mutable head names an immutable generation; every other object is reached by digest through the manifest and profile index.

The profile index is the reader's starting point for one language: 54.1 KiB compressed for 7,062 English pages on R10k, 23.4 KiB for 2,938 Portuguese pages, against a 128 KiB ceiling. Querying one language loads only that profile. It embeds the roots of the terms, filters, sorts and pages trees, the field table, and three flat columns: delta-coded document identifiers, canonical URL ranks from 0 to N-1, and row-major field word counts, document count times field count. Ranking and tie-breaking read those columns from memory. Full fragment digests live in page leaves, 4 KiB target and 3.0 KiB median compressed, so scoring never fetches them; only the snippet path routes page leaves, and only for displayed hits. [[index-layout:7-16]]

Term leaves pack postings tightly: 20 KiB target decoded, 6.0 KiB median compressed. The analyser and profile are hoisted to the leaf, the field is one byte, keys are front-coded on UTF-8 rune boundaries as shared length plus suffix, document frequency is a 32-bit count, and surfaces are dictionary-coded per term, zero meaning the key itself. Per-posting word counts are omitted; the profile columns hold them. A posting groups occurrences into runs by weight, flags and surface index, with delta-encoded positions. When a term's packed postings exceed the 24 KiB inline limit, decoded, they spill into a posting tree and the term keeps three summary arrays: document identifiers, primary weight sums and variant weight sums. The summaries are exact, so scoring needs no chunk fetch.

Fragments are one page per object. Bundling was measured on scattered top-ten queries: one page per fragment transferred 89.8 KiB over 10 requests, two-page bundles 176.8 KiB and four-page bundles 349.3 KiB, for under 2.6 percent disk saving. Token spans are stored as gap and length varint arrays, so excerpt highlighting needs no re-tokenisation. [[index-layout:9-16]]



## Content-defined trees

<!-- sec id=trees deck="Leaf boundaries are a pure function of the sorted key stream, so edits stay local and clean leaves splice unread." claims="T7 T8 T26 T66" -->

All six collections share one deterministic B-tree, cut by the `tsuri-cdc-3` function. The hash input is the domain string `tsuri-cdc-3`, one role byte, one level byte, then the CBOR encoding of the key: a text head plus bytes for terms and filters keys, an unsigned head for identifier keys. The cut hash is the first four bytes of the SHA-256 sum, read big-endian as a 32-bit integer. Text keys must be valid UTF-8 holding exactly one U+0000 separator, neither first nor last; a zero-size item, a duplicate key and an out-of-order key are each hard errors during construction. [[chunker:76-88]] [[chunker:117-160]]

Items accumulate by canonical encoded size. A cut follows an item when the next item would exceed the maximum, or by the probabilistic rule. Below the minimum size the rule never cuts. An item at least `target - min` bytes always cuts. Otherwise the cut fires when the hash falls below `2^32 * itemSize / (target - min)`, a probability proportional to item size over the remaining target window. Proportionality holds expected leaf size at the target for any item-size distribution: a leaf of few large items and a leaf of many small items both cut near the target, and the decision for each item depends on its own key and size, not on the offset where the leaf started. [[chunker:160-200]]

![Content-defined cuts and splicing](figures/trees.json "schematic · trees")

**Finding.** Cut points follow key content, so an edit re-cuts nearby leaves and clean leaves splice into the next generation unread.

| Collection | Target | Minimum | Maximum |
|---|---:|---:|---:|
| TermLeaf | 20 KiB | 6 KiB | 64 KiB |
| PageLeaf | 4 KiB | 1 KiB | 16 KiB |
| Internal node | 16 KiB | 4 KiB | 64 KiB |
| Posting, filter, member, sort leaves | 64 KiB | 16 KiB | 256 KiB |

Roots embed in parent records while they fit: 64 KiB for the terms tree, 4 KiB for other roles. A small collection is a single leaf or a flat entry list inside the profile index, costing no extra fetch. Depth caps at eight levels, and verification rejects a root with more levels than its size requires, so a forged shallow collection cannot hide behind a tall tree.

Building streams. Items arrive in key order and are checked for order and duplicates on arrival. Leaves encode and compress on up to four workers and sink strictly in sequence order through a reorder buffer; parallelism changes wall time, not output bytes. Completed subtrees are dropped; only level-one entries accumulate.

A freshly cut leaf reuses the parent descriptor when it contains no dirty item, no dirty key falls in its range, a parent entry matches its bounds and count exactly, and the object exists on disk as a regular file of the recorded stored size. Reused leaves are neither read nor recompressed. During incremental merge, whole clean parent leaves splice by descriptor at leaf boundaries without decoding, with a one-leaf lookahead on each side, since re-cutting can shift a boundary into a neighbour. [[trust:11-17]]



## Private state

<!-- sec id=state deck="The writer remembers fingerprints, field keys and quarantined identifiers; the public index cannot reconstruct them." claims="T27 T28 T67" -->

The state directory is the writer's memory and is never published. It sits outside every served root, with 0700 directory and 0600 file modes, containment through `os.Root`, and a file lock serialising writers; journal settlement runs on every lock entry. Sharing it across hosts without POSIX `flock` semantics is unsupported. [[trust:11-17]] [[fs-trust:5-11]]

| File | Contents |
|---|---|
| `root.json` | Committed lineage, revision, analyser, metadata configuration, live manifest descriptor, head tag, retained manifests |
| `ids.bin` | Next identifier counter; quarantined identifier, source key and release revision triples |
| `records.bin` | Deflate-compressed record cache, front-coded term dictionary, per-document records |
| `candidate.*`, `plan.json` | Prepared candidate state awaiting publication |
| `staging/` | Newly encoded public objects before linking into the index directory |
| `journal.json` | Three-state crash recovery journal |

Public objects live once, in the index directory, and are never duplicated into state. State files are replaced atomically through a temporary file, synchronisation and rename, and decoders check magic, version, record lengths and bounds on open. [[incremental:5-18]]

The record cache stores, per live document, its source key, identifier, URL, profile, a 32-byte fingerprint, its fragment descriptor, field word counts, filters, sorts, and the set of retrieval keys it contributes to each field. Keys are delta-coded indices into a shared front-coded vocabulary. Three decode modes keep the common paths cheap: a light mode that skips key payloads entirely for no-op detection, a selective mode that expands keys only for changed or removed documents, and a full mode. On R10k the cache is 13.68 MiB, 9.0 percent of the public index bytes.

The fingerprint is a streaming hash over the analyser, configuration, URL, title and the full extraction result. A document whose fingerprint and URL match its cached record is unchanged and skips parsing, analysis and fragment encoding. A whitespace-only HTML change that does not alter extraction is therefore a no-op, while any token weight or origin change re-analyses the page.

Identifiers are 32-bit integers allocated deterministically. A removed document's identifier is quarantined, tagged with the revision that released it, while any retained manifest has a lower revision, so a reader holding an old generation never sees an identifier rebound to a different page. The same source returning during quarantine reclaims its identifier. Once every retained manifest reaches the release revision, freed identifiers are reallocated lowest first, in key byte order, before the counter advances. Overlap between live and quarantined identifiers is corruption and stops the run; nothing repairs it silently. [[deletion:3-13]]

## Incremental preparation

<!-- sec id=prepare deck="Changed documents dirty their old and new keys; everything else splices, deduplicates or short-circuits." claims="T29 T30 T68" -->

Preparation streams inputs one document at a time under the state lock, last occurrence winning per source key. A complete input describes the whole corpus, so unmentioned documents are deleted; a sparse input updates only the documents it names, and JSON Lines input can carry explicit remove records. A configuration change, such as a different metadata selection, requires complete input. Directory scans skip hidden entries, reject symlinks and non-regular files, verify opened-file identity, and abort before mutating state on any unreadable entry, so a partial scan cannot turn into a mass deletion. Changed documents are normalised and spooled to scratch after the first 64, so memory does not grow with the change set. [[cli:23-27]] [[incremental:20-25]]

When nothing changed, preparation exits with zero writes: head and pointer untouched, 0.82 seconds on R10k at 44.7 MiB. Otherwise identifiers are allocated and released, and sort-field type consistency is validated across surviving and changed documents before anything is staged. A field holding numbers in live documents and a string in a changed one fails the update with `sort_type_conflict` and builds nothing; the field type frees only when no live document holds the field. Changed documents are analysed by up to four workers with results consumed in input order. [[budgets:11-19]] [[query:78-85]]

Two assembly paths converge. A first build or configuration change serialises occurrences to per-profile spools and external-sorts them in bounded runs with a 32-way heap merge. An incremental build assembles each changed document's postings per key and marks every old key and every new key of every touched document as dirty. The dirty updates merge-join against the parent terms tree: clean leaves splice unread, dirty terms are reassembled from their surviving postings plus the new ones, and a term left empty is deleted. A chunked term whose touched postings are byte-identical passes through untouched.

Pages receive the same leaf-reuse treatment keyed on touched documents. Filters, sorts, the profile index and the manifest are rebuilt every generation and rely on digest deduplication to make unchanged collections free. Candidate records stream to scratch and key payloads leave memory before term sorting begins; full-build peak memory on R10k measures 109 MiB.

## Publication and recovery

<!-- sec id=publish deck="Objects first, head last, journal throughout; garbage collection walks the retained closure." claims="T5 T6 T31 T69" -->

Publication re-locks state, verifies that the parent and candidate still match the prepared plan, and locks the index directory. Staged objects link into place in batches of at most 4 MiB, the manifest last and separately, with synchronisation barriers between batches. The journal advances from prepared to objects-written, then `head.json` is renamed atomically, then the journal advances to head-replaced and candidate state is promoted over the live files. The head rename is the single commit point: before it the candidate is invisible, after it only reconciliation is left.

![Publication journal](figures/publish.json "schematic · publication")

**Finding.** Objects land first and the head rename commits last; recovery settles to a whole generation on either side of the rename.

Crash recovery is settlement, run whenever the lock is taken. Three journal states cover the window. `prepared`: objects may be partly linked, head still names the parent. `objects-written`: every reachable reference verified on disk, head not yet renamed. `head-replaced`: candidate live, state promotion pending. Settlement compares the head on disk with the journal tag. A match finishes promotion idempotently and clears the journal; no match leaves the parent generation standing and staging discardable. Discarding a candidate whose head is already live is refused. [[incremental:27-34]]

Deployment mirrors the order. Immutable objects, manifests and client files carry `Cache-Control: public, max-age=31536000, immutable`; `head.json` sends `no-cache, must-revalidate`, with last-modified caching suppressed. Stored payloads are served as stored bytes, without a content-encoding header, because the client hashes the stored form. A two-pass synchronisation uploads blobs first and the head last, retaining two generations, so an open tab never sees a head whose objects are missing. The preview server serves regular files only, rejecting hidden path segments and symlinks at every component. [[cli:23-27]] [[fs-trust:5-11]]

Garbage collection keeps the newest generations, two by default and never fewer than one, plus explicitly pinned manifest digests and any staged candidate. It walks the retained closure through manifests, profile indexes and tree nodes to the live file set, lists unreferenced paths by default, and deletes only on request, never touching `head.json`. A deep check rebuilds each collection from cached records and the live terms tree without reuse, re-indexing the site or records in scratch when supplied, and compares every object byte for byte. Part 4 states what that check cannot prove. [[deletion:8-13]] [[cli:9-21]]



# Queries inside

<!-- part id=part-query tier="STUDIO" art=host deck="Clause semantics, per-field ranking, phrases and prefixes, need waves, the read path priced in waves and bytes, compact results, trust, the worker, and cold against warm reads." -->

## Clause semantics

<!-- sec id=clauses deck="Every clause must match, a clause matches inside one field, and a phrase must be adjacent." claims="T32 T33 T70 T71" -->

Parsing splits on Unicode whitespace. A double quote toggles phrase mode and separates words; an unterminated phrase ends with the query. Words analysing to no terms drop out, a one-word phrase degrades to a plain word, and an empty phrase drops. Unquoted words are separate clauses: order and adjacency do not matter, and different clauses may match in different fields. A clause is complete in a field when all its words occur there; a document matches when every clause is complete in at least one field. A field with zero total words needs no terms fetch. [[query:20-27]] [[query:124-128]]

Candidate generation intersects document identifiers before allocating per-document score or location storage, and storage scales with matched documents, never with the largest identifier. The clause with the smallest cross-field union bound seeds the candidate set; remaining clauses test completeness against those documents. Inverse document frequency still uses the complete per-unit document frequency, not the intersection size. One matcher runs per clause and field, needs merging into shared waves, so body, title and metadata advance in parallel. A clause advances a document's clause count once, however many fields match it. [[query:5-18]]

Filters, facets and sorts select after matching, with sparse predicates applied before sort rows load, and only surviving identifiers looked up. Within a field, values combine as any, all and none; fields combine with AND. An unknown field or value behaves as a value no document has. With words present, filters remove documents and leave scores and positions untouched. With no words and at least one positive any or all predicate, matching documents return with score 0 and no positions; negation alone selects nothing, never the whole index. Facet counts include zero counts, describe the full filtered match set, and cost a load of the whole filters tree; the filter-values operation reads counts from filter rows and loads no member chunks. A membership count exceeding the profile document count, or disagreeing with its member traversal, fails as inconsistent. Sort keys are typed, numbers compare numerically and strings by UTF-8 bytes, documents carrying the field rank before documents missing it in both directions, and an unknown sort field orders matches by ascending identifier. [[query:72-98]]

## Ranking

<!-- sec id=ranking deck="Each field runs its own BM25 and the contributions sum; weights act as term frequency." claims="T9 T10 T34 T72" -->

Ranking is per-field BM25 summed over clauses, complete fields and words, frozen as `tsuri-ranking-v1`. Constants are K1 = 1.2 and B = 0.75. Term frequency is summed occurrence weight divided by the body unit of 24: body counts once, title twice, a top heading seven times, metadata once. Heading and title placement act as extra term frequency inside the saturation curve; no boost applies after scoring. At each document, field and position slot, one occurrence counts: non-variant before variant, then greatest weight times factor. Variant matches halve the factor, prefix matches scale by typed prefix length over matched surface length. [[trees:21-25]] [[query:44-51]]

Per field, with document count N, document frequency df, field length L and average length avg:

```
idf   = log1p((N - df + 0.5) / (df + 0.5))
score = idf * tf * (K1 + 1) / (tf + K1 * (1 - B + B * L / avg))
```

The `log1p` form stays positive for terms in more than half the corpus, so a common word contributes a small positive score. A phrase earns no bonus: after adjacency filtering, each phrase word scores on occurrences inside complete phrase matches only. Every posting for a document must agree on the field word count, or the query fails as inconsistent; a score that comes out NaN, infinite or negative fails the same way. [[ranking:12-12]] [[ranking:273-292]]

Paging bounds check before matching: offset zero-based, limit 1 to 1,000, limit 0 meaning 20, a missing page returning every match. Selection keeps a worst-first heap of at most offset plus limit candidates, capped by profile document count, and positions materialise only for selected documents, in owned slices whose length and capacity equal the distinct position count. An offset past the end returns an empty page with the full total and facet counts intact. Ties break without fetches: score, profile request order, canonical URL rank, ascending identifier. Multi-profile queries rank inside each profile's statistics, normalise by the profile maximum, merge, and sum totals and facet counts; merged scores are the normalised values. [[query:120-122]]

## Phrases, prefixes and CJK

<!-- sec id=phrases deck="Phrase candidates intersect before posting chunks open; prefixes match folded surfaces; CJK runs are phrases." claims="T35 T36 T73" -->

Phrase matching is exact adjacency, no slop parameter. Positions are display-token slots, so compound parts of one token cannot satisfy two phrase words, and a phrase may cross element boundaries inside the body. Overlapping complete matches all count, and output positions reserve only after every word checks at consecutive slots. Cost control is deferral: chunked terms in a multi-word clause stay closed during matching, summary document lists intersect across the whole phrase, and posting chunks then open for candidate documents only. An inline first word with more than 32 postings defers the same way. A word with no documents short-circuits the rest. [[query:37-42]] [[query:134-140]]

Prefix matching serves typeahead. The prefix is the folded surface form, not the stem, at least two runes for the modal modes. A plain word ending in asterisks is a prefix word with the asterisks removed; inside a phrase, asterisks are removed and do nothing. Modes: explicit asterisks, `last` expanding a trailing word not terminated by whitespace, `auto` falling back when an unquoted word has zero exact stem matches, `all` expanding every unquoted word. Matching covers terms whose key starts with the prefix, terms whose key is a proper prefix of the typed text while the folded surface starts with it, and whatever the exact word matches. The reader loads leaves intersecting the prefix key range plus leaves holding each proper prefix of at least one character, filters rows by field, and loads no other term leaf. Exact occurrences score factor 1; other matches scale by prefix rune length over surface or key rune length. An empty prefix degrades to an exact word. Automatic fallback spawns only for clauses matching nothing exactly, costing an extra round trip when it fires. [[query:22-35]]

A contiguous CJK run in a query becomes one adjacent-phrase clause, so an unspaced Japanese query matches as an exact sequence. A single CJK character is an ordinary clause, CJK words get no automatic prefix treatment, and spaced Korean follows the word path.

## Need waves

<!-- sec id=waves deck="The core suspends with deduplicated object needs; the host fetches each wave in parallel." claims="T4 T37 T74 T75" -->

The query core performs no input or output. A cursor returns either a result or a batch of needs, each naming a path and a maximum stored size. The host fetches the wave, then supplies each need exactly once with bytes or an error. Needs deduplicate by path: the first waiter receives the bytes and followers resolve from the decoded-object map. Stale, unexpected or mismatched supplies are hard errors. Decoding happens inside the core on supply: digest, gzip framing, deterministic CBOR, envelope identity, context and parent routing ranges are all checked before the object is used.

A typical browser search has a small number of waves. Bootstrap fetches the head, then six assets in parallel: the client entry, worker, runtime shim, core module, manifest and active profile index. Search waves carry deduplicated term leaves and posting chunks from all clause and field matchers. Snippet data takes two further waves, page leaves then fragments, because a fragment descriptor is known only after its page leaf is read.

Speculative prefetch widens waves when the object cache is enabled: remaining term jobs at level one, sibling leaves of an active route capped at 15 extra leaves in a single-profile query and 7 in multi-profile routing, and level-one filter and sort leaves alongside the first matcher wave. Native hosts fetch with concurrency 16 by default; the worker uses 24. A browser snapshot refreshes at most every ten minutes; an unchanged head renews the opening time without refetching the manifest or dropping cached objects, and a changed head clears object state and rejects references from the superseded generation. [[query:102-118]]

Cache accounting is explicit. The decoded-object cache is an LRU bounded at 32 MiB by default, charged per object at decoded record bytes plus 512 bytes plus digest length; borrowed query scratch and allocator rounding sit outside the account, so the bound is an accounting limit, not a heap limit. An object larger than the whole limit is used and not retained. A negative cache size disables retention; zero selects the default. Admission is request-atomic: objects decoded during an operation enter the resident cache only when the operation succeeds, and a failed, cancelled or replaced operation admits nothing and leaves earlier admissions intact. Descriptor identity holds for the whole request even after eviction; a conflicting descriptor for the same digest fails before another fetch. [[objects:1-16]] [[objects:100-140]] [[query:102-110]]

Summaries shortcut scoring for paged, non-prefix clauses: the matcher consumes summary arrays and opens no posting chunks until selection, then opens chunks for winning documents and verifies reconstructed weights against the summary. Unpaged queries disable summaries, since every hit needs positions. Matching and scoring still scan every match under paging; paging bounds candidate and result storage, not the query working set. [[query:120-122]]

## The read path, wave by wave

<!-- sec id=readpath deck="Bootstrap costs two waves, search costs one to three, snippets cost two; bytes follow term frequency, not corpus size." claims="T48 T50 T51 T52 T76" -->

Read performance is sequential HTTP waves first, bytes second. Requests inside one wave cost one round trip plus transfer; waves cannot overlap, since each wave names objects discovered in the previous one. On the simulated wide-area link, 25 milliseconds round trip and 20 megabits per second, wave shapes are recorded per query class on R1k: bootstrap `[1, 6]` for every class, then search `[1]` for a single term, `[1, 4]` for a common word, `[2, 5]` for two words and for a phrase, `[3]` for a prefix, `[2, 1, 3]` filtered and sorted. Derived floor: a two-word search after bootstrap pays at least two round trips, 50 milliseconds of latency before transfer and CPU, which matches the measured 187.8 millisecond search leg once bytes and decoding count. [[browser-perf:24-35]]

![Query waves](figures/waves.json "schematic · read path")

**Finding.** Bootstrap costs two waves, search one to three, snippets two; wave count, not request count, sets cold latency on a wide-area link.

Bootstrap is two waves. Wave one fetches `head.json`, about 620 bytes, with revalidation, because the head is the only mutable file and names the active generation. Wave two fetches six assets in parallel: the client entry, the worker script, the runtime shim, the core module, the manifest and the active profile index. The compressed client bundle is 362.1 KiB, of which the core module is 351.3 KiB, and the English profile index on R10k is 54.1 KiB. Measured cold bootstrap on the 10,000-page synthetic profile is 77.5 milliseconds at the median and 95.7 milliseconds at the 95th percentile over seven requests. A modal search component defers the whole load until hover, focus or the keyboard shortcut, so pages that never search pay nothing. [[browser-runtime:20-24]] [[budgets:44-51]]

Search waves carry term leaves first. A single mid-frequency word needs one wave of term leaves in the measured R1k waterfall, and its score summaries make posting chunks unnecessary until selection. Common words, two-word conjunctions and phrases need two waves, term leaves then posting chunks for candidate documents, because chunked terms defer until candidate intersection. Prefix queries need up to three waves when automatic fallback fires, since fallback spawns only after exact matching returns nothing. Filtered and sorted queries add filter and sort leaves, prefetched alongside the first matcher wave when the object cache is enabled. Measured cold search after bootstrap on R1k over a simulated 25 millisecond round-trip, 20 megabit link runs 77.9 to 214.8 milliseconds across query classes, 2.0 to 4.3 times faster than Pagefind on the same corpus, because Pagefind defers its module and metadata downloads into the first search call. [[browser-perf:9-13]] [[browser-perf:31-38]]

Bytes fetched follow the terms, not the corpus. On R10k, measured cold transfer for a single mid-frequency word with ten snippets is 236.6 KiB over 24 requests, split 2 open, 3 query and 19 page and fragment: 98.5 KiB query, 137.3 KiB snippet data. A common stopword costs 576.4 KiB over 40 requests, 452.5 KiB of it query, since posting chunks for the winning page still hold runs from a term occurring in most of the corpus. Two words cost 605.7 KiB, an exact phrase 493.1 KiB over 28 requests with only 4 hits, a five-character prefix 268.9 KiB, filtered and sorted 658.5 KiB over 42 requests. Ceilings sit roughly ten percent above each measured value, so a transfer regression fails a budget gate. [[budgets:30-42]]

Snippet data takes two waves: page leaves route identifiers to fragment digests, fragments are named only inside page leaves. Ten snippets cost 14 to 18 requests and 90.3 to 170.2 KiB on R1k by query class. Pagefind fetches ten snippets in one wave from truncated hashes in its metadata and wins that leg cold on a wide-area link, 73 to 104 milliseconds against 152 to 207. Tsuri verifies each fragment against a full 32-byte SHA-256 digest; complete digests for 10,000 pages would add a derived 320,000 bytes before encoding to a metadata file every reader downloads. Warm, excerpt extraction from cached fragments takes 2.7 to 12.8 milliseconds for ten results. [[browser-perf:37-52]]

| Stage | Waves | Requests, measured | Bytes, measured |
|---|---:|---:|---:|
| Bootstrap | 2 | 7 | 362.1 KiB bundle + 54.1 KiB profile |
| Single word search | 1 | 3 query requests on R10k | 98.5 KiB query |
| Common word search | 2 | 18 query requests on R10k | 452.5 KiB query |
| Phrase search | 2 | 18 query requests on R10k | within 493.1 KiB total |
| Ten snippets | 2 | 14 to 20 | 90.3 to 170.2 KiB on R1k |
| Warm repeat | 0 | 0 | 0 |

Digest verification sits inside the core on supply, over the stored compressed bytes, before decompression and decoding. Its cost is proportional to bytes fetched and is paid once per object per engine lifetime, because decoded objects enter the cache verified. Keeping verification in the module also avoids a second copy of every object through JavaScript streams; the decision record puts the avoided copy at 2.3 times the stored size for uncompressed transfer into the module. [[browser-runtime:24-26]]



## Compact results and excerpts

<!-- sec id=results deck="Search returns references; page data loads lazily, in batches, against the same generation." claims="T38 T39 T77" -->

A search response contains document identifiers, scores and owned positions and weights per field, plus a generation-bound reference. No URL, title, excerpt or fragment digest rides along, and the search path reads no page leaves or fragments. Positions list every counted position ascending, weights aligned as the maximum counted effective weight per position, variant and prefix factors included, never summed across shared positions. Mutating a returned result affects no other result, cache entry or later query. [[query:46-51]] [[compact:3-8]]

Calling data on a result validates the reference against the current snapshot generation; a stale reference fails as inconsistent. Field references check against profile word counts and the loaded fragment before acceptance, and a forged reference is never cached. The excerpt is the earliest 30-token window with the greatest summed distinct-position weight, duplicate positions taking their maximum, zero weights highlightable without affecting selection; mismatched, negative or non-finite weights yield an empty excerpt. With no positions, the window starts at token 0, and a fragment no longer than the window is used whole. Ellipses mark trimmed ends. Highlight ranges trim leading and trailing characters outside letters, numbers and marks, falling back to the whole span; emoji tokens highlight whole, since a position cannot identify the matched grapheme. Ranges ship twice, UTF-8 bytes and UTF-16 code units, and JavaScript slices only with the UTF-16 pair. A worked case: one heading hit at weight 168 beats three body hits at 24 each for a three-token window, and weight 48 ties two body hits, earliest window winning. [[query:53-70]]

Heading anchors split the fragment into sections running to the next heading or the end. Each section holding a position yields a sub-result with anchor identifier, heading text, deep link and its own excerpt; positions before the first heading yield none. Title and metadata matches produce per-field excerpts from the resolved title and metadata value, labelled by field, with no body match invented for a title-only hit. [[query:150-160]]

Concurrent data calls in one microtask coalesce into one batch operation. The batch cursor deduplicates page leaves and fragments across results in two parallel waves, and a whole-batch failure falls back to per-item calls so error codes stay independent.

## Bootstrap and trust

<!-- sec id=trust deck="Trust anchors in the page and the chosen prefix; every later byte is verified against a digest." claims="T13 T14 T40 T78" -->

The head file is mutable and cannot authenticate itself, yet it names the code that will run. Trust anchors in the inline bootstrap in the page and in the operator-chosen origin and prefix. The bootstrap is at most 4,096 bytes. It fetches the head with revalidation, same-origin credentials, redirects as errors and a byte cap, then validates schema, client entry shape, origin, prefix, digest and size. A format major other than 3 fails as `incompatible_format`; a schema mismatch asks for a bootstrap upgrade. The verified entry imports from a blob URL. [[browser:10-14]]

Prefetch starts only for digest-shaped manifest and object paths and aborts through an `AbortController` if entry verification fails. Entry bytes must match the head's size and digest before import. The entry holds build-time digests and sizes for the core module, worker and runtime shim, checked before use, and provenance is pinned in a manifest recording compiler versions, commands, asset digests and the client source digest; a test fails when committed assets go stale or the core links `net/http`, `crypto/tls`, `regexp`, `encoding/json` or the upstream grapheme module. The core compiles on the main thread and transfers to the worker, so a respawn downloads nothing. [[browser:5-14]]

The worker fetches only the head and digest-shaped object paths, with per-need byte limits, and allowlists module imports to a fixed synchronous WASI surface. Inside the core, validation enforces path allowlists, declared byte limits, SHA-256 over stored bytes, single-member gzip with exact decoded size, CBOR preflight, envelope identity, structural invariants and parent routing ranges and counts. Local paths get the same suspicion: the directory fetcher confines reads beneath its root, rejects symlinks below it and enforces byte limits; publication rejects symlinks, non-regular files and overlapping trees. Rendered excerpts escape all text, insert only mark elements around validated ranges, and admit HTTP and HTTPS links only. [[trust:11-17]] [[fs-trust:5-11]]

## The worker

<!-- sec id=worker deck="A synchronous TinyGo reactor with host-owned fetching, one operation at a time, and respawn on trap." claims="T41 T42 T79" -->

The browser core compiles with TinyGo 0.45.0, Go 1.27.5, LLVM 22.1.4, scheduler disabled, panic as trap, then Binaryen 134 `wasm-opt -Oz`. The module imports only synchronous WASI Preview 1 functions: clock, argument sizes and values, randomness, plus `EBADF` stubs for preopen queries, and zero `poll_oneoff` imports. No JavaScript promise integration, no cross-origin isolation headers, across Chromium, Firefox and WebKit. The bundle is 362.1 KiB compressed, 370,797 bytes: core module 351.3 KiB, client entry 4.8 KiB, worker 4.5 KiB, runtime shim 1.5 KiB. The shim implements that import surface with bounds-checked memory access and packed 64-bit pointer and length spans. [[browser-runtime:9-20]]

The reactor exposes versioned operations: open, query, data, data batch, analyse, profiles and filter values. One operation runs at a time; the worker serialises page requests through a queue, fetches each need wave at concurrency 24, and supplies results in deterministic order. Defaults at the JavaScript surface are prefix `auto` and page limit 20. Fetch failures travel as structured errors preserving host codes such as not-found and size-limit. Prefetched head, manifest and profile bytes are consumed as the first needs, so a warm bootstrap refetches nothing. [[browser:10-14]]

An unexpected trap terminalises the worker, aborting fetches and rejecting queued calls; the next call respawns from the compiled module unless recovery is disabled. Native concurrency takes the same shape: inside one operation, as need waves and parallel matchers, never concurrent operations on one engine. Starting a data operation, query or metadata operation replaces unfinished work of the other kinds, and stale, foreign, duplicate or late supplies fail without harming successor work. [[query:150-160]]

## Cold, warm and cached

<!-- sec id=cold-warm deck="Cold pays waves and compilation, warm pays scoring only, and a repeat query fetches nothing." claims="T49 T53 T54 T80" -->

Cold means a fresh worker, an empty object cache and no compiled module. Warm means the module is compiled, the profile index resident and term leaves from earlier queries in the decoded-object cache. A repeat query fetches zero requests and zero bytes; scoring and excerpt extraction set its latency.

Cold latency is wave latency plus compilation. On R10k in Chromium on loopback, top-10 search with ten snippets measures 308 milliseconds cold for a prefix query over 1,080 hits, 309 for a single term over 1,050 hits, 376 for an exact phrase over 4 hits, 428 for two words, 482 for a common word over 7,062 hits -- every English page -- and 508 filtered and sorted over 2,068 hits. Firefox runs 449 to 700 milliseconds across classes, WebKit 300 to 626. The ratified cold ceiling is 5 seconds at the 95th percentile; measured 95th percentile on the synthetic profile is 606.2 milliseconds, median 235.8, so the ceiling catches regressions with wide headroom and describes no typical query. On a wide-area link each wave adds a round trip, which is why wave count is the cold metric. [[browser-runtime:22-39]] [[budgets:44-51]]

Warm, scoring dominates. The same R10k classes measure 7.4 milliseconds warm for prefix, 14.3 for a single term, 21.2 for two words, 27.8 for a common word, 29.7 for filtered and sorted, and 48.7 for an exact phrase, all medians in Chromium with ten snippets. Peak module memory on these paged queries is 14 MiB. The decoded-object cache is bounded at 32 MiB by default in a long-lived engine, and a browser snapshot refreshes at most every ten minutes, so a reader who searches repeatedly works against one generation with no revalidation traffic between queries. [[browser-runtime:28-37]]

Cache behaviour splits by object kind. Immutable objects under digest names carry a one-year immutable header, so the HTTP cache serves them across sessions and the worker cache within one. Only `head.json` revalidates. A returning reader pays one small revalidation, then reuses bundle, profile and any term leaves the browser kept. Prefetch trades bytes for waves inside a session: sibling leaves and level-one filter leaves fetch before a matcher proves need, shortening cold searches on high-latency links and wasting transfer on a wrong guess. Prefetch requires the object cache, so disabling caching disables speculation too.

Unpaged queries materialise positions for the full match set, and the synthetic profile measures 160.0 MiB peak module memory for a 10,000-hit unpaged return with a first snippet, against 14.0 MiB paged. Result slabs of 4,096 positions and contiguous occurrence slices keep that path linear; the paged path avoids it by construction, since positions materialise only for selected documents. [[budgets:48-51]] [[browser-runtime:22-24]]

## Where reads are slow

<!-- sec id=slow-reads deck="Exact phrases and low-frequency terms lose to Pagefind warm; bootstrap and snippets lose cold; common words win by an order of magnitude." claims="T55 T56 T57 T81" -->

Warm exact phrases and low-document-frequency terms lose. On R1k -- 1,000 pages, about 2.0 million words, 70 percent English and 30 percent Portuguese, two metadata fields, three filters, two sorts, fresh browser context per cold query and 15 warm iterations -- Pagefind answers warm low-frequency and exact-phrase searches in 1.6 to 4.0 milliseconds against 7.0 to 33.0 in Tsuri. The warm exact phrase median is 29.5 milliseconds in Chromium against 1.6, 33 in Firefox and 26 in WebKit. Adjacency checking over occurrence lists is the cost: deferral bounds which chunks open, but each candidate document pays position intersection per field, and a stopword phrase has candidates everywhere. No phrase index or positional skip structure exists in Format Major 3. [[browser-perf:9-22]]

Cold bootstrap loses to a lazy stub. Pagefind initialises in 51 to 61 milliseconds because its first script defers the module and metadata into the first search; Tsuri spends 239 to 275 milliseconds eagerly fetching and compiling, then answers the first search 2.0 to 4.3 times faster. Which total wins depends on whether the reader searches: for a reader who opens search, Tsuri totals are lower on common-word and filtered classes and higher on single-term, phrase and prefix classes in the R1k wide-area table. The modal component's deferred load is the mitigation for readers who never search. Bundle size points the same way: Pagefind ships 155.3 KiB compressed against 362.1 KiB, eleven stemmers, CJK segmentation and the full query core account for the difference. [[browser-perf:9-13]] [[pagefind:1-3]]

Cold snippets lose one wave, as the read-path section states: two waves against one, 152 to 207 milliseconds against 73 to 104 on the simulated wide-area link. Inlining truncated fragment hashes in the profile index would close the gap and weaken verification to a truncated digest; the design keeps full digests in page leaves.

Common words win warm: 10.0 to 13.0 milliseconds against 121.0 to 189.0 in Pagefind, a factor of 9.7 to 14.5, since score summaries rank from the term leaf without unpacking every occurrence. Two-word and filtered classes win warm by smaller factors. Fixed costs land early -- bootstrap, summary arrays at index time -- and per-query cost then scales with the winning page. Small match sets with heavy adjacency invert the advantage; there is little match-set cost to save. [[browser-perf:9-13]]

Prefix expansion sits between the classes. Cost grows with the number of terms sharing the prefix and with prefix length, since exact jobs, a range job and proper-prefix jobs all run. Automatic mode skips the range job when exact matching succeeds and pays an extra wave when it fails. Measured warm prefix latency is the fastest R10k class at 7.4 milliseconds; cold transfer for a five-character prefix is 268.9 KiB, below the single-word class, because the range job reads contiguous leaves. A two-rune prefix over a large vocabulary matches a wide key range and has no budget class yet; that edge is unmeasured.

# Assessment

<!-- part id=part-assessment tier="OBS" art=plain deck="Write amplification, the trade-offs each choice makes, measured budgets and stated limits." -->

## Write amplification

<!-- sec id=amplification deck="A typo writes 8 objects and a three-word insert writes 373; positions explain the difference." claims="T11 T12 T43 T82" -->

On R10k, a one-page typo edit writes 8 objects and 112.6 KB. A one-page three-word insert writes 373 objects and 4.64 MB, which is 2.9 percent of the public index. The difference is positions.

![Write amplification](figures/amplification.json "schematic · assessment")

**Finding.** A typo writes 8 objects and a three-word insert writes 373, because absolute positions shift for every later term in the page.

A typo substitutes one word for another. Token positions in the page do not move, so two terms change their posting lists, and the remaining writes are the fragment, the page leaf, tree ancestors, the profile index, the manifest and the head. An insert shifts the position of every token after the insertion point. Postings store absolute field-local positions, so on a page of about two thousand words, hundreds of distinct terms each have a position that moved. Every term leaf containing one of those terms is dirty, and chunked terms among them rebuild their posting trees, although unchanged chunks deduplicate at the sink and are not rewritten.

Two implementation choices widen the effect beyond the position shift itself. Preparation dirties every old key and every new key of a touched document, instead of diffing postings per key, so even a typo touches hundreds of terms at the merge stage; most reassemble byte-identically and their leaves reuse parent descriptors, which is why the typo still writes 8 objects. And content-defined re-cutting can shift a leaf boundary into its neighbours, which the merge handles with a conservative one-leaf lookahead.

Insert position matters more than insert size. Three words appended at the end of a page cost about the same as a typo; three words at the start are the worst case. Derived averages put both edits at similar object sizes, about 14.1 KB per written object for the typo and 12.4 KB for the insert; the insert writes more objects, not bigger ones. Pagefind, on the same edit, rewrote 143 of 145 English index files, a similar byte count spread over nearly the whole index. Neighbouring update classes on R10k: adding or removing one page measures 16.7 to 20.4 seconds, a ten-page update 25.8 seconds, against ceilings of 24 and 30 seconds. [[budgets:11-19]]

Each fix moves the cost. Document-level postings with positions resolved from fragments would price inserts like typos and charge fragment fetches to phrase confirmation. Gap or fractional positions avoid renumbering until gaps exhaust, then need a rebalancing policy, and widen postings meanwhile. Block-relative positions confine renumbering to one block and add boundary handling to phrase matching. Absolute positions, immutable content-addressed chunks and cheap inserts cannot coexist; the design keeps absolute positions and immutable chunks.



## Trade-offs

<!-- sec id=tradeoffs deck="What each choice gains, what it costs, and the pattern that compensates." claims="T44 T45" -->

| Design choice | Guarantee gained | Cost and compensating pattern |
|---|---|---|
| Content-defined chunking | Edits re-cut only nearby leaves; clean leaves splice unread | Boundary shift needs neighbour lookahead during merge |
| Absolute positions in postings | Phrase and excerpt queries resolve inside the tree | Inserts renumber later terms; write amplification follows |
| Score summaries on chunked terms | Paged queries score without opening posting chunks | Summaries must stay exact; reconstruction is verified |
| Compact results, lazy data | First result is cheap; snippet cost is explicit | Snippets cost two cold waves instead of one |
| Eager bootstrap | First search starts warm | Bootstrap pays about two waves before any query |
| Single writer, journal, head rename | One commit point; crash recovery to a whole generation | No concurrent or distributed indexing |
| Live-only generations | No tombstone filtering at query time | Identifiers quarantine in private state |
| Synchronous worker core | One engine for native and browser; no isolation headers | One operation at a time; host owns all fetching |

Exact-phrase warm queries are the weakest measured class against Pagefind; adjacency checking over occurrence lists costs more than Pagefind spends on that corpus. The deep check has a stated limit: postings rebuild from the live tree, not from documents, so a wrong but canonical posting written by incremental merge passes it. Property tests, fault injection and corpus suites carry that part of the assurance, with bounded fuzzing over the format and analysis layers and browser suites in three engines. [[agents:17-24]]

## Budgets and limits

<!-- sec id=budgets deck="Measured ceilings for build, update, storage and browser latency, and the limits stated as limits." claims="T46 T47 T83" -->

Budgets are ratified on two cores inside a 1 GiB cgroup, swap disabled, `GOMEMLIMIT` at 800 MiB. Full build and publish on R10k must finish within 180 seconds and 256 MiB resident; measured 155.2 seconds and 109.0 MiB resident, 529.4 MiB cgroup peak including page cache. On R5k the ceiling is 90 seconds and 192 MiB; measured 73.5 seconds and 79.4 MiB. A one-page edit must finish within 10 seconds on R10k, measured 5.9 to 7.5 by edit kind; a no-op within one second with zero objects, measured 0.82 seconds. Public storage must stay under 0.95 times source HTML; measured 0.92, split 85.63 MiB fragments and 65.99 MiB search trees out of 151.62 MiB. Private state must stay under a quarter of public bytes; measured 9.0 percent. [[budgets:7-28]]

Browser budgets cap the compressed client at 3 MiB hard gate with a 380 KiB maintainer target, cold first result at 5 seconds at the 95th percentile, warm at one second, peak module memory at 512 MiB. Measured: 362.1 KiB bundle, 606.2 milliseconds cold at the 95th percentile, 287.3 warm, 160.0 MiB peak module memory unpaged and 14 MiB paged. Cold transfer ceilings run from 280 KiB and 24 requests for a single mid-frequency word with ten snippets to 700 KiB and 42 requests filtered and sorted, each about ten percent above measured. A change adding a wave, a chunk fetch or a summary regression trips a gate before a reader notices. [[budgets:30-51]]

Limits, stated as limits: query syntax is words, quoted phrases, asterisks and CJK runs, with filters, sorts and facets as API options. No typo tolerance, no proximity operator, no vector search, no concurrent or distributed indexing. Input pages cap at 8 MiB, objects at 8 MiB stored and 16 MiB decoded, tree depth at eight levels, page limit at 1,000. The R20k stress profile, about 20,000 pages and 40 million words, must complete or fail cleanly inside 1 GiB without corrupting state.
