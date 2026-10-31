# TSURI-007 incremental builds, private state and publication

Current paths: legacy snapshot preparation and opt-in immutable record preparation coexist. TSURI-007.22 onward defines the record pipeline; automatic v5 generation/publication is integrated through .35. Earlier experimental limitations are checkpoint history and are superseded by later clauses where explicitly stated. See [record-store operations](../RECORD-STORE.md) for supported commands, recovery and remaining gaps.


This document refines [SPEC.md §3, §4 and §8](../SPEC.md) for packages `state`, `build` and `publish`. It covers explicit upserts and removals with persisted document IDs and lexical partitions, the private state store, the publication plan, conditional head-last publication with a durable journal, receipts and promotion. Directory scanning, the CLI, metadata, filters, sorts, large-term document-range splits and garbage collection are specified separately; filters and sorts in [TSURI-009](TSURI-009-query.md), deletion and garbage collection in [TSURI-008](TSURI-008-deletion.md).

## Candidate searchable-field state

The optional private `field_trees` checkpoint has layout `tsuri-field-trees-v1`, a sorted unique explicit `metadata` selection, per-profile `roots` and an exact `objects` size map. It is a candidate checkpoint, not part of the current v4 manifest or its public inventory. It does not enable publication of v5 or alter the no-op behaviour of ordinary v4 builds.

