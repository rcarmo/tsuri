# TSURI-006 index layout, loading and ranking

This document refines [SPEC.md §4, §6 and §7](../SPEC.md). It covers:

- the shape of a generation
- the content-defined chunked tree used for every collection
- the manifest and head
- routing and loading by a reader
- verification
- the base ranking

Records are encoded as in [TSURI-005](TSURI-005-format.md), and private state and updates are in [TSURI-007](TSURI-007-incremental.md). The rationale and sizing are in [index layout decision](../decisions/index-layout.md).

Package `tree` implements chunking, editing and diffing. Package `index` assembles collections into a generation. Package `search` reads it through a `Fetcher`.

## Generation shape

A generation is one manifest plus the objects reachable from it. Each profile (analysis language) has these collections:

| Collection | Role | Key → row | Read by |
|---|---|---|---|
| Profile terms, one tree per profile | terms | retrieval key + U+0000 + field → DF, postings (inline or chunked) | text queries |
| Term postings (per large term) | postings | document ID → posting | text queries for that term |
| Filters | filters | `field U+0000 value` → document set (inline or chunked) | filtered queries, facets |
| Filter members (per large set) | members | document ID | as above |
| Statistics | stats | document ID → word count per field | ranking (lengths) |
| Values | values | document ID → URL, fragment descriptor | whole-generation validation |
| Sorts, one tree per field | sorts | document ID → value | explicitly sorted queries |

Fragments are separate objects referenced from both value rows and the manifest page table. Result data uses the page table and fragment URL, so no values route is needed. Profile totals (*N*, per-field documents and words) live in the manifest and equal the statistics tree's root aggregates.

## Requirements

