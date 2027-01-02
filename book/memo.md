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

Part 1 sets out the problem, the tenets and the surfaces. Part 2 describes the indexing machinery: extraction, analysis, the format, the trees, private state, incremental preparation and publication. Part 3 looks at queries from the inside and is the performance centre of the book: clause semantics, ranking, phrases and prefixes, need waves, the read path priced wave by wave, compact results, bootstrap trust, the WebAssembly worker, cold and warm cache behaviour, and the query classes where reads are slow. Part 4 covers write amplification, trade-offs, budgets and limits.

Diagrams use fixed roles: blue for code and processes, teal for stores and trees, violet for documents and terms, amber for admission and verification, green for external effects and the network, and rose for refusals and faults. Solid lines are current behaviour.

<!-- /front -->

# Starting points

<!-- part id=part-start tier="MODEL" art=containment deck="Why a static site needs a compiled index, the rules Tsuri follows, and the surfaces it exposes." -->

## The problem

<!-- sec id=problem deck="A search index for a static site must be small to fetch, cheap to update and safe to serve from a cache." claims="T1 T16" -->

A static site has no query server. Search therefore runs where the reader is, in a browser tab, against files served by a static host or a content delivery network. Three costs decide whether that works. The first is transfer: a reader who types one word should fetch kilobytes, not the whole index. The second is update cost: editing one page of a ten-thousand-page archive should rewrite a small fraction of the index, because every rewritten object is an upload and a cache invalidation. The third is memory at build time: indexing must not require loading the corpus, because the build runs on the same small machines that generate the site.

Tools that load every page into memory and slice word chunks by cumulative token count meet the first cost on small sites and fail the other two at archive scale. A three-word edit near the start of the alphabet shifts cumulative cut points across almost every index file on the next deploy, and full in-memory indexing reaches gigabyte memory peaks. Tsuri is built around the opposite choices: boundaries defined by content, documents streamed one at a time, and a private per-document cache that makes unchanged pages free. [[readme:14-21]]

On the R10k reference corpus, indexing 10,000 pages peaks at 109.0 MiB of process memory on two cores. A one-page typo edit finishes in 5.85 seconds and writes 8 objects totalling 112.6 KB, which is 0.07 percent of the public index. A no-op run finishes in 0.82 seconds and writes zero bytes. [[readme:18-21]]

## Tenets

<!-- sec id=tenets deck="One writer, one format, live documents only, and output that does not depend on the path taken to produce it." claims="T2 T17 T18" -->

Five rules organise the design. The first is a single writer and a single format. Format Major 3 is the only layout, readers reject other majors explicitly, and there are no legacy shims. Local mutations serialise through file locks over the state and index directories, and both directories must be disjoint, as must source and export directories. Paths are explicit: the state and index directories have no defaults. [[agents:26-33]]

The second rule is determinism. The same live document set, configuration and lineage produce byte-identical objects whether the build was full or incremental, and regardless of input order or worker count. Canonical encoding, sorted collections, content-defined cuts and in-order sinking of parallel work enforce it, and a deep check rebuilds collections without clean-leaf reuse and compares digests.

The third rule is that published generations hold only live documents. There are no tombstones, deletion logs or empty leaves. Deletion is absence from the next generation, plus a private quarantine that keeps a released document identifier out of circulation while any retained manifest could still reference it.

The fourth rule is validation on entry. Bytes from disk or network are untrusted and are checked for digest, framing, schema, ranges and counts before use. Bytes the process encoded itself, and digest-addressed private cache entries, are trusted without re-decoding. The boundary is explicit in the tree layer, where trusted items and untrusted items are different types.

The fifth rule is bounded memory by spooling. Changed documents, term occurrences, sort runs, candidate records and publish batches all spill to scratch files with fixed buffers. The corpus-sized structures that remain in memory are per-document summaries, identifier and URL maps, and level-one tree entry lists.

## Surfaces

<!-- sec id=surfaces deck="One Go module provides the library, the command line, the browser loader and the search component." claims="T3 T19" -->

Tsuri is a pure Go module with `CGO_ENABLED=0` and two runtime dependencies: an HTML5 parser used only during indexing, and Unicode normalisation used in both hosts. The public packages divide by host. Analysis, format, tree and search link into the browser core. Index, state, build and publish are writer-only. Client embeds the browser assets, and web provides a local preview server and a bounded HTTP fetcher. [[architecture:9-21]]

The command line indexes an HTML directory or JSON Lines records, serves a preview, searches an index, checks it and exports it. The browser surface is a headless loader that returns a search function, plus a `tsuri-search` custom element with inline and modal forms, facet chips and heading-anchor links. The Go surface is a request and response pair with a caller-supplied fetcher, so a native program can search a directory, an HTTP host or an embedded copy of an index with the same engine the browser runs.

| Surface | Entry point | Host |
|---|---|---|
| Indexing | `tsuri update` with explicit state and index directories | Local writer |
| Native search | `search.Run` or a long-lived `search.Engine` | Go program |
| Browser search | `TsuriBootstrap.load` then `search` and `result.data()` | Web Worker |
| Search component | `tsuri-search` element | Page |
| Preview | `tsuri serve` | Local HTTP server |

Deployment is a surface of its own. The index directory is plain files: a head, manifests, digest-named objects and client assets, servable by any static host or object store with two cache rules, immutable for digest names and revalidation for the head. The preview server exists for local inspection, and the export path copies a generation for transfer. Nothing in the read path requires a process the operator runs, which is the property the rest of the book keeps returning to: every performance question becomes a question about waves, bytes and cache state, because there is no server to hide latency behind.