`build.PrepareFieldTrees` derives this checkpoint and its complete object bytes from live private documents, preserving the supplied state. `build.CheckFieldTrees` reconstructs every field from those documents and compares all roots and exact object sizes. Missing/extra objects, false lengths, mismatched roots or a changed selection fail with zero output. The checkpoint persists through private state marshal/clone. Unrecognised layout identifiers, invalid selections, malformed descriptors or unsized roots are rejected by structural state validation; reconstruction is still required to establish corpus agreement. This work is corpus-wide, not delta-bounded. `build.WithSearchableFields(names)` explicitly requests candidate v5 emission. The checkpoint's `published` flag distinguishes public field state from a private v4 checkpoint; later builds preserve a public selection unless explicitly replaced. An unchanged v4 batch migrates once when explicitly requested; unchanged public field batches remain no-ops. V5's public inventory contains all field dependencies and lazy columns, not obsolete language-level postings. Validation reconstructs the field closure instead of trusting the checkpoint. This candidate API does not enable the body-only reader or declare field-aware search complete. `CheckPlan` can verify candidate field dependencies and dry-run publication can validate a plan; v5 publication now uses field-aware closure verification as specified in the later verification/publication clauses. The earlier admission restriction is superseded.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-007.1 | `state.State` (schema `tsuri-state-v1`) holds the lineage, revision, analyser version, partition options, the ID registry (every source key ever seen and the next ID), every live document's source key, URL, title, search fingerprint, extraction and analysis, the lower bounds of each profile's postings ranges, the current leaf entries, the object inventory of the current generation, and the published manifest and head. Reverse term memberships are derived from the stored analyses when state is loaded. | Tsuri |
| TSURI-007.2 | `state.DirStore` keeps `published.json.gz`, `candidate.json.gz` and `journal.json` in a private directory. Each file is written to a temporary file, synced and renamed, and the directory is synced after every rename or removal; missing directories are created one level at a time, syncing each parent. Stored state is read up to 256 MiB compressed and 1 GiB decoded, and a journal up to 64 KiB; larger files are `corrupt_state`. Publish (except a dry run), Recover, Rollback, Commit and `CheckNotBlocked` hold the store's exclusive lock, shared within the process and taken with `flock` on the store directory on Unix, so publications on one store are serialised. A missing published file means a new, empty lineage. A published file that cannot be read, has another schema or another analyser fails; Tsuri never builds from partial state. The store must not be inside the public output directory after symbolic links are resolved; Publish fails closed with `invalid_plan` when it is, or when either path cannot be resolved. Loading validates the state's structure: options within limits (leaf bytes 1 to 16 MiB, 1 to 65,536 documents per leaf, fanout 2 to 4,096), bounds starting with the empty key and strictly ascending, postings only at bounds, a consistent, injective ID registry with unique live URLs, at least one live document in a published revision, and a manifest and head exactly when the revision is not 0. The journal is decoded strictly and must name a known phase, lineage, revision, candidate manifest and head tag, with a parent exactly when the revision is not 1. | Tsuri, deviation: file store instead of the proposed SQLite |
| TSURI-007.3 | A change set is an ordered list of upserts (source key, URL, title, extraction) and removals (source key). When a key appears several times, the last change wins. Source keys and URLs are non-empty; live URLs stay unique. | Tsuri |
| TSURI-007.4 | A search fingerprint is the SHA-256 of the canonical JSON of the analyser version, URL, title and extraction. An upsert whose fingerprint equals the live document's is skipped without analysis. | Tsuri |
| TSURI-007.5 | A new source key receives the next ID; new keys in one change set are allocated in ascending byte order of key. A key keeps its ID across edits, removal and re-insertion. IDs are never reused for another key; allocation fails before overflow. | Tsuri |
| TSURI-007.6 | Each profile's postings key space is cut by persisted lower bounds, the first being the empty string. A key belongs to the range with the greatest lower bound not above it. Bounds change only when a leaf splits. | Tsuri |
| TSURI-007.7 | A range is dirty when it contains a key of any changed document's old or new analysis. A dirty range is rebuilt from all live documents of its profile that have a key in it. An encoded leaf whose payload exceeds `LeafBytes` and has more than one term splits at the term where the cumulative payload first passes half, adding a lower bound; parts are rebuilt recursively. A range with no live keys has no leaf and no directory entry. A single term larger than `LeafBytes` forms one leaf (document-range splitting is pending). | Tsuri |
| TSURI-007.7a | Each profile's filter key space (`field U+0000 value`) has its own persisted bounds and is rebuilt like postings: a range is dirty when it contains a filter key of any changed document's old or new fields, is rebuilt from all live documents of the profile with a key in it, and is split when its leaf exceeds `LeafBytes`. A profile with no filter memberships has no filter tree. The manifest's sort types are recomputed from live documents; an upsert whose sort type differs from that of another live document fails with `sort_type_conflict` (TSURI-009.17). | Tsuri |
| TSURI-007.8 | Document values are cut into fixed ID buckets of `DocsPerLeaf` IDs. A bucket is dirty when a document in it changed. An empty bucket has no leaf. Each live document has one fragment. | Tsuri |
| TSURI-007.9 | Directories are rebuilt from the current leaf entries as in TSURI-006.5. Unchanged branches encode to the same bytes and are reused by digest. Statistics are recomputed from live documents. | Tsuri |
| TSURI-007.10 | `build.Prepare` performs no remote I/O and does not change published state. When nothing changed it returns an unchanged plan with no objects, no head and no candidate. Otherwise it increments the revision and returns a plan: the parent head, the candidate manifest and head, upload entries for objects not in the parent inventory, obsolete paths, work counters and the candidate state. Staged bytes are written to an `ObjectSink`. | Tsuri |
| TSURI-007.11 | Work counters report documents analysed, live records read to rebuild dirty leaves, leaves and directories encoded, objects staged and bytes staged. | Tsuri |
| TSURI-007.12 | Obsolete paths appear only in the plan's private cleanup list. No empty leaf, tombstone or removal list is staged or referenced. | Tsuri |
| TSURI-007.13 | `publish.CheckPlan` validates upload digests and sizes, paths under `objects/`, `fragments/` or `manifests/`, the candidate manifest and head, and that every object reachable from the candidate manifest is either uploaded or in the parent inventory. | Tsuri |
| TSURI-007.14 | `publish.Publish` journals `prepared`, uploads and reads back each new object and the manifest, verifies the whole closure at the host (`objects-verified`), then switches the head conditionally on the parent's ETag. An upload or verification failure stops before the head switch; the same plan may be retried. Before calling the switch it durably journals `head-swap-pending`, which blocks new publication until the outcome is known. Publish checks that the plan follows the published state (same lineage, revision one more, or revision 1 for a first publication) and that its manifest and candidate state name the same lineage and revision; the candidate's inventory must equal the uploaded and reused paths, and each manifest language's document and word counts must equal the candidate's. `build.Check` binds the candidate to the public generation: each document's fingerprint and fragment are recomputed from its record, each document-values leaf is re-encoded from its documents, and the directory roots rebuilt from the candidate's leaf entries must equal the manifest's documents root and each language's postings root, with the same profiles. Inventory sizes must equal the uploaded sizes or the parent's. Every document that differs from the published one is re-analysed and must equal its stored analysis. `build.CheckPostings` requires a postings leaf for exactly the ranges holding live keys and re-encodes every uploaded leaf from the candidate's analyses; reused leaves are the verified parent's. Filter leaves are checked the same way against the documents' fields, and the filter roots and sort types against the manifest. The ID registry only grows: every published source key keeps its ID, the allocation cursor never moves back, and the partition options are unchanged. | Tsuri |
| TSURI-007.15 | When the head switch returns an uncertain result, the publisher reads the head back: the candidate means success; the parent means the guarded write is retried (at most three times); anything else stops with `conflict` and is never overwritten. A precondition failure is `conflict`. When the read-back fails, the journal stays `head-swap-pending`. A host's head switch must be linearisable: once it has returned and a later read shows the parent, the switch never takes effect. `LocalHost` serialises switches through a lock shared by every handle on the same resolved directory in the process and an exclusive advisory lock on the directory (Unix). | Tsuri |
| TSURI-007.16 | After the switch the journal records `head-visible-unverified`. Publication verifies the journal's candidate manifest through the native search engine and runs the caller's smoke check against that same manifest. It confirms the candidate head tag before these checks and again after them, before recording verified state. A foreign head records a blocking `conflict`; an independent writer can still change the head after the final confirmation. On other verification failures, the journal remains `head-visible-unverified` with the candidate and parent, and every later `Publish` or `Prepare` from that store fails with `blocked`. | Tsuri |
| TSURI-007.17 | `publish.Recover` re-reads the head. When it shows the journal's candidate, recovery verifies and smoke-checks it and returns a verified receipt. `publish.Rollback` conditionally restores the parent head only while the head is still the candidate; it does not restore site pages. When the head still shows the parent, Recover and Rollback clear the journal. Recover and Rollback refuse a private store inside the public output, as Publish does. Recover requires the stored candidate's manifest, lineage, revision and head tag to equal the journal's. Rolling back a first publication removes the head conditionally (`SwapHead` with no body). | Tsuri |
| TSURI-007.18 | A receipt names the lineage, revision, parent and candidate manifest digests, and whether it is verified or a dry run. `state.DirStore.Commit` promotes the candidate only for a verified, non-dry-run receipt matching the stored candidate, a verified journal for the same publication and the current published parent; the candidate must be the next revision of the published lineage. It renames the candidate to published and then clears the journal. A crash between the two leaves a verified journal whose candidate is already published; `Settle`, run by Commit, Publish, Recover, Rollback and `CheckNotBlocked`, finishes that promotion, so a retried Commit succeeds, Recover returns a verified receipt, and Rollback reports `nothing_to_recover`. A verified journal without a candidate for any other generation is `corrupt_state`. | Tsuri |
| TSURI-007.19 | A dry run performs `CheckPlan` and reports the phases without writing to the host, journal or state, and returns a dry-run receipt. | Tsuri |
| TSURI-007.20 | Public hosts receive only head, manifests, objects and fragments. Content types: `application/json` with `Cache-Control: no-cache, must-revalidate` for the head, `application/json` immutable for manifests, `application/octet-stream` immutable for objects. The local host stores bytes with no `Content-Encoding`. | Tsuri |
| TSURI-007.21 | Applying a change sequence to a lineage, and preparing the final live records from an empty state of another lineage, give generations that agree for every query: result URLs and order, positions, phrase matches, excerpts, facet and filter-value counts, and per-profile document and word counts. Scores agree within a relative difference of 1e-9. Document IDs, and therefore object bytes, may differ, because the incremental registry keeps the IDs of removed keys. | SPEC §3, §8 |