| ID | Requirement |
|---|---|
| TSURI-006.1 | Every collection is a CDC tree (§ [Chunking](#content-defined-chunking)). Its shape, and therefore every object digest, depends only on its rows and the chunking parameters, never on edit history. |
| TSURI-006.2 | The full builder and the incremental updater use the same tree code. A full build is an update from empty trees. For the same live documents and the same document-ID assignment, both produce byte-identical objects, manifest and head. |
| TSURI-006.3 | Each live profile has one shared terms tree, `body` and `title` field metadata, and statistics and values trees, even when a tree is empty. Selected metadata fields, filters and sorts appear only when configured (TSURI-007.2). A metadata field covers only documents that have a value for it. |
| TSURI-006.4 | Chunking parameters are fixed for format minor 0, counting the canonical item bytes defined below (not enclosing record/array headers or collection context): every role and level (leaves, internal nodes, posting chunks and member chunks) targets 64 KiB, min 16 KiB, max 256 KiB; terms root limit 128 KiB, other roots 4 KiB; inline posting limit 4 MiB, inline member limit 4 KiB (see `docs/decisions/pagefind-application.md`). Changing a parameter changes the format minor. Phase M0 may revise these values before the first release. |
| TSURI-006.5 | A term's postings, or a filter's members, are stored inline when their inline encoding (absolute first ID) is at most the inline limit; otherwise they form a postings or members tree whose root is embedded in the row. The choice depends only on the current row content. |
| TSURI-006.6 | The manifest is a kind-1 object (TSURI-005). It embeds the root of every tree. Its stored size must not exceed 1 MiB. It includes a document-to-fragment table per profile; representative R10k measurements remain pending. |
| TSURI-006.7 | `head.json` is `{"schema":"tsuri-head-v1","format_major":2,"manifest":{"path","digest","size"},"client":…}`. The manifest path is `manifests/<digest>.cbor.gz`. `client` is the browser entry (TSURI-012.3). Readers reject any other `format_major`. |
| TSURI-006.8 | `Output.Write` is a local single-writer exporter: it writes the objects not already present, then `head.json` last via a unique temporary file and rename, and skips the head when its bytes are unchanged. It has no journal or receipt and is not publication (TSURI-007). |
| TSURI-006.9 | A `Fetcher` receives a byte limit with each request and fails with `size_limit` rather than read more than one byte beyond it: 4 KiB for the head, 1 MiB for the manifest, and the descriptor's stored size for objects. `search.Open` verifies the manifest's size and digest against the head and rejects unsupported schemas or majors. |
| TSURI-006.10 | A query loads only the nodes, leaves and chunks on its routes. Compact text results do not load values or fragments. Ranking loads statistics leaves only for matched documents. An explicit sort loads only that field's sort tree. `data()` loads one fragment using the manifest page table; it checks reference field lengths against the fragment and the verified posting word counts, with no statistics route. |
| TSURI-006.11 | Objects are decoded with `format.DecodeRecord` and then checked in their referencing context (TSURI-006.12). Objects first loaded by a request are cached under their full descriptor only when the whole request succeeds; after any failure they are discarded. A descriptor that conflicts with a cached or earlier-in-request descriptor for the same digest fails with `descriptor`. |
| TSURI-006.12 | Context checks on load: a node has the role of its parent and level one less (a root's level is its own); its first `low` and last `high` equal the parent entry's range; its entries' counts and aggregates sum to the parent entry's. A leaf or chunk has the role's kind, its first and last keys equal the entry's range, its row count equals the entry count, and its analyser, profile, field, key or value equal the referencing context. Failures use the TSURI-005 codes. Analyser, profile and field mismatches use `incompatible_analyser` (TSURI-005.8); other context mismatches use `invalid`. |
| TSURI-006.13 | Any fetch, decode or context failure ends the request with a `search.Error` naming the path and code, with no results or fragment. A key or ID that falls between entries, or outside a root's range, is absent and is not a failure. |
| TSURI-006.14 | `search.Verify` loads the whole closure with the TSURI-006.12 checks and additionally requires: (a) every tree's chunk boundaries equal those the chunker produces for its rows (canonical shape); (b) manifest totals equal the statistics root aggregates; (c) profile documents equal the statistics and values row counts and their ID sets and the page-table IDs are equal, and page-table descriptors equal the value-row fragments; (d) each posting's word count equals the document's statistics entry for that field, and each posting document has one; (e) `df` equals the number of postings; (f) every filter member and sort row has a values row; (g) each fragment's document ID and URL equal its values row. |
| TSURI-006.15 | A tree has at most 8 levels including the embedded root. A route deeper than that fails with `invalid` before fetching the next object. |
| TSURI-006.16 | Prefix expansion and chunked postings are consumed object by object; a reader retains accumulated hits, not decoded leaves outside the byte-bounded cache. Disabling or evicting the cache must not change results, scores, positions or failures. |

`tree.VerifyCanonical` checks a complete collection through the shared contextual reader. It checks chunk cuts at each stored level using canonical absolute-row bytes (and canonical child-entry bytes for nodes), including maximum-size lookahead and the final cut. It also rejects a root that could have stopped at a lower level. Verification streams rows and retains route metadata and one leaf, not a second encoded copy of the collection. `search.Verify(ctx, fetcher)` returns the sorted unique reachable paths including `head.json`; `VerifyManifest` opens an explicit manifest and omits the head path. Full verification checks all declared assets and their exact size/digest as well as object dependencies. It is an audit, not a sparse publication callback.

## Collection assembly

`index.BuildProfileTerms(ctx, profile, fields)` assembles a shared profile terms tree; `index.BuildTerms(ctx, profile, field, documents)` is its single-field wrapper and assembles one field's terms from assigned document IDs and their `analysis.Analysis` values. Input order does not affect its result, and input data remains caller-owned. IDs are unique; each analysis has the current analyser version and the requested profile. Word counts fit `uint32`; term positions refer to that field's display-token coordinates.

For each retrieval key, each document posting owns its byte-sorted unique surface strings and remaps its runs to that row-local dictionary. Canonical absolute-ID rows include these dictionaries, so CDC cuts and stored chunks do not depend on surfaces in other documents. Document postings are ID ordered. Runs are ordered by `(weight, flags, surface)` and positions are sorted, deduplicated and delta encoded. Flags encode origin, term kind and variant as TSURI-005 specifies. DF counts distinct documents, not runs or term occurrences. Each posting stores the analysis's complete field word count.

The inline-size test includes the complete canonical `[0, postings]` body, with its first document ID absolute and subsequent IDs delta encoded. At most 4 MiB stays inline; larger posting bodies use `tree.Build` with the postings role and full analyser/profile/field/key context. The terms collection also uses `tree.Build`. The result includes the terms root and every emitted terms/postings object, deduplicated and digest ordered. Invalid analysis/context fails with a typed format error; cancellation returns no partial result. This primitive is not a full generation builder or incremental Prepare.

`index.BuildTermsStream` consumes occurrences ordered by retrieval key, field and document ID and emits the same terms root and object bytes through a sink. Occurrences within one key and document may have any order; duplicates have the same set semantics as `BuildTerms`. The stream checks term flags, positions, ordering and a consistent word count for each posting. A sink receives completed immutable objects and owns their bytes. The assembler retains only the current document's occurrences, a bounded inline posting prefix and one tree chunk plus routing entries. Invalid input, source or sink failure and cancellation return an error and no root; emitted objects are not a committed generation.

`index.BuildTermsSorted` accepts occurrences in any order, sorts bounded batches in caller-supplied disposable scratch and merges at most 32 runs at once before passing the ordered stream to `BuildTermsStream`. It removes its own temporary directory on success, failure and cancellation and returns no root when sorting or assembly fails. Its output bytes and input ownership match `BuildTermsStream`. It does not publish objects or replace a candidate.

SC-026 posting assembly uses sparse IDs 0, 7 and 4294967295, multiple local surfaces, all origin/kind/variant flags and repeated occurrences. Independent occurrence expansion checks every position, weight, surface, field word count and DF in a canonically verified closure. Reversing document/term order and concurrent assembly preserve exact root/object bytes and caller input. A one-document edit compares exact new/released descriptors and full-build bytes while preserving distant chunks; malformed inputs and failed reads return no partial delta. Canonical tree parameters are fixed by the collection role.

`index.BuildFilters(ctx, profile, documents)` assembles the filters and members collections from assigned IDs and filter maps. IDs are unique, including documents without filters. Names and values are non-empty UTF-8 without U+0000; profile and field context names follow the same rule even for empty collections. Repeated values in one document contribute once. An empty value set contributes no membership. Rows are ordered by `field U+0000 value`, and each row's IDs are sorted and delta encoded. Counts are distinct-document counts.

The complete canonical `[0, member_deltas]` body stays inline at 4 KiB and uses a contextual members tree above that limit. Both collections use `tree.Build`. The returned closure is unique and digest ordered. Caller maps and slices are not mutated; invalid inputs and cancellation return no partial result. This primitive performs no query filtering, facet computation or sort assembly.

### Profile assembly

`index.Document` holds an assigned ID, URL, title and extraction. `index.AnalyseDocument` validates that the extraction uses a current HTML or text profile, its language maps to the requested analysis profile, and its display-token positions and UTF-8 byte spans agree with the display text. It analyses body, the effective plain-text title at weight 48 and each selected metadata value that is present at weight 24. A non-empty metadata `title` overrides the supplied title for analysis and the fragment's title. An empty metadata title is treated as absent and omitted from fragment metadata. The name `title` is reserved and cannot be selected as metadata, including in stored configuration (TSURI-003 searchable-field derivation). Literal markup in title or metadata remains plain text. It produces a kind-9 fragment and a contribution summary containing field retrieval keys, filters, typed sorts and the fragment descriptor. Only the public fragment contains extraction text; the summary contains none.

`index.BuildProfile(ctx, name, metadata, documents)` builds one non-empty profile. Metadata selection is sorted and unique, with at most 254 names: body and title occupy field indices 0 and 1, and metadata occupies the remaining `uint8` indices in selection order. IDs and live URLs are unique. A mismatching extraction profile, malformed source or invalid row returns no partial output. A field whose live sort values have different types returns `index.ErrSortTypeConflict` (`sort_type_conflict`) before assembly. Generation assembly must also enforce this rule across profiles.

The builder calls the shared terms and filters assemblers, and builds statistics, values and each typed sort collection with `tree.Build`. Every document has body and title statistics, including zero lengths; a selected metadata field covers only documents with that value. Manifest-facing document and word totals come from the statistics root aggregates, not independent counters. The result holds the profile, its complete digest-ordered object closure and ID-ordered contribution summaries. Empty generations omit profiles rather than calling this builder with no documents. This operation does not assign IDs, write private state or publish.

### Generation assembly

`index.BuildGeneration(ctx, options, documents)` assembles all live profiles from assigned document IDs. Options supply a non-empty UTF-8 lineage, a non-zero revision, ordered metadata selection and ordered client asset descriptors. Asset paths, digests and sizes follow the manifest contract; the builder does not read asset files. The metadata selection is validated even for an empty generation.

Document IDs and live URLs are unique across the entire generation. A sort field has one live type across every profile; conflicting types return `index.ErrSortTypeConflict`. Documents are grouped by `analysis.ProfileFor(extraction.Language)` and assembled with `BuildProfile`. Profiles are ordered by name bytes, contribution summaries by document ID, and the complete object closure by digest. The manifest uses the current analyser and ranking versions and the supplied lineage and revision. Its stored size must not exceed 256 KiB.

The result contains the manifest, its encoded kind-1 object, every reachable public object (including that manifest), and text-free contribution summaries. An empty generation contains only the manifest, with no profiles, leaves or fragments. Input order does not affect bytes; inputs and outputs have independent mutable storage. Invalid inputs or cancellation return no partial generation. This pure assembly operation neither assigns IDs nor writes a head, private state or public output.

## Content-defined chunking

`tree.BuildStream` accepts ascending collection rows and sends each immutable object to a caller-supplied sink as soon as its chunk is complete. It retains one leaf and the routing entries needed to construct the embedded root, without retaining emitted object bytes. Its root, descriptors and object bytes equal `tree.Build` for the same rows. Empty input returns the empty root. Duplicate, unordered or invalid rows, cancellation, a failed input source or a failed sink return an error and no root; objects already sent to the sink are not a committed generation. Input and sink retain ownership of their values. `Collection.Item` validates its supplied typed row without decoding the newly encoded row. Encoded item bytes and subsequently decoded values are independently owned.

Each tree level is a sequence of *rows* (at level 0) or node entries (above), in ascending key order. The chunker cuts it into chunks:

1. For each item *i*, compute:
   - **size** *r*: the canonical CBOR length of the item, with document-ID rows encoded with an absolute ID;
   - **hash** *h*: the first four bytes, big-endian, of SHA-256(`"tsuri-cdc-2"` ‖ role byte ‖ level byte ‖ canonical CBOR of the item's key). For a node entry the key is its `high`.
2. Keep the running size *s* of the current chunk, including item *i*.
3. Cut after item *i* when either:
   - *s* + *r*ₙₑₓₜ > max, where *r*ₙₑₓₜ is the next item's size; or
   - *s* ≥ min and *h* < ⌊2³² · min(1, *r* / (target − min))⌋.
4. The last item always ends a chunk.

A single item larger than max forms its own chunk. Row and entry limits make this impossible except at level 0 of a leaf whose single row is within the inline and root limits.

The hash depends only on the key, and the cut probability is proportional to bytes, so chunk sizes are roughly geometric above min and edits resynchronise at the next surviving cut point.

Building a tree:

1. Chunk level 0 into leaves (or posting/member chunks) and emit one entry per chunk.
2. While the complete canonical `[role, level, entries]` root tuple exceeds the root limit, chunk its entries into nodes with the node parameters and emit their entries one level up.
3. The remaining sequence is the root, embedded in its parent (the manifest, a term row or a membership).

An empty collection has the root `[role, 0, []]`.

### Posting assembly storage

SC-029 measures canonical posting assembly before tree construction, envelope encoding or compression. One hundred documents with one hundred occurrences each, using key `word((document+position)%200)`, produce 199 keys and exactly 10,000 occurrences within 4 MiB allocated per assembly. Posting-row capacity equals the distinct document count, including unsorted IDs 9, 3 and 20 with three occurrences each. Observations preserve exact IDs, posting-local word counts, surfaces, weights, flags and positions, and leave the input unchanged.

`index.ObservePostings` reports each newly assembled posting row by profile, field and absolute document ID. `index.EditTerms` compares a retained posting against the changed analysis before assembly. Exact equality includes the ID, word count, surfaces, positions, weights and flags; term order and repeated identical occurrences do not change posting meaning. This comparison allocates no temporary maps. Equal postings are retained without assembly in inline and chunked routes. A title-only edit assembles no body or unchanged metadata posting rows. SC-029 observes the actual assembler calls, requires changed title work, compares complete-generation bytes and exact deltas, and verifies unchanged parent, caller and stored bytes.

### Incremental field terms

`index.EditTerms` accepts the published terms root and changed document IDs. Each `index.FieldChange` supplies the document's previous field retrieval keys and its replacement analysis, or nil for removal. Previous keys are unique and ascending. A claimed previous posting must exist; a posting not claimed by the previous keys must not already exist for that ID. Analyses follow the same validation and canonical assembly as `BuildTerms`.

The editor routes the union of previous and replacement keys, edits only their affected posting-ID windows, and updates `df` from those edits. It returns the terms root, newly reachable objects and replaced descriptors; unchanged descendants are not copied into the result. No effective edit returns byte-identical roots and no objects. Applying the result over its parent store must equal a full build with the same assigned IDs, including inline/chunk transitions.

For an inline/chunk transition, a bounded ordered probe may inspect a candidate posting body until its canonical encoding exceeds 4096 bytes. The probe retains no prior leaves, stops without fetching another leaf after exceeding the limit, and does not run when the document count alone proves the body cannot fit. It can read the root routes and leaves supplying that bounded prefix, including the leaf containing the first over-limit row. This fixed encoding-transition work is separate from affected-ID routing and is included in Prepare's read counters.

### Field posting reuse acceptance

SC-029 checks `index.EditTerms` against default CDC boundaries, exact full-build bytes and independently specified posting rows. Its fixture has 4096 holders of `heron`, local word count 3 and weight 24 at position 0. Changing DocID 0 to position 1 preserves all other rows, keeps at least two unchanged posting chunks and emits only the exact new closure delta. Released descriptors are exactly the parent closure absent from the complete candidate. The chunked term retains DF 4096; each posting has the surface `heron`, one primary run and the independently expected position. Caller analyses and parent stored bytes remain unchanged.

### Durable field preparation reuse acceptance

SC-029 also checks `build.Prepare` after a verified publication and private-store commit, using ordinary CDC parameters. Its posting fixture has 4096 English documents with body `heron marsh` and title `title`. Only DocID 0 changes its body to `marsh heron`. Both terms retain DF 4096, body word count 2 and primary weight 24. Their positions swap only for DocID 0; each term preserves at least two distant posting chunks.

The lexical fixture has DocID 0 with body `heron marsh` and DocID 1 with 4096 distinct words. Word *i* is `kingzz` followed by four little-endian base-26 lower-case letters for *i*, then `q`. Its position is *i*, word count 4096 and weight 24. Swapping DocID 0's two words changes their positions without changing any padding posting. The body term tree has at least three actual leaves and preserves at least two unchanged leaves.

Each candidate analyses one document, preserves every unchanged private holder and matches the complete generation with the same assigned IDs. Manifest bytes, the full public object closure, newly installed objects and public released descriptors agree exactly with independent complete-build differences. Applying the actual delta over the parent, excluding releases, passes canonical tree and generation verification. Preparation preserves the committed private pointer, hosted bytes, original stored public objects and caller input. Transient encoding counters are not installed-object counts.

## Incremental filters and members

`index.EditFilters` accepts a filters root and `index.FilterChange` rows containing assigned IDs and previous/replacement field-value sets. Values have set semantics, including repeated or reordered input values; empty sets contribute no membership. Invalid context names, values or duplicate changed IDs fail before a delta is returned. Each claimed previous membership must exist, and an unclaimed membership for a changed ID must not already exist in an affected field-value pair.

The editor routes the union of affected field-value pairs and member IDs, updates counts, and applies the shared tree editor. Results contain only newly reachable objects and exact replaced descriptors, never transient member chunks discarded by an inline transition. Empty memberships have no row. The bounded inline probe described above applies to member bodies too. Roots, emitted bytes and releases equal a complete build with the same IDs; repeated equivalent set input emits nothing and never changes caller maps or slices.

## Incremental typed sorts

`index.EditSorts` accepts ordered profile sort roots and `index.SortChange` rows containing assigned IDs and previous/replacement `DocSort` lists. Each list has unique fields in ascending byte order; values use the canonical scalar encoding for their declared type. Changed IDs are unique. Claimed previous rows must exist with exactly the supplied type and value; an unclaimed row must not already exist for that ID in an affected field.

Edits route only affected fields and ID windows. A field keeps its existing type while any unchanged rows remain. A replacement type is permitted only when the change set accounts for every previous row, and all replacement rows agree on one type; otherwise the editor returns `sort_type_conflict`. Counts come from root summaries, not a scan of unchanged rows. Empty sort roots are omitted. Unchanged fields require no object reads.

The result holds owned ordered roots, newly reachable objects and exact replaced descriptors. Roots and object deltas equal a complete build with the same IDs. Statistics and values use ID-row edits through the shared tree API directly; Prepare composes these with terms, filters and typed sorts. Cross-profile sort-type agreement is checked over the candidate profile metadata.

## Editing

An edit is a sorted set of row upserts and deletions. For each affected level, the updater includes the preceding chunk when the next-item size can change a maximum-size cut. It re-chunks forward until a cut ends at an old cut and all edits through that cut have been applied. The next merged item supplies the look-ahead for a maximum-size cut. Later edits start separate windows, rather than scanning the unchanged chunks between them. Unchanged chunks keep their entries and digests, so the result equals a full build (TSURI-006.2).

The edit returns:

- the new root
- the new objects
- the replaced objects

Diffing two roots descends only into entries whose descriptors differ. Publication planning, delta verification and GC use this diff (TSURI-007, TSURI-008).

SC-070 checks all ten roles through deterministic row upserts, removals and complete removal. After every edit, applying only the returned additions and releases to the previous closure yields exactly the complete-build descriptors and stored bytes. Both generations pass canonical verification; independently retained earlier roots still return their original rows and bytes. Reapplying equivalent rows emits no additions or releases and retains the root. This tree-level check does not replace the publication no-op head check.

SC-071 applies 1000 deterministic random single-row edits to 10000 initial key rows with ordinary CDC parameters. Every edit is compared with a complete rebuild, including the exact added and removed descriptor sets and all reachable stored bytes. Added chunks and removed chunks are counted separately at each stored level; each count averages at most three per edit. Separate distant-window, variable-size-row and root-growth/collapse tests remain required. Independent role/level CDC vectors determine cuts; the builder is not its own boundary oracle.

`tree.HasReference` checks one known object reference at its stored level by routing its high key. It compares the complete entry metadata when the digest matches and reads only route nodes, never leaf payloads. An absent range, height or digest returns false; conflicting metadata is an error. This supports global object deltas when the private source-key and URL-owner trees share immutable objects: a descriptor replaced in one root is not released while another candidate root still references it. Such presence checks follow affected reference ranges; they never scan either complete tree.

## Manifest

The payload is defined in TSURI-005. Readers must:

- reject a manifest whose roots have the wrong role
- reject one whose profile `documents` differs from the statistics root count
- reject one whose field `documents`/`total_words` differ from the statistics root aggregates

N for ranking is the profile `documents`. avgdl for a field is `total_words / documents` of that field.

### Head encoding

`format.Head` contains schema, format major, a manifest `FileRef` and an optional client entry `FileRef`. A file reference has path, lower-case SHA-256 digest and positive `uint32` size. The manifest reference uses exactly `manifests/<digest>.cbor.gz`, with size at most 1 MiB. A client entry uses exactly `client/<16 lower-case hex digits>/tsuri.js`; its agreement with the manifest asset list is checked when opening the generation. A library generation may omit the client entry.

`format.EncodeHead` validates and emits compact JSON in the order `schema`, `format_major`, `manifest`, `client`, omitting an absent client. Reference fields are ordered `path`, `digest`, `size`. `format.DecodeHead` accepts insignificant whitespace and property reordering but rejects invalid UTF-8, duplicate or unknown properties, missing or null required fields, explicit null client, trailing values and non-integer or out-of-range sizes. It reads a byte slice of at most 4 KiB and returns no partial head on failure. Failures use `size_limit` for the byte/manifest limits, `malformed` for JSON shape, `unsupported_schema` for the schema, `unsupported_major` for the major, `descriptor` for file digests and `invalid` for reference paths or zero sizes. The head byte-limit and JSON-shape checks precede schema/major and reference checks. Returned heads and encoded bytes are caller-owned.

### Local output

`index.NewOutput(ctx, generation, client, assets)` snapshots a complete `GenerationResult`, an optional head client reference and `AssetFile` values (`Path`, `Bytes`). It validates all public object encodings and descriptors, requires the exact manifest object and every descriptor reachable from it, and rejects surplus or private objects, including private-role nodes. Client files live under `client/`; their paths, sizes and digests must match the manifest asset list exactly. An optional head entry must equal one of those assets. Construction is pure and returns no partial output on invalid input or cancellation. It checks closure completeness, not the independent source/row equivalence required of publication or the cross-record semantic audit in `search.Verify`.

`Output.Write(ctx, destination)` is a single-writer local exporter. The caller owns exclusive access to that destination during the call. It creates missing directories, writes public objects and assets immutably, then the manifest, then the head. Each new immutable file is written to a unique destination-local temporary file, synced and linked to its final path without replacement; the directory is synced after installation. An existing immutable file is read with a bound of the expected byte length plus one, and must match exactly. It is never silently repaired or overwritten. Directory entries and files must not be symlinks or non-regular files. Files have mode `0644`, directories `0755` (subject to the process umask).

The head is written to a unique temporary file, synced and renamed to `head.json`, then the directory is synced. When its bytes already match, its file identity and modification time remain unchanged. All dependencies are checked or installed even for an unchanged head. Failures before the head rename leave the previous head untouched; a failure after it may leave the complete candidate visible. Abandoned immutable files are harmless. Temporary files owned by the call are removed on returned errors, and cleanup failures are reported. Cancellation is checked before file installation and head replacement. No journal, receipt, remote I/O or parent-head precondition is involved; this operation is not publication. Rooted filesystem operations constrain child paths, but this is not a defence against a hostile concurrent process with write access to the destination.

## Routing

Exact lookup:

1. Search the embedded root for the entry with `low ≤ key ≤ high`; none means absent.
2. Fetch its child and repeat until the leaf.
3. Binary-search the leaf.

A cold exact term routes `(key, field)` pairs through the shared profile root. Fields may share a terms leaf; the actual request count depends on the corpus and chunk boundaries.

Prefix lookup visits, in order, every entry intersecting the key range of the prefix (TSURI-009.6), with the same context checks.

Postings of a chunked term are read by walking its embedded root in document order. Phrase and conjunctive matching may skip chunks whose ID range cannot intersect the candidate set.

Document lookups (statistics for ranking, values, sorts) route by ID the same way. A query batches the IDs it needs per leaf, so ranking *m* matches needs at most one statistics route per distinct leaf.

### Staged loading

Readers load through a staged need/supply cursor, so the browser host can fetch objects and resume the core. A cursor has one outstanding need at a time and repeats the same need until it is supplied. It rejects wrong, duplicate or stale supplies, and it ends on cancellation or replacement without committing pending objects. Only the outer successful operation commits its objects to the cache. Root depth is 0. Depth 7 is the deepest valid level, giving at most eight levels including the embedded root (TSURI-006.15). A cursor retains copied routing metadata, not ancestor records. An ordered range cursor yields one borrowed validated leaf at a time; its next advance releases that borrow before loading another child. Exact bounds are inclusive. A term-prefix range visits only references whose ranges intersect keys starting with that prefix, including Unicode prefixes without constructing an invalid UTF-8 upper key. Bounds, collection role, root size and root depth are checked before fetching. Every loaded child, including a cache hit, passes the shared tree parent-context checks. Finishing a leaf or a route does not admit objects; only the successful outer request does so. Finishing an outer request with an unfinished route fails and discards its pending objects.

Metadata opening and refresh use the same native and host-driven cursor. Each need contains an engine-wide monotonically increasing token, path and byte limit; repeating an advance before supply returns the same need. A wrong, duplicate, foreign-cursor or replaced supply fails the cursor with `inconsistent` and publishes no staged metadata. Cancellation preserves its context error. Tokens cannot wrap or be reused after a snapshot change. Readers are single-owner; a fetch or clock callback that starts a replacement metadata operation invalidates the suspended operation before it can commit.

`format.DecodeManifest` checks a head manifest reference, exact stored length and digest before deriving the bounded decoded length from the gzip trailer and calling `DecodeRecord`. Gzip framing, CRC, canonical CBOR and manifest validation remain codec checks. Opening with a head also requires its optional client reference to equal a declared manifest asset. Metadata opening reads only the head and manifest; whole-generation validation is `Verify`.

`Options.CacheBytes` bounds accounted resident and pending decoded objects together. Zero selects 32 MiB; a negative value disables retention. Accounting includes typed structs, slice capacities, string bytes and a 512-byte per-object allowance; it excludes allocator rounding, unused map buckets and records borrowed by active query scratch after eviction. An object larger than the budget is used without retention. Least-recently-used eviction may remove pending objects, without admitting them. An outer request records every descriptor it has encountered even after eviction, so conflicting descriptors still fail. Finishing successfully admits only its remaining pending objects; failure, cancellation or replacement removes them. Resident records are rechecked in each referencing context before reuse. Snapshot refresh to an unchanged manifest preserves request and cache identity; a changed manifest discards both. Supply tokens share the engine sequence across metadata and object cursors.

## Ranking: `tsuri-ranking-v1`

A query is analysed with `analysis.AnalyseQuery` under the requested profile. A query word matches an occurrence when any of its keys equals the occurrence's key; compound-part query terms do not match. A document matches when every query word matches at least one occurrence in it.

For query word *w*, field *f* and document *d*:

- the occurrences of *w* in *d*'s field *f* are the distinct `(document, position)` occurrences of all of *w*'s keys (TSURI-005.9);
- tf(*w*, *d*, *f*) is the sum of their weights divided by 24, the body weight;
- *n*(*w*, *f*) is the number of the profile's documents in which *w* matches field *f*;
- *N*_f and avgdl_f are field *f*'s document count and total words divided by that count;
- |*d*|_f is the document's word count in field *f*.

$$
\mathrm{score}(d) = \sum_{w}\sum_{f} \ln\!\left(1 + \frac{N_f - n(w,f) + 0.5}{n(w,f) + 0.5}\right) \cdot \frac{\mathrm{tf}(w,d,f)\,(k_1 + 1)}{\mathrm{tf}(w,d,f) + k_1\left(1 - b + b\,\frac{|d|_f}{\mathrm{avgdl}_f}\right)}
$$

with *k*₁ = 1.2 and *b* = 0.75. The sum is over fields in which *w* matches *d*. A document must satisfy every query word in at least one field; phrase positions never combine across fields (TSURI-009).

Results are ordered by descending score, then ascending document ID. Each result lists its matched positions per field in ascending order.

## Reference corpus and metrics

The reference corpus and harness are maintainer tooling (`internal/refcorpus`, `cmd/refcorpus`). They are not part of the public API and are not linked into `tsuri`.

| ID | Requirement |
|---|---|
| TSURI-006.17 | `refcorpus.Generate(profile)` yields pages in ascending key order. Each page has a source key, URL, language and a complete HTML document (TSURI-002) with a `data-tsuri-body` root, `h1` title, `h2` headings with IDs, metadata `description` and `summary` (`data-tsuri-meta`), filters `section` (one value), `tag` (one to five values) and `year` (`data-tsuri-filter`), and sorts `date` (number) and `title` (string) (`data-tsuri-sort`). Output depends only on the profile: the same profile gives the same bytes on every platform and Go release. Randomness comes from a SplitMix64 stream seeded by profile seed, page index and purpose, never from `math/rand` or map order. |
| TSURI-006.18 | Profile `r65k` has 65,536 pages, seed 1, 70 % English and 30 % Portuguese pages, body length drawn from a fixed piecewise-uniform histogram approximating a log-normal with mean about 800 tokens (50–8,000), and per-language vocabularies of 60,000 (English) and 50,000 (Portuguese) words drawn by Zipf rank with exponent 1. The highest ranks are fixed function words; the rest are generated from language syllable tables, with Portuguese words carrying accents and `-ção`/`-ões`-style endings. Any prefix `r65k` slice of *n* pages equals the first *n* pages of the full corpus. `refcorpus digest` prints the SHA-256 of the canonical page stream; the 1,000-page digest is pinned in a unit test, and changing it requires review. |
| TSURI-006.19 | `refcorpus.NewMutator(profile, seed)` applies operations of a caller-chosen kind to a deterministically chosen live page: body edit (one paragraph replaced), metadata edit, tag edit, add and remove. The same seed and kind sequence give the same operations. Each page's content is a function of its index and its body, metadata and filter revisions, so a page edited and then reverted to the same revisions has the same bytes. Removed indices are never reused; added pages take indices from the profile's page count upwards. |
| TSURI-006.20 | `refcorpus measure` drives a `tsuri` binary through its CLI only: an initial complete site scan of the slice, then the configured record-operation batches (by default 1, 10 and 100 body edits, one metadata edit, one filter edit, one add, one remove and a no-op), each through `prepare` and, unless its plan is unchanged, `publish`, then a fixed query set through `search`. Every preparation explicitly binds `--out` to the same public directory used by publication and queries. With the explicit `--trace` measurement option, queries use `search --trace`; a missing trace fails the run. Without it, request counts and bytes are null. There is no automatic flag or command fallback. It writes a `tsuri-metrics-v1` JSON report: generator profile, slice and digest; binary digest and `version` output; OS, architecture and CPU count; for each operation, wall, user and system time and peak RSS of each command, objects and stored bytes added and removed under the output directory, whether `head.json` changed, and total output and private-state size; for each query, wall time, result count and, when `fetched` is present, request count and bytes (otherwise null). All work stays under the given empty work directory. Reports distinguish physical directory growth from live-generation reachability; they do not count retained objects as removed until the files disappear. |

### R65k layout acceptance inputs

SC-072 consumes a complete `tsuri-metrics-v1` report with `--metadata description,summary`, `--trace`, the default ordered batches and all seven standard query traces. The report's profile, regenerated corpus digest, executable digest and version must match the measured inputs. Every operation and query must include successful command, resource and trace records. The initial head and manifest, and the head immediately before and after the no-op, are retained as exact bytes. A separate cold exact-term trace isolates bootstrap, query and one-result `data()` fetches.

The layout budget file names its reviewer and date, binds the measured corpus and executable digests, and sets explicit limits for stored manifest bytes, cold query requests, one-result data requests, and one-page edit object and byte counts. Only a ratified file can pass. Validation checks the retained commands and logs against the report, compares every retained initial site page with the full seeded corpus and regenerates each ordered mutation input. The site must contain exactly the generated regular files. Missing, extra, changed or symbolic site files and missing, changed or symbolic mutation inputs fail acceptance. A synthetic or partial report, a slice, missing trace or resource, changed identity, unratified budget, missing phase trace, or non-identical no-op head cannot establish acceptance. Tests of rejection use synthetic fixtures and do not constitute a project execution receipt.

The cold exact-term trace starts a fresh CLI process with `--limit 1 --trace`. Its `open`, `query` and first `data` phase records come from the same search engine and partition the fetched paths in order (TSURI-001). A trace with no result cannot establish the one-result data cost.

## Acceptance

| Scenario | Check |
|---|---|
| SC-005 | Each of seven independent TSURI-005 defects is installed as a required object in a canonical generation with two matching holders. The membership case includes 4,096 live holders so its complete membership encoding exceeds the inline limit and the builder emits a real member chunk. The positive control returns both reviewed IDs and their fragments before injection. Fragment defects fail during Data; a duplicate-ID membership chunk fails during Query. Failures expose the golden's exact typed code and descriptor path. Query failure returns no partial response; failed Data returns neither a resolved result nor a fragment, while the unaffected holder still resolves. Repeating on the same engine fetches the failed descriptor again, gives the same typed failure and leaves no pending cache admission. These checks run with the default cache and with retention disabled. |
| SC-026 | The unchanged five-document corpus builds byte-identically in forward and reversed input order through BuildGeneration and NewOutput. Independently walking stored descriptors yields exactly the written public files and agrees with Verify. Re-exporting an identical generation preserves every byte and the head's inode and modification time. All ten independent reviewed queries retain exact URL order and positions, with scores within relative tolerance 1e-9. A separate canonical locality fixture has at least three body-term leaves from 4,096 unrelated words and one matching holder: a cold query reads exactly its terms descriptor route, using posting-local word counts without fetching statistics, values or fragments. With caching disabled, Data reads exactly that holder's statistics and values routes and its fragment. |
| SC-070 | Property test: for random corpora and random sequences of upserts and removals, every incremental result equals a full build of the final live set with the same ID assignment, byte for byte; `Verify` accepts every generation. |
| SC-071 | Shape test: each tree's chunks satisfy the min/max bounds and the cut rule; a single-row edit in a tree of at least 10,000 rows replaces at most 3 chunks per level on average over 1,000 random edits; edits never change chunks outside the resynchronisation window. |
| SC-076 | The 1,000-page corpus digest is reproducible; a prefix equals the full corpus prefix; generated EN/PT HTML retains metadata, filters and typed sorts. Maintainer scenario in `specs/tooling/`. |
| SC-077 | The same seed and operation sequence produce identical mutations, without reusing removed indices. Maintainer scenario in `specs/tooling/`. |
| SC-078 | The metrics harness records command resources and physical output changes for initial build, edit and no-op; unavailable traces are null. Maintainer scenario in `specs/tooling/`. |
| SC-072 | R65k budgets (phase M10): manifest stored size, cold exact-term requests, cold `data()` requests, and objects and bytes written by a one-page edit, measured and recorded against the ratified budgets. |

SC-026 scores come from `tools/ranking-oracle/oracle.ts`, which applies the formula to hand-counted term frequencies and lengths.

### Tree and reference-corpus assertions

| Assertion | Required observation |
|---|---|
| A-SC070-001 | Random upsert/removal sequences cover all ten collection roles; each incremental root and reachable stored object equals a full build with the same IDs. |
| A-SC070-002 | Earlier roots remain readable and unchanged after later edits, including removal of every row. |
| A-SC070-003 | Unchanged effective documents emit no object or release delta and do not switch the head. |
| A-SC070-004 | Full generation verification accepts each incremental generation and its corresponding rebuild. |
| A-SC071-001 | Independent boundary vectors determine cuts from role, level, absolute keys and canonical row bytes. |
| A-SC071-002 | Chunks, embedded roots, depth, ranges, counts and aggregates obey their role, level and short-tail rules. |
| A-SC071-003 | Over 1,000 deterministic random single-row edits of at least 10,000 rows, replacements average at most three chunks per level. |
| A-SC071-004 | Separate edit windows preserve intervening subtrees without reading or rewriting their payloads. |
| A-SC071-005 | Root growth, collapse and descriptor-only diff preserve the exact live collection and omit equal subtrees. |
| A-SC072-001 | The measured corpus is the complete 65,536-page R65k profile with the declared seed, fields and reproducible digest. |
| A-SC072-002 | Initial build, all eight mutation batches and all seven queries have complete measured commands, resources and required request traces. |
| A-SC072-003 | Stored manifest size, cold exact-term and data requests, and one-page edit objects/bytes meet the ratified budgets. |
| A-SC072-004 | No-op adds zero public objects or bytes and retains the exact head bytes. |
| A-SC072-005 | Slices, missing measurements, mismatched corpus/binary identities and unratified budgets cannot produce acceptance. |