Each surface shares the format and the validation rules, so a generation written by the command line is readable by the library, the worker and the component without conversion. Version skew is explicit: the head names a compatible client entry, readers reject unknown format majors by name, and a schema mismatch in the bootstrap asks for a loader upgrade instead of running unknown code against a new index. The surfaces differ in host and lifetime, never in semantics. A query answered by a native program over a local directory and the same query answered in a browser over a content delivery network return the same ranking, the same totals and the same excerpts, because both run the same clauses, the same scoring and the same excerpt selection over the same objects.


Configuration is part of the surface contract. The writer takes explicit state and index directories, a metadata selection, filter and sort fields, and a retention count; the reader takes profiles, a page window, filters, facets, a sort and a prefix mode. Options that change the index shape require a complete input on the next update, because a sparse update cannot prove that unmentioned documents still match the new shape. Options that only change selection are per query and cost nothing at index time. That split, shape at write time and selection at read time, is what keeps the read path free of configuration negotiation: the profile index already records the fields, statistics and roots a query needs, and the head already names the client that understands them.

# Indexing machinery

<!-- part id=part-index tier="INFRA" art=commit deck="Extraction, analysis, the object format, content-defined trees, private state, incremental preparation and atomic publication." -->

## Extraction

<!-- sec id=extraction deck="HTML becomes display text with weighted tokens, anchors and typed fields; attributes carry the author controls." claims="T20 T21" -->

Extraction turns one HTML page into display text, a token list with byte offsets and positions, heading anchors, and typed fields. Input is capped at 8 MiB. The content root is the outermost element marked as the body, falling back to the document body, and a fixed set of elements never contributes text: head, style, script, navigation, forms, footers and similar. Any element can be excluded with an ignore attribute. Every author attribute exists in two spellings, the Tsuri name and the Pagefind name, so a site marked up for Pagefind indexes without changes.

![Indexing pipeline](figures/pipeline.json "schematic · architecture")

**Finding.** Documents stream one at a time; unchanged pages exit at the fingerprint check, and only changed pages pay extraction, analysis and sorting.

Display text is built rune by rune with a packed style per rune: a weight byte and an origin code. Whitespace collapses to single spaces. Zero-width characters are deleted without splitting tokens, while joiner characters are kept for emoji and scripts that need them. Block elements and images insert token boundaries.

Weights are integers with a body unit of 24. Headings receive 168 down to 48 by level. An explicit weight attribute multiplies the unit by a factor from 0 to 10, and a weight of zero indexes the text without scoring it. Attribute values marked for indexing enter the token stream before the element content, with their own origin.

A display token is a space-delimited run containing at least one letter, number, mark or symbol. Each Han, Hiragana or Katakana character becomes its own token, which is what makes unspaced CJK text searchable without a dictionary. CJK and fullwidth punctuation act as delimiters. Anchors record the first occurrence of each element identifier with its start and end token positions, which later become deep links in results.

Fields come from metadata, filter and sort attributes. The first metadata or sort value wins; filter values are deduplicated and sorted. Sort values are typed by inspection: finite decimal text becomes a number, anything else a string. Title precedence runs from an explicit metadata title, through a record title and the document title, to the first heading and finally the URL.



## Analysis

<!-- sec id=analysis deck="Eleven stemmers, accent variants, compound parts and emoji share one position space per field." claims="T22 T23" -->

Analysis converts display tokens into retrieval terms. Eleven Snowball stemmers cover the European languages, selected by the primary language subtag. Chinese, Japanese, Korean and unknown text use no stemming. Text is normalised to NFC, lower-cased per rune, and reduced to letters, numbers and marks for the surface form.

Key derivation has two orders, and the difference is deliberate. English folds accents first and then stems, producing one key. Every other stemmed profile stems first and then folds, and when the folded spelling stems to a different key, that second key is emitted as a variant term at the same position. An accented word is therefore retrievable from both spellings, and a variant occurrence scores at half value. Portuguese additionally restores unaccented endings and normalises plurals before stemming.

Up to three term kinds share one display-token position. The word term is the stemmed key. Compound parts split the token at non-word runs and case boundaries, so a camel-case identifier is findable by its parts, with the weight divided among them. Emoji grapheme clusters become their own terms at full token weight. Pure lower-case ASCII tokens skip compound and emoji analysis, which keeps the common case cheap, and a small direct-mapped cache memoises repeated tokens within a document. Query text passes through the identical code, so a term means the same thing on both sides.

Positions are field-local. Body, title and each metadata field have independent position spaces starting at zero, which is why a phrase can never match across a field boundary. Several terms at one position compete during scoring, and only the winning occurrence counts.

## The object format

<!-- sec id=format deck="Ten object kinds in one deterministic envelope; one mutable head names an immutable generation." claims="T24 T25" -->

Every public record is a single gzip member containing deterministic CBOR with the shape `["tsuri", 3, minor, kind, payload]`. The envelope is checked before the payload is decoded, and an unsupported major version is rejected by name. Objects are named by the SHA-256 digest of their stored bytes and live under `manifests/` or `objects/` by kind. The only mutable public file is `head.json`, about 620 bytes, which names the active manifest, the per-profile descriptors and the compatible client entry. [[architecture:23-37]]