## Deviation from SPEC.md

[SPEC.md](../SPEC.md) proposes SQLite through `modernc.org/sqlite` for local state. This slice stores each state as gzip-compressed JSON (`tsuri-state-v1`) instead, to avoid the dependency while the schema settles. The `DirStore` contract (atomic files, fail-closed loading, receipts, journal) is the same, so a SQLite store can replace it behind the same API.

## Private hot-postings validation

`A-SC026-023` declares private posting layout `tsuri-hot-postings-v1` in persisted partition options before permitting kind-9 entries. An undeclared wrapper, unsupported kind, empty or multi-key wrapper range, false lexical bounds, or missing root inventory entry fails state/build validation. Private hot entries are reconstructed from every live analysed occurrence and checked against the shared assembler's root and complete sized closure, including when a caller classifies the root as reused. Changed positions, surfaces, weights, word counts and document membership cannot be hidden by reuse. This private validation precedes public plan validation. New v3 generations declare this layout; public schema and private layout must agree in both directions.

`A-SC007-007` requires publication to verify all posting/filter ranges against candidate analyses; parent byte presence alone cannot exempt a range. Every reached uploaded or reused descriptor must occur with its exact size in the candidate inventory. Reused directory descendants additionally remain covered by reconstructed private trees. These checks protect later inventory-based retained-generation GC; they do not authorise deletion. This safety baseline re-encodes all posting/filter ranges during publication, so validation CPU is corpus-wide, not delta-bounded. A later optimisation may skip ranges only after comparing their candidate inputs against verified parent state; reused byte presence is insufficient. Historical state decoders reject the added option through unknown-field validation. Partition options are pinned to the declared private tree: changing an option that changes encoded partition identity requires reconstructing the complete wrapper closure, never merely relabelling an existing root.