| Kind | Contents |
|---|---|
| Manifest | Lineage, revision, analyser and ranking versions, client assets, profile references |
| ProfileIndex | One language: tree roots, field statistics, document columns |
| Node | Internal B-tree node, embedded in its parent record |
| TermLeaf | Sorted terms with inline postings or score summaries |
| PostingChunk | Overflow postings for one frequent term |
| FilterLeaf, MemberChunk | Filter memberships and their overflow |
| SortLeaf | Typed sort rows for one field |
| Fragment | One page: URL, title, display text, token spans, anchors, metadata |
| PageLeaf | Directory from document ranges to fragment descriptors |

![Object graph](figures/objects.json "schematic · format")

**Finding.** One mutable head names an immutable generation; every other object is reached by digest through the manifest and profile index.

The profile index is the reader's starting point for one language, 54.1 KiB compressed for 7,062 English pages on R10k. It embeds the roots of the terms, filters, sorts and pages trees, the field table, and three flat columns: delta-coded document identifiers, canonical URL ranks, and row-major field word counts. Ranking and tie-breaking read those columns from memory. Full fragment digests live in 4 KiB page leaves instead, so scoring never fetches them; only the snippet path routes page leaves, and only for displayed hits.

Term leaves pack postings tightly. The analyser and profile are hoisted to the leaf, the field is one byte, keys are front-coded on UTF-8 rune boundaries, and surfaces are dictionary-coded per term, with zero meaning the key itself. A posting groups occurrences into runs by weight, flags and surface, with delta-encoded positions. When a term's packed postings exceed 24 KiB, they spill into their own posting tree and the term keeps three summary arrays: document identifiers, primary weight sums and variant weight sums. Those summaries are exact, which is what allows scoring without opening the chunks.

Fragments are one page per object. Bundling two or four pages per fragment was measured and rejected: scattered top-ten queries transferred 97 and 289 percent more bytes for under 2.6 percent disk saving. Token spans are stored as gap and length varint arrays, so excerpt highlighting needs no re-tokenisation.



## Content-defined trees

<!-- sec id=trees deck="Leaf boundaries are a pure function of the sorted key stream, so edits stay local and clean leaves splice unread." claims="T7 T8 T26" -->

All six collections share one deterministic B-tree. The cut hash is SHA-256 over a domain string, the role, the level and the CBOR encoding of the key. Items accumulate by canonical encoded size. A cut follows an item when the next item would exceed the maximum size, or probabilistically: never before the minimum size, always for a large item, and otherwise with probability proportional to the current item's size over the remaining target. Making the probability proportional to item size keeps the expected leaf size at the target whatever the item-size distribution, which is the unusual choice in this design and the reason boundaries are stable under small edits.

![Content-defined cuts and splicing](figures/trees.json "schematic · trees")

**Finding.** Cut points follow key content, so an edit re-cuts nearby leaves and clean leaves splice into the next generation unread.

| Collection | Target | Minimum | Maximum |
|---|---:|---:|---:|
| TermLeaf | 20 KiB | 6 KiB | 64 KiB |
| PageLeaf | 4 KiB | 1 KiB | 16 KiB |
| Internal node | 16 KiB | 4 KiB | 64 KiB |
| Posting, filter, member, sort leaves | 64 KiB | 16 KiB | 256 KiB |

Roots are embedded in parent records while they fit: 64 KiB for the terms tree, 4 KiB for other roles. A small collection is therefore a single leaf or a flat entry list inside the profile index, with no extra fetch. Exceeding eight levels is an error, and verification rejects a root with more levels than its size requires.

Building is streaming. Items arrive in key order and are checked for order and duplicates as they arrive. Leaves are encoded and compressed by up to four workers and sunk strictly in sequence order through a reorder buffer, so parallelism does not change the output bytes. Completed subtrees are not retained; only level-one entries accumulate.

Reuse is the point of the exercise. A freshly cut leaf reuses the parent descriptor when it contains no dirty item, no dirty key falls in its range, a parent entry matches its bounds and count exactly, and the object still exists. Reused leaves are neither read nor recompressed. During incremental merge, whole clean parent leaves are spliced by descriptor at leaf boundaries without decoding, with a one-leaf lookahead on each side because re-cutting can shift a boundary into a neighbour.



## Private state

<!-- sec id=state deck="The writer remembers fingerprints, field keys and quarantined identifiers; the public index cannot reconstruct them." claims="T27 T28" -->

The state directory is the writer's memory and is never published. It holds a pointer record with lineage, revision, configuration and retained generations; a journal; a record cache; and an identifier registry. All state input and output is confined to the directory, bounded in size, and replaced atomically through a temporary file, synchronisation and rename. A file lock serialises writers, and journal settlement runs on every lock entry.

The record cache stores, per live document, its source key, identifier, URL, profile, a 32-byte fingerprint, its fragment descriptor, field word counts, filters, sorts, and the set of retrieval keys it contributes to each field. Keys are delta-coded indices into a shared front-coded vocabulary. Three decode modes keep the common paths cheap: a light mode that skips key payloads entirely for no-op detection, a selective mode that expands keys only for changed or removed documents, and a full mode. On R10k the cache is 13.68 MiB, 9.0 percent of the public index bytes.

The fingerprint is a streaming hash over the analyser, configuration, URL, title and the full extraction result. A document whose fingerprint and URL match its cached record is unchanged and skips parsing, analysis and fragment encoding. A whitespace-only HTML change that does not alter extraction is therefore a no-op, while any token weight or origin change re-analyses the page.

Identifiers are 32-bit integers allocated deterministically. A removed document's identifier is quarantined while any retained manifest could reference it, so a reader holding an old generation never sees an identifier silently rebound to a different page. If the same source returns during quarantine, it reclaims its old identifier. Otherwise new documents take the lowest expired quarantined identifier, then the counter. Overlap between live and quarantined identifiers is treated as corruption, not repaired.

## Incremental preparation

<!-- sec id=prepare deck="Changed documents dirty their old and new keys; everything else splices, deduplicates or short-circuits." claims="T29 T30" -->

Preparation streams inputs one document at a time under the state lock. A complete input describes the whole corpus, so unmentioned documents are deleted; a sparse input updates only the documents it names. A configuration change, such as a different metadata selection, requires complete input. Changed documents are normalised and spooled to scratch after the first 64, so memory does not grow with the change set.

When nothing changed, preparation short-circuits: no objects written, head and pointer untouched. That is the 0.82-second no-op on R10k. Otherwise identifiers are allocated and released, sort-field type consistency is validated across surviving and changed documents before anything is staged, and changed documents are analysed by up to four workers with results consumed in input order.

Two assembly paths converge. A first build or configuration change serialises occurrences to per-profile spools and external-sorts them in bounded runs with a 32-way heap merge. An incremental build assembles each changed document's postings per key and marks every old key and every new key of every touched document as dirty. The dirty updates merge-join against the parent terms tree: clean leaves splice unread, dirty terms are reassembled from their surviving postings plus the new ones, and a term left empty is deleted. One shortcut matters: a chunked term whose touched postings are byte-identical passes through untouched.

Pages receive the same leaf-reuse treatment keyed on touched documents. Filters, sorts, the profile index and the manifest are rebuilt every generation and rely on digest deduplication to make unchanged collections free. Candidate records stream to scratch and their key payloads leave memory before term sorting begins, which is what holds full-build peak memory near 109 MiB on R10k.

## Publication and recovery

<!-- sec id=publish deck="Objects first, head last, journal throughout; garbage collection walks the retained closure." claims="T5 T6 T31" -->

Publication re-locks state, verifies that the parent and candidate still match the prepared plan, and locks the index directory. Staged objects link into place in batches of at most 4 MiB, the manifest last and separately, with synchronisation barriers between batches. The journal advances from prepared to objects-written, then `head.json` is renamed atomically, then the journal advances to head-replaced and candidate state is promoted over the live files. The head rename is the single commit point: before it the candidate is invisible, after it only reconciliation is left.

![Publication journal](figures/publish.json "schematic · publication")

**Finding.** Objects land first and the head rename commits last; recovery settles to a whole generation on either side of the rename.

Crash recovery is settlement, run whenever the lock is taken. If the head on disk already hashes to the journal's recorded value, the candidate is promoted. If promotion already happened, the journal is cleaned up. Otherwise the parent generation stands and staging is discardable. Discarding a candidate whose head is already live is refused.

Deployment mirrors the same order. Immutable objects, manifests and client files carry a one-year immutable cache header; `head.json` must revalidate. Stored payloads are served as stored bytes, without a content-encoding header, because the client hashes the stored form. A two-pass synchronisation uploads blobs first and the head last, retaining two generations, so an open tab never sees a head whose objects are missing.

Garbage collection keeps the newest generations, two by default, and walks their transitive closure: manifests, profile indexes, nodes, term, filter and page leaves are decoded to find children, while posting, member and sort leaves and fragments are terminal. Unreferenced files are listed by default and deleted only on request. A deep check rebuilds each collection from cached records and the live terms tree without reuse and compares every object byte for byte; it proves canonical shape and assembly, and the book states its limit plainly in Part 4.



# Queries inside

<!-- part id=part-query tier="STUDIO" art=host deck="Clause semantics, per-field ranking, phrases and prefixes, need waves, the read path priced in waves and bytes, compact results, trust, the worker, and cold against warm reads." -->

## Clause semantics

<!-- sec id=clauses deck="Every clause must match, a clause matches inside one field, and a phrase must be adjacent." claims="T32 T33" -->

A query parses into clauses. Unquoted words are separate clauses, so order and adjacency do not matter and different words may match in different fields. A quoted phrase is one clause whose words must occur at consecutive positions within one field. A clause is complete in a field when all its words occur there, and a document matches when every clause is complete in at least one field. Empty text with filters is a filter-only listing.

Candidate generation avoids intersecting everything. The clause with the smallest cross-field union bound seeds the candidate set, and the remaining clauses are tested for completeness against those documents. One matcher runs per clause and field with non-zero words, and their object needs merge into shared waves, so body, title and metadata advance in parallel.

Filters, facets and sorts are selection, applied after matching. Filter values combine as any, all and none within a field, and fields combine with AND. Facet counts and the total always describe the full filtered match set, not the returned page. Sort keys are typed, documents carrying the field rank before documents missing it in both directions, and a sort field must have one type across all live documents and profiles.

## Ranking

<!-- sec id=ranking deck="Each field runs its own BM25 and the contributions sum; weights act as term frequency." claims="T9 T10 T34" -->