`A-SC026-024` requires a separately callable complete private inventory check. Independently reconstructed columns, lexical/filter roots, every analysed posting or wrapper dependency, each fragment, client assets and the immutable manifest must equal the state's sized inventory exactly. Missing entries, wrong sizes and unreachable extra entries fail. Validation returns no successful inventory on failure and never mutates state. A private hot candidate is eligible only after obsolete ordinary posting paths have been replaced, not retained alongside the new closure. Public plan validation uses this complete check before trusting retained-generation inventories.

## Failure codes

| Code | Meaning |
|---|---|
| `blocked` | The journal holds a pending head switch, a visible unverified or verified candidate, or an unresolved conflict |
| `conflict` | The head is neither parent nor candidate, or the conditional switch failed |
| `upload` | An object or manifest upload or read-back failed |
| `invalid_plan` | `CheckPlan` failed |
| `invalid_receipt` | A receipt is dry-run, unverified or does not match the candidate and parent |
| `corrupt_state` | Published or candidate state cannot be read |
| `verification` | The visible head's closure or the smoke check failed after the switch |
| `invalid_state` | `build.Prepare` was given a state that fails validation |
| `revision_exhausted` | The lineage is at revision 2^64 − 1; start a new lineage |
| `empty_generation` | The change set removes every live document. Legacy `State`-based preparation rejects this case. Record-store field-v5 generations support an empty language registry; do not delete stored output to work around this legacy error |
| `nothing_to_recover` | `Recover` or `Rollback` found no journal, lost candidate state, or a head still at the parent |

## Incremental field preparation

A published field checkpoint records exact sized object inventories per profile. With unchanged field selection and partition options, changed records rebuild only their old/new language profiles; untouched profile roots and objects are reused without field analysis or emission. Selection changes, missing profile inventories or initial migration use full derivation. Counters separately report field documents analysed and profiles rebuilt. Global state checks, column derivation and reconstructed publication validation still scan the corpus; profile-bounded field preparation is not a bound on total update CPU. Language moves/removals prune obsolete profiles and dependencies without mutating the parent checkpoint.

Changed-document field analysis checkpoints record each live document's source fingerprint and independently analysed fields. With unchanged selection and valid checkpoint inventories, a one-document edit analyses only that document, even within a shared language profile. Removed records are pruned; moves reanalyse the moved document. Initial migration, missing analysis inventories and changed selection use full analysis, including no-op input updates. Partition-option changes may rebuild trees without reanalysing unchanged documents. Reconstructed validation derives all fields independently and rejects altered cached analyses. `field_documents_analysed` counts preparation analysis; `field_validation_documents_analysed` separately counts the parent analyses reconstructed before trusting cached data. Publication validation remains independently corpus-wide. Field postings construction still scans the changed profile's records; these counters do not imply bounded total CPU.

Field emission routing compares cached live field membership and analyses within dirty profiles. A title-only edit rebuilds the title tree and reuses byte-identical body/metadata roots and their complete sized closures, without encoding those field trees. `field_trees_rebuilt` counts emitted field trees, separately from analysed documents and rebuilt profiles. Changed options or missing field inventories force complete tree emission. This field-level routing does not itself bound partition emission within a changed field; statistics bucket routing is described below.

Field-length statistics use fixed document-ID buckets. With unchanged partition options and complete prior bucket entries, a changed field encodes only buckets whose IDs or word counts differ, reusing the other exact sized leaves and rebuilding the numeric directory. `field_stats_buckets_encoded` counts actual emitted statistics leaves. Full derivation independently reconstructs all buckets and checks checkpoint equality. This does not bound postings emission or global validation.