Ranking is per-field BM25 summed over clauses, complete fields and words. The constants are K1 of 1.2 and B of 0.75. Term frequency is the sum of occurrence weights divided by the body unit of 24, so a body occurrence counts once, a title occurrence twice, a top heading seven times, and a metadata occurrence once. Heading and title placement therefore act as extra term frequency inside the saturation curve, not as a boost applied after scoring. Variant occurrences count at half value, and prefix matches are discounted by the ratio of typed prefix length to matched surface length.

Document frequency, document count and average length are per field. The inverse document frequency uses a form that stays positive even for terms in more than half the corpus, so common words contribute a small positive score instead of a negative one. A phrase earns no separate bonus: after adjacency filtering, each phrase word scores normally, using only occurrences that participate in a complete phrase.

Selection keeps a top-K heap sized by offset plus limit, and positions materialise only for the selected documents. Ties break deterministically without fetches: score, then profile request order, then canonical URL rank, then ascending identifier. Multi-profile queries rank inside each profile's statistics, normalise by the profile maximum, merge, and sum totals and facet counts; the returned score in a merged response is the normalised value.

## Phrases, prefixes and CJK

<!-- sec id=phrases deck="Phrase candidates intersect before posting chunks open; prefixes match folded surfaces; CJK runs are phrases." claims="T35 T36" -->

Phrase matching is exact adjacency with no slop parameter. The cost control is deferral. Chunked terms in a multi-word clause are not opened during matching; their summary document lists are read from the term leaf, intersected across the whole phrase, and only then are posting chunks opened, restricted to candidate documents. An inline first word with more than 32 postings defers the same way. A word with no documents short-circuits the rest. Stopword phrases stay comparatively cheap because the expensive chunks open only for documents containing every phrase word in the field.

Prefix matching serves typeahead. The prefix is the folded surface form, not the stem, and must be at least two runes. Modes select explicit asterisks, the trailing word, automatic fallback, or every word. A prefix clause issues exact jobs for its analysed keys, a range job over the terms tree, and exact jobs for every proper prefix of the typed text, excluding exact keys from range results to avoid double counting. Automatic fallback is a second wave spawned only for clauses that matched nothing exactly, which avoids prefix costs for words that already match, at the price of an extra round trip when it fires.

A contiguous run of CJK characters in a query becomes one adjacent-phrase clause, so an unspaced Japanese query behaves as an exact sequence, not a bag of characters. A single CJK character is an ordinary clause, and CJK words are excluded from automatic prefix treatment. Korean text, being spaced, follows the word path.

## Need waves

<!-- sec id=waves deck="The core suspends with deduplicated object needs; the host fetches each wave in parallel." claims="T4 T37" -->

The query core performs no input or output. A cursor returns either a result or a batch of needs, each naming a path and a maximum stored size. The host fetches the wave, then supplies each need exactly once with bytes or an error. Needs deduplicate by path: the first waiter receives the bytes and followers resolve from the decoded-object map. Stale, unexpected or mismatched supplies are hard errors. Decoding happens inside the core on supply: digest, gzip framing, deterministic CBOR, envelope identity, context and parent routing ranges are all checked before the object is used.

A typical browser search has a small number of waves. Bootstrap fetches the head, then six assets in parallel: the client entry, worker, runtime shim, core module, manifest and active profile index. Search waves carry deduplicated term leaves and posting chunks from all clause and field matchers. Snippet data takes two further waves, page leaves then fragments, because a fragment descriptor is known only after its page leaf is read.

Speculative prefetch widens waves to save round trips when the object cache is enabled: remaining term jobs, sibling leaves of an active route, and level-one filter leaves alongside the first matcher wave. Native hosts fetch with concurrency 16 by default; the worker uses 24. A long-lived engine caches decoded objects in a bounded cache of 32 MiB by default, and a browser snapshot refreshes at most every ten minutes.

The summary optimisation sits on top of this. For a paged, single-word, non-prefix clause with one exact key, the matcher consumes the term summary and never opens posting chunks during scoring. After selection, chunks open only for winning documents, and reconstructed weights are verified against the summary. Unpaged queries disable summaries, because every hit needs its positions anyway.

## The read path, wave by wave

<!-- sec id=readpath deck="Bootstrap costs two waves, search costs one to three, snippets cost two; bytes follow term frequency, not corpus size." claims="T48 T50 T51 T52" -->

Read performance in Tsuri is a count of sequential HTTP waves first and a byte count second. Parallel requests inside one wave cost one round trip plus transfer; waves cannot overlap, because each wave names objects discovered in the previous one. The design spends its effort on wave count: prefetching during bootstrap, merging every clause and field matcher into shared waves, and scoring from summaries so posting chunks stay closed.

![Query waves](figures/waves.json "schematic · read path")

**Finding.** Bootstrap costs two waves, search one to three, snippets two; wave count, not request count, sets cold latency on a wide-area link.

Bootstrap is two waves. Wave one fetches `head.json`, about 620 bytes, with revalidation, because the head is the only mutable file and names the active generation. Wave two fetches six assets in parallel: the client entry, the worker script, the runtime shim, the core module, the manifest and the active profile index. The compressed client bundle is 362.1 KiB, of which the core module is 351.3 KiB, and the English profile index on R10k is 54.1 KiB. Measured cold bootstrap on the 10,000-page synthetic profile is 77.5 milliseconds at the median and 95.7 milliseconds at the 95th percentile over seven requests. A modal search component defers the whole load until hover, focus or the keyboard shortcut, so pages that never search pay nothing. [[browser-runtime:20-24]] [[budgets:44-51]]