Hot posting assembly supports a private block checkpoint containing canonical block records and sized entries, bound to analyser, profile, retrieval key and partition options. Identical blocks reuse their descriptors without encoding; affected blocks are encoded, removed blocks pruned and exact DF plus numeric directories reconstructed. `BlocksEncoded` reports actual block emission, not upload deduplication. Partition derivation still examines the term's documents. Public field preparation persists these canonical blocks privately per profile/field/key and independently reconstructs them before reuse. `field_posting_blocks_encoded` counts changed-field hot blocks actually encoded. Missing block inventories trigger full tree emission without reanalysing unchanged text. Removed terms and profiles prune their checkpoints. Ordinary lexical leaves use deterministic full packing, but matching prior ranges and canonical records reuse exact descriptors without encoding. Private lexical checkpoints store bounds, descriptors and owned encoded bytes; validation decodes and compares them before reuse and full source reconstruction checks their exact inventory. `field_lexical_leaves_encoded` counts actual leaf encoding. Term insertion/removal or hot/cold transitions may change adjacent packing; unchanged ranges remain reusable. This reduces emission, not term scans or total CPU.

Private state cloning copies mutable maps, slices and pointed records directly, without serialising or compressing a snapshot. Clones preserve values and own every mutable nested document, extraction field, field analysis, posting block and encoded byte slice. Snapshot marshal/unmarshal remains the persistence and validation boundary; cloning does not replace it. A 1k-field-state clone allocates at most 8 MiB in the focused cost regression, independently of total preparation costs.

Private snapshot writes stream JSON directly into gzip with the existing v1 JSON semantics and no additional trailing item. They do not retain a whole uncompressed JSON byte buffer. Existing snapshots remain readable, failed encoding returns no snapshot, and deterministic decompressed bytes match the previous encoder. The representative 1k-page/300-word snapshot allocation regression permits at most 256 MiB; this is a focused engineering bound, not an agreed browser budget.

Postings construction stores contiguous occurrence rows per retrieval key rather than per-document occurrence maps. Sort by document, weight, flags, surface and position, then merge only fully identical occurrences. Surface ordering, document and position deltas, distinct DF and owned output remain unchanged. The 10k-occurrence focused regression permits at most 4 MiB of postings allocation; this is not a browser acceptance budget.

Posting output reserves exactly the number of distinct document IDs for each term's document array after occurrence sorting and deduplication. This avoids geometric document-array growth without reserving one document slot per occurrence. Canonical bytes and owned output remain unchanged.

For unchanged fields with a validated complete object inventory, preparation reuses the field before constructing its postings. `field_postings_constructed` counts preparation fields passed to postings construction, separately from full reconstructed validation. A title-only update in a body/title profile constructs only title postings. Full reconstruction and missing-inventory/option migration still construct all required fields; invalid checkpoints cannot bypass validation.

Field reuse compares membership by document ID and exact field analysis without materialising temporary membership maps. Added and removed members, changed profiles, lengths or occurrences prevent reuse; fingerprints of other fields do not. A focused 1k-document comparison has a zero-allocation regression bound. Full reconstructed validation remains separate.

Private state cloning bulk-copies slices of scalar-only analysis terms, extraction tokens and extraction anchors into owned buffers. Strings remain immutable values; nested mutable records still require recursive copies. A focused 300-term/token/anchor clone uses at most 100 allocations, preserves nil versus empty slices and does not alias input storage.

## Acceptance

| Scenario | Check |
|---|---|
| SC-007 | With one term per leaf, editing document `a` from `obsolete` to `replacement` removes and adds it in search, keeps IDs, keeps an unrelated leaf's object key without uploading it, and analyses one document. |
| SC-008 | Preparing identical records plans no object or head write, leaves the manifest and published state unchanged, and the hosting application's own revision can be recorded separately. |
| SC-012 | A failed object upload leaves the parent head readable and the candidate unpromoted; retrying the same plan verifies dependencies and then the manifest before the conditional head switch. |
| SC-013 | After an uncertain head write: candidate visible → continue; parent → retried; another generation → `conflict` without overwrite; dry-run or unverified receipts cannot promote. |
| SC-018 | A failed smoke check after the head switch leaves a durable `head-visible-unverified` journal, blocks later publication, keeps candidate state, and verification-only recovery promotes; rollback is conditional. |
| SC-011 | A sequence of insertion, replacement, removal, a language change and new metadata, filters and sorts, applied incrementally, agrees with the final records prepared from empty state for every query in `testdata/fixtures/differential/queries.json`: URLs, order, positions, excerpts and facet counts are equal, scores within 1e-9, and statistics describe only the final live documents, although the registries differ. |

## TSURI-007.22 Private immutable record-tree foundation (SC-040)

The replacement private store uses content-addressed immutable records and a
canonical ordered tree. Applying changed keys reads and rebuilds their ancestor
paths, not every record; deletions remove records without reusing document IDs.
An unchanged value retains the root and writes no objects. Returned values are
owned. Parent roots remain readable after updates. Each loaded node is bounded
and digest-verified; malformed roots, records and cancelled operations fail.
A locked compare-and-swap installs a small durable root pointer only after all
new reachable objects are durable. Stale parents cannot replace the pointer.
An explicit full audit checks the complete ordering, priorities and closure.
The foundation initially uses this full audit for root admission; this is not
routine delta validation or end-to-end incremental acceptance. Integration must
replace admission with verified-parent delta closure checks, persist reverse
memberships and eliminate whole-state snapshot reads/writes. Existing gzip
state and published prototype files are unchanged by the foundation.

## TSURI-007.23 Verified-parent private delta admission (SC-041)

An opaque process-local verified-root handle is created by a full audit or by
successful admission of a delta from such a handle. It is bound to its resolved
store directory and cannot be constructed from a caller-supplied digest.
Preparing a delta retains expected bytes for the touched parent nodes and new
reachable nodes. Admission rechecks those nodes from disk, checks the durable
parent pointer under the store lock, then installs the root last. Edit, delete,
insert and no-op admission work is path-local. Cancellation, stale heads, a
foreign store, invalid handles and corruption of checked nodes fail closed.
Arbitrary roots still require full audit. Reopening a process requires a full
audit before the first delta; durable trust receipts are not implemented yet.
The guarantee assumes store-owned immutable objects are not externally changed
after verification. Untouched latent disk corruption is detected on lookup or
explicit full audit, not by scanning unrelated objects on each delta. No claim
is made that path-local checks detect arbitrary post-audit disk mutation.

## TSURI-007.24 Persistent document routing (SC-042)

Private document transactions store a source-to-ID record retained after removal,
a live document payload and its canonical profile/field/term reverse routes.
IDs are monotonic and never reused. Each membership is an individual route/ID
key, not a corpus-sized array. A changed document reads its own prior routes,
removes obsolete memberships, inserts new memberships and reports the old/new
route union for downstream partition work. Unchanged payload/routes retain the
root; removal preserves the historical ID; reinsertion restores that ID.
Profile moves remove old and add new memberships atomically with the document.
Route lookup traverses only the ordered key prefix and its ancestor paths,
returning sorted IDs. Empty term routes represent field membership (including
empty fields). Payloads and routing are supplied by the preparation adapter;
this storage layer does not analyse HTML or certify caller-supplied analysis.
No whole-corpus document enumeration is used by routine transactions. Arbitrary
caller-selected IDs are not accepted. Migration of legacy IDs and build/publish
integration remain separate requirements.

## TSURI-007.25 Analysed-document record adapter (SC-043)

The opt-in preparation adapter accepts explicit extracted upserts/removals and
an immutable metadata selection. It persists extraction, fingerprint and analysed
fields as document payloads. Matching fingerprints skip field analysis. Body,
title and selected metadata routes are derived from actual analysed term keys;
field membership includes empty fields. The store retains a live ID-to-source
lookup so affected-route member IDs resolve without a source-key scan. The
adapter loads only those member payloads and returns their stable-ID field
analyses for affected posting construction. Metadata selection/analyser identity
are explicit; incompatible cached analysis fails closed rather than silently
reusing it. This API does not yet replace legacy Prepare or publish public files.
Changing selection across a corpus requires an explicit migration, not a normal
single-document update.

## TSURI-007.26 Routed term-tree preparation (SC-044)