Search waves carry term leaves first. A single mid-frequency word needs one wave of term leaves in the measured R1k waterfall, and its score summaries make posting chunks unnecessary until selection. Common words, two-word conjunctions and phrases need two waves, term leaves then posting chunks for candidate documents, because chunked terms defer until candidate intersection. Prefix queries need up to three waves when automatic fallback fires, since fallback spawns only after exact matching returns nothing. Filtered and sorted queries add filter and sort leaves, prefetched alongside the first matcher wave when the object cache is enabled. Measured cold search after bootstrap on R1k over a simulated 25 millisecond round-trip, 20 megabit link runs 77.9 to 214.8 milliseconds across query classes, 2.0 to 4.3 times faster than Pagefind on the same corpus, because Pagefind defers its module and metadata downloads into the first search call. [[browser-perf:9-13]] [[browser-perf:31-38]]

Bytes fetched follow the terms, not the corpus. On R10k, measured cold transfer for a single mid-frequency word with ten snippets is 236.6 KiB over 24 requests: 98.5 KiB for the query and 137.3 KiB for snippet data. A common stopword costs 576.4 KiB over 40 requests, a two-word conjunction 605.7 KiB, an exact phrase 493.1 KiB, a five-character prefix 268.9 KiB, and a filtered and sorted query 658.5 KiB. Ratified ceilings sit roughly ten percent above each measured value, so a regression in transfer fails a budget gate instead of drifting. The stopword class is the expensive one in bytes, because its posting chunks hold occurrences for most of the corpus; summaries cap the scoring cost, and chunk fetches for the winning page set the floor. [[budgets:32-42]]

Snippet data is two waves by construction. Page leaves route document identifiers to fragment digests, and fragments are named only inside page leaves, so ten snippets cost a page-leaf wave and a fragment wave: 14 to 18 requests and 90.3 to 170.2 KiB on R1k depending on query class. Pagefind fetches ten snippets in one wave from truncated hashes held in its metadata, and wins that leg on a cold wide-area link, 73 to 104 milliseconds against 152 to 207. The full 32-byte digest is the reason: Tsuri verifies every fragment against a complete SHA-256 digest, and complete digests for 10,000 pages do not fit a metadata file a reader should download. Warm, the order reverses for common words, because excerpt extraction from cached fragments takes 2.7 to 12.8 milliseconds for ten results. [[browser-perf:42-49]] [[browser-perf:51-52]]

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

<!-- sec id=results deck="Search returns references; page data loads lazily, in batches, against the same generation." claims="T38 T39" -->

A search response contains document identifiers, scores and owned positions and weights per field. It contains no URL, title or excerpt, and the search path never reads page leaves or fragments. That separation is what makes the first result cheap and the snippet cost explicit.

Calling data on a result validates the reference against the current snapshot generation; a stale reference fails instead of resolving against a new index. The page leaf routes to the fragment, digests are verified, and the excerpt is the earliest 30-token window with the greatest summed occurrence weight, with highlight ranges in both UTF-8 bytes and UTF-16 code units for JavaScript. Heading sections containing matches produce anchor sub-results with their own excerpts and deep links. Title and metadata matches produce per-field excerpts.

Concurrent data calls in one microtask coalesce into one batch operation. The batch cursor deduplicates page leaves and fragments across results in two parallel waves, and a whole-batch failure falls back to per-item calls so error codes stay independent.

## Bootstrap and trust

<!-- sec id=trust deck="Trust anchors in the page and the chosen prefix; every later byte is verified against a digest." claims="T13 T14 T40" -->

The head file is mutable and cannot authenticate itself, yet it names the code that will run. Trust therefore anchors in the inline bootstrap embedded in the page and in the operator-chosen origin and prefix. The bootstrap is under 4 KiB. It fetches the head with revalidation, same-origin credentials, redirects treated as errors and a byte cap, then validates the schema, the client entry shape, its origin and prefix, and its digest and size. A schema mismatch asks for a bootstrap upgrade instead of running unknown code.

Speculative prefetch starts only for digest-shaped manifest and object paths, and aborts if entry verification fails. The client entry bytes must match the head's size and digest before import. The verified entry holds build-time digests of its siblings, and each sibling is checked before use. The core module compiles on the main thread and transfers to the worker, so a respawn does not download it again.

The worker fetches only the head and digest-shaped object paths, with per-need byte limits. It allowlists the module imports to a fixed synchronous WASI surface and rejects a module with the wrong shape. Inside the core, every supplied object is validated before use, and the head's client and profile entries are cross-checked against the manifest. Rendered excerpts escape all text and insert only mark elements around validated ranges.

## The worker

<!-- sec id=worker deck="A synchronous TinyGo reactor with host-owned fetching, one operation at a time, and respawn on trap." claims="T41 T42" -->

The browser core compiles with TinyGo to a synchronous WASI reactor: no scheduler, no JavaScript promise integration, no cross-origin isolation headers, across Chromium, Firefox and WebKit. The bundle is 362.1 KiB compressed, of which the core module is 351.3 KiB. A small runtime shim implements exactly the synchronous import surface the module needs, with bounds-checked memory access.

The reactor exposes versioned operations: open, query, data, data batch, analyse, profiles and filter values. One operation runs at a time; the worker serialises page requests through a queue, fetches each need wave, and supplies results back in deterministic order. Fetch failures travel as structured errors preserving host codes such as not-found and size-limit. Prefetched head, manifest and profile bytes are consumed as the first needs, so a warm bootstrap refetches nothing.

An unexpected trap terminalises the worker, aborting fetches and rejecting queued calls. The next call respawns a worker from the already-compiled module. Native concurrency is expressed the same way as browser concurrency: inside one operation, as need waves and parallel matchers, never as concurrent operations on one engine.

## Cold, warm and cached

<!-- sec id=cold-warm deck="Cold pays waves and compilation, warm pays scoring only, and a repeat query fetches nothing." claims="T49 T53 T54" -->

Three regimes decide read latency, and they have different bottlenecks. Cold means a fresh worker, an empty object cache and no compiled module. Warm means the module is compiled, the profile index is resident and term leaves from earlier queries sit in the decoded-object cache. A repeat of the same query is the limiting case: zero requests and zero bytes, with latency set by scoring and excerpt extraction alone.

Cold latency is wave latency plus compilation. On R10k in Chromium on loopback, top-10 search with ten snippets measures 308 milliseconds cold for a prefix query, 309 for a single term, 376 for an exact phrase, 428 for two words, 482 for a common word and 508 for a filtered and sorted query. Firefox and WebKit run higher, up to 700 milliseconds for the filtered and sorted class. The ratified cold ceiling is 5 seconds at the 95th percentile, and the measured 95th percentile on the synthetic profile is 606.2 milliseconds, so the ceiling is a regression gate with wide headroom, not a description of typical behaviour. On a wide-area link each wave adds a round trip, which is why wave count, not request count, is the cold metric the design optimises. [[browser-runtime:28-37]] [[budgets:44-51]]

Warm latency is scoring latency. The same R10k classes measure 7.4 milliseconds warm for prefix, 14.3 for a single term, 21.2 for two words, 27.8 for a common word, 29.7 for filtered and sorted, and 48.7 for an exact phrase, all medians in Chromium with ten snippets. Peak module memory on these paged queries is 14 MiB. The decoded-object cache is bounded at 32 MiB by default in a long-lived engine, and a browser snapshot refreshes at most every ten minutes, so a reader who searches repeatedly works against one generation with no revalidation traffic between queries. [[browser-runtime:28-37]]

Cache behaviour splits by object kind. Immutable objects under digest names carry a one-year immutable cache header, so the HTTP cache serves them across sessions and the worker cache serves them within one. Only `head.json` revalidates. A returning reader therefore pays one small revalidation, then reuses bundle, profile and any term leaves the browser kept. Speculative prefetch trades bytes for waves inside a session: sibling leaves of an active route and level-one filter leaves fetch before a matcher proves it needs them, which shortens cold searches on high-latency links and wastes transfer when the guess is wrong. Prefetch is tied to the object cache being enabled, so a host that disables caching also disables speculation.

Unpaged queries are the memory edge. Returning every hit materialises positions for the full match set, and the synthetic profile measures 160.0 MiB peak module memory for a 10,000-hit unpaged return with a first snippet, against 14.0 MiB paged. Result slabs of 4,096 positions and contiguous occurrence slices keep that path linear; the paged path avoids it by construction, since positions materialise only for selected documents. [[budgets:48-51]] [[browser-runtime:22-24]]

## Where reads are slow

<!-- sec id=slow-reads deck="Exact phrases and low-frequency terms lose to Pagefind warm; bootstrap and snippets lose cold; common words win by an order of magnitude." claims="T55 T56 T57" -->

An honest read-performance account names the losing classes. Warm exact phrases and low-document-frequency terms are the weakest: on R1k, Pagefind answers warm low-frequency and exact-phrase searches in 1.6 to 4.0 milliseconds against 7.0 to 33.0 in Tsuri, and the warm exact phrase median is 29.5 milliseconds in Chromium against 1.6. Adjacency checking over occurrence lists is the cost. Phrase deferral bounds which chunks open, but every candidate document still pays position intersection per field, and a stopword phrase has candidates everywhere. A phrase index or positional skip structure would change this; neither exists in Format Major 3. [[browser-perf:11-13]] [[browser-perf:31-38]]

Cold bootstrap loses to a lazy stub. Pagefind initialises in 51 to 61 milliseconds because its first script defers the module and metadata into the first search; Tsuri spends 239 to 275 milliseconds eagerly fetching and compiling, then answers the first search 2.0 to 4.3 times faster. Which total wins depends on whether the reader searches: for a reader who opens search, Tsuri totals are lower on common-word and filtered classes and higher on single-term, phrase and prefix classes in the R1k wide-area table. The modal component's deferred load is the mitigation for readers who never search. Bundle size points the same way: Pagefind ships 155.3 KiB compressed against 362.1 KiB, the price of eleven stemmers, CJK segmentation and the full query core in the module. [[browser-perf:9-13]] [[pagefind:1-3]]

Cold snippets lose one wave, as the read-path section states: two waves against one, 152 to 207 milliseconds against 73 to 104 on the simulated wide-area link. Inlining truncated fragment hashes in the profile index would close the gap and weaken verification to a truncated digest; the design keeps full digests in page leaves.

The winning class is the common word. Warm searches for a high-frequency term run 10.0 to 13.0 milliseconds in Tsuri against 121.0 to 189.0 in Pagefind, a factor of 9.7 to 14.5, because score summaries answer ranking from the term leaf without unpacking every occurrence in the corpus. Two-word and filtered classes win warm by smaller factors for the same reason. The pattern is consistent: Tsuri pays fixed costs early, at bootstrap and in summary arrays at index time, and per-query cost then scales with the winning page instead of the match set. Classes where the match set is small and adjacency dominates invert the advantage, because there is little match-set cost to save. [[browser-perf:9-13]]