The opt-in analysed-record path rebuilds only nonempty old/new affected term
routes. It resolves those term members, selects their matching analysed field,
and uses the existing postings wrapper/document-block assembler. Private term
checkpoints persist canonical blocks and exact roots; unchanged blocks retain
their addresses. Removed last occurrences delete the term checkpoint. New
immutable public objects are returned for staging, not published. Checkpoints
and analysed records share one candidate root, admitted against the original
verified parent. Partition options are corpus-bound and incompatible options
require migration. This intermediate implementation reads every member of an
affected term; common-term CPU and checkpoint size are not bucket-local yet.
Field totals, lexical directories, manifests, fragments and publication remain
outside this API. Exact-key wrappers are supported public objects, but no new
complete public generation is claimed by this term-only preparation path.

## TSURI-007.27 Bucket-local analysed postings (SC-045)

Document routing reports sorted changed IDs for each affected old/new route.
Inclusive member-ID lookup traverses only that interval and ancestor paths.
The opt-in bucket preparer rebuilds only fixed numeric ID buckets containing
changed IDs, using existing canonical posting partitioning. Bucket checkpoints
are independent private records; removal of the last bucket occurrence removes
its checkpoint. Returned public leaf bytes equal full partitioning of that
bucket and unaffected bucket records remain untouched. Reads scale with changed
buckets and their members, not a common term's complete membership. Wrapper,
directory path updates and total DF are not yet assembled by this bucket API;
complete public generations still require that integration.

## TSURI-007.28 Fixed-radix public posting directory deltas (SC-046)

The opt-in bucket path uses a fixed-depth numeric radix directory over absolute
block lower bounds. Updating block entries reads only changed ancestor paths;
unaffected children retain descriptors. Fanout determines numeric grouping and
the root spans all uint32 IDs. Empty groups are removed; unary groups remain
explicit for stable depth. This is a valid existing public directory encoding,
not byte-identical to the legacy unary-promoting assembler. Exact term DF is
updated from prior DF plus changed-bucket old/new counts. The new wrapper and
its directory objects are staged with bucket leaves, while private root records
are committed together. Parent directories are fetched from a supplied object
source and digest/format/bounds-checked. No head or manifest is published here.

## TSURI-007.29 Field total and query-stat deltas (SC-047)

The opt-in wrapper preparation path computes field document/word totals from
changed documents' old/new analysed field lengths. Empty fields count as live
field documents with zero words. Query-stat leaves are rebuilt only for affected
field/ID buckets and use existing QueryStats encoding; their fixed-radix directory
paths reuse unrelated objects. A profile move subtracts old-profile counts and
adds new-profile counts. Empty fields/profiles remove their private root records.
Stats descriptors, counts and posting wrappers share one prepared private root.
This remains partial public preparation; lexical directories, fragments, complete
manifest/inventory and publication are not yet assembled.

## TSURI-007.30 Incremental lexical wrapper directories (SC-048)

The opt-in record path adds public lexical directories over exact-key wrappers.
A byte-prefix trie uses existing Directory entries with actual subtree low/high
keys; terminal entries point at PostingsRoot records. Insert/update/remove visits
only the changed-key ancestor paths; unrelated descriptors remain unchanged.
Prefix terms coexist with longer keys. UTF-8 retrieval keys are routed by their
bytes, with a 15-byte key limit in this experimental layout (longer keys fail
explicitly). Empty branches disappear and the root is always a directory.
Field lexical roots are persisted with the candidate field statistics/postings
state. This layout is not the legacy packed lexical directory layout; it uses
existing public types but requires reader parity checks before integration.
Fragments, filters/sorts, generation manifests and publication remain separate.

This byte-per-level experiment is not sufficient for general corpus acceptance:
the current lexical prefix reader permits 16 directory levels. The explicit
15-byte limit prevents emitting an unreadable tree, but path compression or
bounded lexical partitioning is required before replacing the normal build.

## TSURI-007.31 Compressed lexical paths (SC-049)

Lexical delta nodes infer their shared byte prefix from actual low/high keys and
branch only at distinguishing bytes. A singleton key requires one directory,
not one level per byte. Insertions split shared prefixes; removals collapse unary
directory branches. Parent descriptors are unchanged outside affected paths.
Keys up to 512 bytes are accepted; trees exceeding the existing 16-level prefix
reader limit fail explicitly rather than increasing the reader limit. This
removes the artificial 15-byte key limit, not all pathological branching-depth
limits. Native search-engine exact/prefix parity is required before integration.

## TSURI-007.32 Incremental result columns and fragments (SC-050)