Prefix expansion sits between the classes. A prefix clause issues exact jobs, a range job over the terms tree and exact jobs for every proper prefix of the typed text, so cost grows with the number of terms sharing the prefix and with prefix length. Automatic mode avoids the range job when exact matching succeeds, at the price of an extra wave when it fails. Measured warm prefix latency is the fastest class on R10k at 7.4 milliseconds, and cold transfer for a five-character prefix is 268.9 KiB, below the single-word class, because the range job reads contiguous leaves. Short prefixes over a large vocabulary are the unmeasured edge: a two-rune prefix matches a wide key range, and no budget class covers it yet.

# Assessment

<!-- part id=part-assessment tier="OBS" art=plain deck="Write amplification, the trade-offs each choice makes, measured budgets and stated limits." -->

## Write amplification

<!-- sec id=amplification deck="A typo writes 8 objects and a three-word insert writes 373; positions explain the difference." claims="T11 T12 T43" -->

On R10k, a one-page typo edit writes 8 objects and 112.6 KB. A one-page three-word insert writes 373 objects and 4.64 MB, which is 2.9 percent of the public index. The difference is positions.

![Write amplification](figures/amplification.json "schematic · assessment")

**Finding.** A typo writes 8 objects and a three-word insert writes 373, because absolute positions shift for every later term in the page.

A typo substitutes one word for another. Token positions in the page do not move, so two terms change their posting lists, and the remaining writes are the fragment, the page leaf, tree ancestors, the profile index, the manifest and the head. An insert shifts the position of every token after the insertion point. Postings store absolute field-local positions, so on a page of about two thousand words, hundreds of distinct terms each have a position that moved. Every term leaf containing one of those terms is dirty, and chunked terms among them rebuild their posting trees, although unchanged chunks deduplicate at the sink and are not rewritten.

Two implementation choices widen the effect. Preparation dirties every old key and every new key of a touched document, instead of diffing postings per key, so even a typo touches hundreds of terms at the merge stage; most reassemble byte-identically and their leaves reuse parent descriptors, which is why the typo still writes 8 objects. And content-defined re-cutting can shift a leaf boundary into its neighbours, which the merge handles with a conservative one-leaf lookahead.

Insert position matters more than insert size. Three words appended at the end of a page cost about the same as a typo; three words at the start are the worst case. The comparison point is the incumbent: on the same edit, Pagefind rewrote 143 of 145 English index files, about the same byte count spread over nearly the whole index. Tsuri's 2.9 percent is the content-defined chunking doing its work.

Fixes exist and each moves the cost. Document-level postings with positions resolved from fragments would make inserts cost like typos, at the price of fragment fetches during phrase confirmation. Gap or fractional positions would avoid renumbering until gaps exhaust, at the price of larger postings and a rebalancing policy. Block-relative positions would confine renumbering to one block, at the price of wider postings and boundary handling in phrase matching. No encoding keeps absolute positions in postings, immutable content-addressed chunks and cheap inserts at once; the design keeps the first two.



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

Two costs deserve plain statement. Exact-phrase warm queries are the weakest measured class against Pagefind, because adjacency checking over occurrence lists is more work than the incumbent performs on that corpus. And the deep check proves canonical shape and assembly from records, but term postings are rebuilt from the live tree, not re-derived from documents, so a wrong-but-canonical posting written by incremental merge would pass it. The test suites, property tests and fault injection carry that part of the assurance.

## Budgets and limits

<!-- sec id=budgets deck="Measured ceilings for build, update, storage and browser latency, and the limits stated as limits." claims="T46 T47" -->

Budgets are ratified against the reference corpora on two cores with a 1 GiB cgroup. Full build and publish on R10k must finish within 180 seconds and 256 MiB of resident memory; measured values are 155.2 seconds and 109.0 MiB. A one-page edit must finish within 10 seconds; a no-op within one second with zero objects. Public storage must stay under 0.95 times the source HTML; measured is 0.92. Private state must stay under a quarter of public bytes; measured is 9.0 percent.

Browser budgets cap the compressed client at 3 MiB with a 380 KiB maintainer target, cold first result at 5 seconds at the 95th percentile, warm at one second, and peak module memory at 512 MiB. Measured values sit far inside the ceilings: 362.1 KiB bundle, 606.2 milliseconds cold at the 95th percentile, 287.3 warm, 14 MiB peak module memory on paged R10k queries. Cold transfer budgets bound requests and kilobytes per query class, from 280 KiB and 24 requests for a single mid-frequency word with ten snippets to 700 KiB and 42 requests for a filtered and sorted query, each ceiling set about ten percent above the measured value. Read budgets are therefore regression gates: they fail when a change adds a wave, a chunk fetch or a summary regression, long before a reader would notice. [[budgets:32-51]]

The limits are part of the contract. Query syntax is words, quoted phrases, asterisks and CJK runs; filters, sorts and facets are API options. There is no typo tolerance, no proximity operator and no vector search. The writer is one local process with explicit directories. A larger stress profile must complete or fail cleanly inside 1 GiB without corrupting state. Each limit is stated where a reader would otherwise assume the capability exists.