The opt-in record path rebuilds profile QueryValues and FragmentRefs only for
changed document ID buckets. It derives URLs/body lengths and display fragments
from persisted analysed payloads, reuses byte-identical fragment addresses and
updates fixed-radix column directory paths. Removals and profile moves remove
obsolete references; field title/metadata display remains derived by the existing
reader from fragment metadata. Column roots and document/posting/stat records
share the private candidate. This API explicitly rejects filter/sort data until
those column adapters are implemented, rather than silently dropping features.
Complete generation manifests and transactional publication remain pending.

## TSURI-007.33 Sparse incremental sort columns (SC-051)

The opt-in sort adapter derives old/new sort-field membership from changed
payloads, keeps corpus-wide per-field numeric/text member counts, rejects live
mixed types and rebuilds only affected profile/field ID buckets. Values remain
sparse; documents without a sort value are absent from the leaf. Bucket roots
and registry/count records share the prepared private root. Empty columns and
last sort memberships are removed. Filters remain explicitly unsupported in
this path; complete manifests/publication and sort declaration assembly remain
pending. Result-columns-only preparation does not claim to include sort roots.

## TSURI-007.34 Incremental filter membership and lookup (SC-052)

The opt-in filter adapter persists individual profile/field/value/ID memberships,
updates them from changed old/new payloads and rebuilds only affected filter
values. A compressed lexical directory routes FilterKey entries to existing
FilterLeaf records. Filters and sparse sorts share the same private candidate.
This intermediate adapter scans all IDs of an affected filter value; oversized
values fail codec/private size limits explicitly. Bucket-local filter splitting
is not yet implemented and no end-to-end bounded-CPU claim is made. Native
filter-only and sorted search parity, removals and profile moves are required.

## TSURI-007.35 Record generation assembly and publication (SC-053)

The opt-in record pipeline assembles v5 manifests from persisted live field,
result, filter and sort roots, retains lineage and increments revision only on
search changes. It stages immutable files and verifies the manifest closure
before head-last conditional publication. A durable private journal records
parent/candidate roots and heads before public writes. Verification failure or
uncertain head visibility leaves the journal blocking new work; explicit recovery
reconciles the public head and promotes the candidate or clears an unpublished
candidate. Published private roots remain consistent after restart/recovery.
Empty generations and legacy-root migration are explicitly rejected in this first
integration. Assembly enumerates compact root records and full closure verification
remains corpus-wide: this delivers safe publication, not final bounded delta
validation acceptance. Existing legacy CLI/publication APIs are unchanged.

Publication now preflights the opaque delta's bound parent and touched private
closure before public staging/head changes. No-op publication also rejects a
stale private parent. Recovery requires the journal head to match the candidate's
persisted generation record. These checks do not grant a transaction-wide lock
over arbitrary direct RecordStore writers; concurrent private changes fail final
admission and leave explicit publication recovery required.

## TSURI-007.36 Manifest registry deltas (SC-054)

Record generation assembly inherits the compact profile/field/sort registry from
the previous manifest and refreshes fields named by changed old/new routes.
Sort declaration names come from the changed documents' old/new sort payloads.
It does not enumerate private field-stat buckets or sort-count key ranges.
Untouched field roots remain byte-identical. Removed fields/profiles and last
sort declarations disappear. Serialising the compact manifest and refreshing
profile column roots remain proportional to registry size, not document count;
full startup/public verification scans are unchanged.

## Record publication audit controls (SC-056)

Publication and recovery bind the persisted manifest and head to the public
manifest digest/size. Generation preparation validates the prior binding before
reuse, rejects incompatible schemas, and fails on revision exhaustion rather
than wrapping. No-op receipts require a store-bound, current delta and a valid
persisted generation; matching absent public/private heads is insufficient.
Staging permits only hash-matching object/fragment paths and the candidate
manifest. Arbitrary paths and mismatched content fail before journal or writes.
These controls do not replace full semantic closure verification.

## Record browser bundles (SC-059)

`PrepareRecordGeneration` can accept `WithClient` assets and bind their sorted
references into the v5 manifest and the entry reference into the head. Bundles
use the normal content-addressed client paths and pre-write digest validation.
A published bundle is retained when later calls omit assets. An explicit bundle
change creates a generation even when documents are unchanged. `record-update`
includes the embedded client so the normal preview bootstrap can read its output.
The interactive EN/PT fixture must use this bootstrap without a patched head.
