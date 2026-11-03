# TSURI-007 private state, updates and publication

This document refines [SPEC.md §3, §4 and §8](../SPEC.md). It covers the private store, change sets, ID allocation, the update algorithm, and the publication protocol with its journal, recovery and commit. Layout is in [TSURI-006](TSURI-006-index.md); deletion, retention and GC are in [TSURI-008](TSURI-008-deletion.md).

Packages: `state` (store), `build` (prepare), `publish` (plan check and protocol).

## Private store

A store is one directory, outside the public output after symbolic links are resolved:

| Path | Content |
|---|---|
| `root.json` | Published state pointer, schema `tsuri-state-2` |
| `candidate.json` | Prepared, unpublished state pointer, same schema |
| `plan.json` | Optional short-lived `tsuri-plan-2` preparation handoff |
| `journal.json` | Publication journal |
| `gc.json` | Private GC intent and completion identity (TSURI-008) |
| `objects/<hex>.cbor.gz` | Content-addressed public and private objects of every retained generation and candidate |

A state pointer is compact JSON with these fields:

- `schema`: `tsuri-state-2`
- `lineage` and `revision`
- `analyser`
- `config`: format minor, selected metadata fields
- `docs`, `keys`, `urls` and `intervals` embedded private roots. `keys` maps source key to document ID; `urls` maps live URL to its owner ID. Both lookup roots use the keys role and key-row encoding.
- `ids`: `{"next", "quarantine":[[id, source_key, released_revision]…]}`; `next` is an unsigned integer in `[0, 2³²]`, with `2³²` meaning that sequential IDs are exhausted. Quarantine rows are sorted by ID and remain in the registry until restored or reallocated, including after retention makes them free.
- `retained`: `[[revision, manifest descriptor, docs root, keys root, urls root, published_at, superseded_at]…]`, sorted by revision. The final timestamp is empty for the current generation; times are RFC 3339 UTC.
- `manifest` and `head_tag` of the generation it describes

An identical existing object is not rewritten, but its containing directory is synced before the object is trusted, including after an interrupted installation.

Immutable private document, key and interval records hold no extraction text. A preparation handoff can contain changed inputs; it is consumed after verified publication. `head_tag` is the lowercase SHA-256 of the canonical head JSON bytes, not a host's opaque ETag. It is known when preparing a candidate and does not change during publication.

### Durable identities and verification

The journal schema is `tsuri-journal-2`. It records the analyser, phase, lineage, candidate revision and manifest descriptor, candidate head tag, parent revision/manifest/head tag, the SHA-256 of the exact published pointer bytes (empty for a first publication), and the host's parent ETag for conditional writes. Phases are `prepared`, `objects-verified`, `head-swap-pending`, `head-visible-unverified`, `verified` and `conflict`. A candidate content digest binds the canonical pointer with an empty retained list, so finalising retention cannot change that identity. Its full candidate pointer digest is binding only in `verified`. All phases require the content digest and the lineage, revision, manifest and head tag to match.

A receipt contains lineage, revision, parent and candidate manifest digests, candidate head tag, `verified`, `dry_run` and `verified_at` (RFC 3339 UTC). A verified non-dry-run receipt must match the candidate, journal and published parent. Receipt identity is evidence supplied by the publication controller, not an authentication mechanism.

`state.RecordVerified` finalises the candidate's retained list from the published parent's list and the receipt: it dates the parent's end and appends the candidate's manifest and docs/keys/urls roots. It durably replaces `candidate.json`, then records a `verified` journal bound to those exact candidate bytes and the receipt. An interruption before that journal update leaves the previous recoverable phase; recovery may verify again and repeat finalisation from the published parent. `state.Commit` requires that verified journal and exact receipt, renames candidate to root, syncs the directory, then removes and syncs the journal. `Settle` clears a verified journal only when the root already equals its bound candidate pointer digest and identity. A mismatch is `corrupt_state`, never an implicit promotion.

A missing pointer returns an absent value; it does not create a file. Candidate roots must match the docs/keys/keys/intervals roles and the embedded root limit. Docs, source-key and URL-owner root counts must agree; that live count plus the number of quarantine rows must equal `ids.next`, since every issued ID is either live or quarantined. Current docs root ranges must stay below `ids.next`. Retained roots have their respective docs/keys/keys roles, equal live counts and strictly increasing revisions. The current retained entry binds all three private roots exactly. Only the final retained generation may have an empty end timestamp. A published pointer must retain its current generation with that empty timestamp. Retained end timestamps cannot precede publication, and a later retained generation cannot be published before the preceding generation ends. Store and public output paths must be disjoint in both directions after symlink resolution. A cancelled lock acquisition or Settle must return without invoking the locked callback.

Pointer JSON uses compact root tuples `[role, level, entries]` and entry tuples `[low, high, descriptor, count, aggregate]`; key JSON values are role-selected unsigned IDs, source-key strings or lowercase digest strings. Unknown or duplicate JSON properties, null required fields and trailing values are corrupt state.

## Requirements

| ID | Requirement |
|---|---|
| TSURI-007.1 | **Store integrity.** Pointer and journal files are written to a temporary file, synced and renamed, and the directory is synced after every rename or removal. Objects are written once under their digest, then synced. A pointer is read up to 4 MiB and a journal up to 64 KiB; larger, unparsable, or schema- or analyser-mismatched files are `corrupt_state`. An active GC intent blocks preparation, publication and candidate, journal or published-pointer replacement until collection completes. Settle resolves a GC target-pointer rename through its bound intent (TSURI-008). Prepare (except dry run), Publish, Recover, Rollback, Commit and GC hold the store's exclusive lock (`flock` on the store directory, shared within the process). A missing `root.json` is a new, empty lineage. Overlapping store and public output paths in either direction, or a path that cannot be resolved, fail with `invalid_plan`. |
| TSURI-007.2 | **Configuration.** `config` holds the format minor and the sorted metadata field selection. Filters and sorts come from page metadata (TSURI-009.17/.20). A change set whose configuration differs from the published one is accepted only when it is complete (TSURI-007.3), and then every collection is rebuilt; otherwise it fails with `config_change_requires_complete`. |
| TSURI-007.3 | **Change sets.** A change set is an ordered list of upserts (source key, URL, title, extraction, metadata) and removals (source key), plus a `complete` flag. When a key appears several times, the last change wins. With `complete`, every live key absent from the set is removed. Source keys and URLs are non-empty and contain no NUL characters; live URLs stay unique. Removing every document is allowed and gives an empty generation. |
| TSURI-007.4 | **Fingerprints.** A search fingerprint is the SHA-256 of the canonical CBOR of the analyser, configuration, URL, title, extraction and metadata. An upsert whose fingerprint equals the live document's is skipped without analysis. |
| TSURI-007.5 | **Document IDs.** A live key keeps its ID. A removed key's ID enters quarantine with its key and the revision that removed it. A quarantined ID becomes free when every retained generation has a revision at or above its release revision, so no retained generation contains the old holder. An empty retained list protects no released ID. Free rows remain in the registry until allocation, so finding the lowest free ID requires no scan of unchanged document records. A source key may occur in older free rows after receiving a different ID; only a still-protected row identifies a restorable holder, and there can be at most one such row per key. Re-inserting the same key before its quarantine ends restores its ID; restorations are reserved before allocating IDs to other new keys. New keys in one change set are taken in ascending byte order and receive the lowest free ID, then `next`. Allocation fails with `id_exhausted` before `uint32` overflow. |
| TSURI-007.6 | **Prepare.** `build.Prepare` performs no remote I/O and leaves `root.json` unchanged. It: (1) normalises the change set; (2) routes each source key through the `keys` and `docs` trees and each claimed URL through `urls`; (3) skips unchanged fingerprints; (4) analyses changed documents; (5) derives edits per collection from old document records (their field keys, filters, sorts) and new analyses; (6) applies them with the tree editor (TSURI-006 [Editing](TSURI-006-index.md#editing)), reading only the affected leaves and nodes from `objects/`; (7) writes changed fragments; (8) encodes the manifest from the new roots and updates the totals from root aggregates; (9) writes new objects to `objects/` and `candidate.json`. When nothing changed it returns an unchanged plan and writes nothing. |
| TSURI-007.7 | **Bounded work.** Prepare reads at most: the routes of submitted source keys and claimed/released URLs in the private trees; the leaves and chunks containing affected keys, IDs and memberships, with their paths and CDC boundary neighbours; the bounded inline-transition probes in TSURI-006; and the old fragments of changed documents. Submitted keys may require a private record read to compare fingerprints, but unchanged fingerprints are never analysed and their public fragments are never read. Complete-set input may enumerate the source-key tree to identify omitted removals; it does not enumerate unchanged document records. Work counters report documents analysed, objects read and written by role, bytes written, and chunks re-cut. |
| TSURI-007.8 | **Plans.** A plan holds: the parent head and manifest; the candidate manifest, head and pointer; the new objects (public uploads and private writes); the released objects from the tree diffs; and the counters. Released objects appear only in the private plan and are never published as a list. No tombstone, removal list, overlay or empty leaf is staged (SPEC §4). |
| TSURI-007.9 | **Delta verification.** `publish.CheckPlan` validates paths, digests and sizes, and rejects private kinds among uploads. For each new node it checks: the TSURI-006.12 context checks; that each child is either new in the plan or an entry copied unchanged from the node it replaces; and that each re-cut window satisfies the chunking rule. For each new leaf and chunk it checks that its rows equal the replaced rows minus the old rows of changed documents plus their new rows. New rows are derived by re-analysing each changed document from the change set independently of Prepare. It also checks that manifest totals equal the root aggregates, and that the candidate pointer's roots and IDs follow the parent's (registry only grows or quarantines). Cost is proportional to the plan, not the corpus. |
| TSURI-007.10 | **Deep audit.** `check --deep` rebuilds the full generation from source pages with the stored ID assignment into a scratch store and requires byte-identical roots and manifest (TSURI-006.2), then runs `search.Verify`. It is the corpus-wide check; publication does not depend on it. |
| TSURI-007.11 | **Publish.** `publish.Publish` journals `prepared`, uploads each new public object and reads back its size and digest, then uploads and reads back the manifest (`objects-verified`). It then durably journals `head-swap-pending` and switches the head conditionally on the parent's ETag. An upload or read-back failure stops before the head switch; the same plan may be retried. Publish checks that the plan follows the published pointer: same lineage; revision one more, or revision 1 for a first publication. Reused objects are protected by retention (TSURI-008.4); publication does not re-read them. |
| TSURI-007.12 | **Uncertain head switch.** When the head switch returns an uncertain result, the publisher reads the head back: the candidate means success; the parent means the guarded write is retried (at most three times); anything else stops with `conflict` and is never overwritten. A precondition failure is `conflict`. When the read-back fails, the journal stays `head-swap-pending`. A host's head switch must be linearisable. `LocalHost` serialises switches with an in-process lock and an exclusive advisory lock on the directory. |
| TSURI-007.13 | **Post-switch verification.** After the switch the journal records `head-visible-unverified`. Publication opens the candidate manifest with the native engine, routes every new object through its public context, and runs the caller's smoke check. It confirms the candidate head tag before and after. A foreign head records a blocking `conflict`. Any other failure leaves `head-visible-unverified`, and later Prepare or Publish fail with `blocked`. |
| TSURI-007.14 | **Recover and rollback.** `publish.Recover` re-reads the head. When the head shows the journal's candidate, Recover verifies and smoke-checks it and returns a verified receipt. `publish.Rollback` conditionally restores the parent head only while the head is still the candidate; rolling back a first publication removes the head conditionally. When the head still shows the parent, both clear the journal. Recover requires the candidate pointer's manifest, lineage, revision and head tag to equal the journal's. |
| TSURI-007.15 | **Receipts and commit.** A receipt names the lineage, revision, parent and candidate manifest digests, and whether it is verified or a dry run. `state.Commit` promotes only a verified, non-dry-run receipt matching `candidate.json`, a verified journal and the current published parent. It renames `candidate.json` to `root.json` (the private commit point) and then clears the journal. `Settle`, run by every locked operation, finishes a promotion interrupted between the two. |
| TSURI-007.16 | **Dry run.** A dry run runs Prepare into a scratch candidate and `CheckPlan`, and reports phases and counters without writing to the host, journal or `root.json`. |
| TSURI-007.17 | **Public hosts.** Hosts receive only the head, manifests and objects. The head is `application/json` with `Cache-Control: no-cache, must-revalidate`. Manifests and objects are `application/octet-stream`, immutable. The local host stores bytes with no `Content-Encoding`. |
| TSURI-007.18 | **Equivalence.** Applying any change sequence to a lineage gives the same bytes as a full build of the final live set with the same ID assignment (TSURI-006.2). A fresh lineage built from the same live pages may assign different IDs. It must still agree for every query: URLs and order, positions, phrases, excerpts, facet and filter counts, and per-profile totals. Scores agree within a relative difference of 1e-9. |
| TSURI-007.19 | **Crash safety.** A crash at any point leaves `root.json` describing the last committed generation, and leaves either no journal or a journal that Recover, Rollback or Settle can resolve. Objects written by an abandoned Prepare are unreferenced and are removed by GC (TSURI-008.5). |

## Prepare inputs and fingerprints

`build.Document` holds `SourceKey`, `URL`, `Title` and an `analysis.Extraction`; the extraction's `Fields` holds metadata, filters and typed sorts. Its extraction source key may be empty or equal to `SourceKey`. `build.Change` holds either an upsert document or a non-empty removal key, never both. `build.ChangeSet` holds the ordered changes and the `Complete` flag.

`build.Normalise` rejects ambiguous changes and empty source keys, selects the last change for each key, then validates the surviving documents. It returns changes in ascending source-key byte order, with independently owned slices and maps. Winning upserts must have non-empty, distinct URLs. Collisions with unchanged live URLs are checked during Prepare, after removals and URL changes have been applied. A superseded document's payload is not validated. Filter values are sets: sort and deduplicate them without altering the caller's data. Nil and empty metadata collections have the same meaning.

`build.Fingerprint` validates the canonical stored configuration and document, then hashes this canonical CBOR array with SHA-256:

```text
[analyser, [format_minor, metadata_fields], URL, title,
 [extraction_profile, language, display_text, tokens, anchors],
 metadata, filters, sorts]
```

Tokens are `[text, start, end, position, weight, origin]`; anchors are `[id, element, text, start_position, end_position]`. Metadata rows are `[key, value]`, filter rows `[key, sorted_unique_values]`, and sort rows `[key, type, value]`. These rows are ordered by key bytes, and absent collections encode as empty arrays, never null. Extraction text, coordinates, weights, origins, anchors and all metadata participate, including metadata not selected for search. Source keys identify the document and do not participate in its search fingerprint. This operation does not analyse terms or read the store. Both functions return `invalid_plan` for malformed inputs.

## Prepare options and plan data

`build.Prepare(ctx, store, changes, options)` accepts a `state.Store`, `ChangeSet` and `Options`. Options contain the stored configuration, an optional lineage, an optional `ClientBundle`, and `DryRun`/`ScratchDir`. A first generation uses the supplied lineage or a random identifier; subsequent generations preserve the published lineage and reject a conflicting explicit option. An empty first generation is valid. Identical configuration, effective documents, assets and client entry yield an unchanged plan before checking revision exhaustion.

A nil client bundle inherits the parent's asset declarations and optional entry. A supplied bundle snapshots its `index.AssetFile` bytes and replaces the declarations; an empty entry denotes a library head, even when files are declared. Every file is below `client/`, is non-empty and has a unique path. An entry must name a declared valid `tsuri.js` path. An already published asset path cannot acquire different bytes. New client files are held in the plan for publication; they are not CBOR objects in the private store. Materialising a complete local Output requires bytes for every declared asset, including inherited files.

A `Plan` owns its normalised changes, parent snapshot/manifest/head, candidate pointer/manifest/head, public and private object deltas, new client files, released descriptors and counters. Parent head bytes are reconstructed by matching the stored head tag against the manifest with no entry or one of its valid declared entries. A mismatch is corrupt state. Preparation does not infer an entry merely because assets exist. Candidate retention starts from the published retained list; only verified publication finalises it.

Counters count actual successful object fetches by collection role, including repeated fetches and transition probes. Chunk re-cuts count every successful shared-tree leaf encoding, including transient or hash-identical encodings, but not nodes, fragments or manifests. Object writes count newly installed immutable files by role, not attempts that find identical bytes already present. Bytes written count those stored bytes plus a replaced candidate pointer's JSON bytes; directory syncs are not payload bytes. Dry-run write counters refer to scratch files, never source or host writes.

A dry run requires an explicit scratch directory disjoint from source and public output in both directions after symlink resolution. It reads source snapshots without locking, settling or creating the source store. Its scratch candidate may refer to unchanged immutable objects in the source snapshot; it is not an independent store for commit. A changed source pointer during planning invalidates the dry-run snapshot. An active GC intent blocks a dry run before planning and is rechecked after source reads, including after a failed read, so partial collection cannot be misreported as immutable-source corruption. The caller runs delta verification against the source plus scratch objects; no publication or receipt promotion is implied.

## Persisted preparation plans

`build.EncodePlan(plan)` produces canonical compact JSON with schema `tsuri-plan-2`. The envelope records the parent pointer digest, candidate pointer, object-addition descriptors, released descriptors, new client bytes, normalised changes and counters. Candidate and parent manifests, heads and immutable object bytes are reconstructed from the private store rather than duplicated in JSON. A dry-run plan cannot be encoded. The envelope is limited to 256 MiB; larger input, unknown or duplicate properties, missing properties, non-canonical encodings and trailing values are `invalid_plan`.

`build.DecodePlan(ctx, store, bytes)` is read-only. It requires the recorded parent digest to equal the current published snapshot and the candidate pointer to equal the stored candidate, or the published pointer for an unchanged plan. An absent or different snapshot is `conflict`. It validates and loads the referenced immutable additions and manifest, reconstructs canonical heads, and returns independently owned plan data with a reader bound to the supplied store. Empty root, aggregate and registry collections use their canonical codec representations; canonical bytes, not nil-versus-empty slice identity, define equivalence. It never rewrites pointers, journals, objects or the public output. A missing or corrupt immutable addition is `corrupt_state`. This binding is not delta verification: publication still runs `publish.CheckPlan` against the current locked snapshot before host operations.

## Host operations

`publish.Host` supplies bounded `Read(ctx, path, limit)`, immutable `Put(ctx, path, bytes)`, `Head(ctx)` and conditional `SwapHead(ctx, expectedETag, bytes)`. A missing head has nil bytes and an empty ETag. A nil replacement removes the head conditionally; other replacements are canonical head JSON. A failed precondition returns `ErrPrecondition`. A head mutation followed by a failed durability step returns `ErrUncertain`, preserving its cause. Other errors do not imply that the switch succeeded. Callers resolve uncertainty by reading the head.

`NewLocalHost(ctx, directory, options)` opens or creates a confined public directory. Its immutable paths are under `objects/`, `manifests/` or `client/`; object and manifest names match the stored-byte SHA-256 digest. Writes refuse to replace different bytes, reject non-regular files and preserve identical files' modification times. Reads enforce their byte limit before allocation and return `fs.ErrNotExist` for missing paths. Successful writes and identical-file retries seal containing directories. `Deleter.Delete` removes only immutable public paths, treats absence as success and refuses `head.json`.

Local head switches compare and mutate under one process-wide directory lock and one exclusive advisory directory lock. All local host instances addressing the same directory share that serialisation, including separate processes. Lock waits honour cancellation. The head changes by a synced temporary-file rename or a guarded unlink, followed by a directory sync. The same rooted writer handles complete local exports and incremental host writes.

## Publication controller

`Publish(ctx, store, host, plan, options)` holds the private store lock through plan verification, uploads, the conditional switch and receipt finalisation. The stored candidate must equal the plan. Every supplied public and private addition must still exist with its exact descriptor and bytes in the private store before any host operation; missing or corrupt stored additions are `corrupt_state`. A dry-run plan is rejected before acquiring the lock. An unchanged plan returns no receipt and performs no writes. Failed uploads keep a retryable journal; a pending switch, visible candidate, verified candidate or conflict requires recovery, rollback or commit.

`Options.Verify` is required for publication and recovery. It receives the canonical candidate head, decoded manifest, parent head and bounded host readers. The native engine implementation opens the generation and verifies changed public contexts. Descriptor fetches validate hosted bytes independently and require matching durable local bytes. Before the callbacks, publication and recovery diff the parent's and candidate's private docs, keys, URLs and interval trees; they validate every added descriptor in its candidate root context. Equal subtrees are not fetched. `VerifyCandidate` is the native callback for `Options.Verify`. It opens the explicit candidate manifest without rereading `head.json`, compares the retained parent with the candidate and checks each added public descriptor in its profile, field, key and range context. Changed terms and filters route to their parent rows before comparing nested posting/member roots; changed values route to parent values before loading replacement fragments. Posting lengths, member/sort IDs and fragment identities are checked through candidate statistics. Unchanged subtree payloads and unchanged fragments are not scanned. Initial publication and configuration changes may read the complete changed closure. Added client assets are checked against declared size and hash. The same callback works from persisted recovery state without an in-memory plan. `Options.Smoke` runs afterwards when supplied. Both callbacks run under the store lock and must not enter mutating store operations. A missing verifier is `invalid_plan`; it cannot yield a receipt. `Options.Now` supplies the UTC receipt time, defaulting to the system clock.

`Recover(ctx, store, host, options)` uses the persisted candidate and journal, without an in-memory plan. It clears the journal and returns `nothing_to_recover` when the parent is visible, verifies the candidate when it is visible and records `conflict` for a foreign head. A verified candidate is verified again before its original receipt is returned. `Rollback(ctx, store, host)` reconstructs the canonical parent head from retained local manifest bytes and its stored head tag. It revokes any verified receipt in a durable pending journal before changing the head. It conditionally restores the parent using the candidate's observed ETag, then clears the journal only after confirming the parent. An uncertain rollback with failed read-back leaves the journal recoverable. Neither operation promotes the private root; the caller commits the verified receipt separately.

## Publication plan boundary

Delta verification first binds the plan to the exact published pointer snapshot, canonical parent and candidate heads, manifest models and stored bytes. A changed candidate advances the published revision once, preserves lineage, starts with the published retained list and supplies every newly declared client file. An unchanged plan equals the published pointer and has no object, release or client-file delta. Configuration changes require complete input.

Every supplied object has a unique digest, exact descriptor and validated bytes. Public uploads exclude private leaves and private-role nodes; private writes exclude public records. The candidate manifest occurs exactly once among public uploads. Releases are ordered, unique and disjoint from additions. Asset bytes match declarations and cannot replace bytes under a published path. These envelope checks precede contextual tree provenance and independent changed-row verification; well-formed stored bytes alone do not prove a valid delta.

The private-transition check derives effective changes from published source-key and document rows. Complete input adds omitted keys as removals. It reserves returning holders and allocates unknown keys through the registry against published retained revisions, then independently analyses effective upserts. Canonical document contributions and final URL claims determine the expected docs, keys and URL-owner roots. A candidate with well-formed but different fingerprints, contributions, ID assignments or private roots fails with `invalid_plan`. Sparse verification routes changed keys and edit windows; it reads no stored fragments and does not enumerate unaffected holders. This check does not change source state or preparation counters.

Public-transition verification derives per-profile statistics, values, terms, filters and typed sorts from these verified changes and published roots. It checks every candidate profile and field total against the derived roots, including unchanged profiles and omitted empty profiles. Candidate child descriptors must equal the deterministic edit result in their profile, field and range context. A valid old child from another context, a stale values row or a self-consistent forged root aggregate fails with `invalid_plan`. A complete configuration change may rebuild the public generation; a sparse change must use bounded edits and must not fetch stored fragments.

Global delta verification combines the per-editor additions and replacements with the manifest transition. Shared keys/URL objects remain live while either candidate root references them; objects already referenced by either parent root are reused. `tree.Describe` derives a single object's range, count, aggregate and level from its checked bytes for these bounded presence probes. It does not traverse children. Interval edits use the resulting global public and private docs/keys/URL additions and releases, excluding their own bookkeeping. The candidate interval root and exact supplied object/release sets must match this derivation.

## Profile composition

Prepare analyses each effective upsert once and groups previous and replacement contributions by profile. A profile move removes the old contribution and inserts the replacement under its new analyser profile, preserving the assigned ID. Statistics and values use ID-row tree edits; terms, filters and typed sorts use their nested collection editors. The prior statistics/value memberships must agree with the changed document records, including their field presence, URL and fragment descriptor. Profile and field document/word totals come from checked statistics aggregates, never from the number of submitted changes.

Body and title always have statistics entries, including zero-length fields. Missing selected metadata has no statistics entry. Selected field names and indices agree with the stored configuration. Empty profiles are omitted only when all their collections are empty. Candidate profiles must agree on the type of each live sort field. Live URL ownership is checked separately through the private `urls` root before profile composition.

The composed public delta contains only newly reachable objects and exact released descriptors. If a digest is both released and reintroduced, including a fragment reused across a profile move, it remains live and appears in neither delta list. Changed private document records receive the supplied canonical fingerprint and the newly derived contribution keys; they contain no extraction text. Composition performs no filesystem writes. These rules are checked against a complete build with the same final IDs, independently of candidate persistence.

## URL ownership

The `urls` root is a separate private keys-role collection with `[URL, doc_id]` rows. It is required even when empty. Source keys and URLs have separate roots, so valid source keys cannot collide with a URL lookup namespace. The store binds and retains this root alongside docs and source keys; its nodes and leaves follow the same revision-interval protection as those collections (TSURI-008.4).

Prepare first determines old and final URLs for the changed live set. An old URL is released when its holder is removed or changes URL. A claimed URL may keep its existing owner or take an owner released by this change set; any other live owner is a collision. This permits URL swaps and removal-plus-replacement in one change set without accepting duplicates. It requires only the changed documents' records and routes for claimed/released URLs, never a scan of unchanged document records or values. The final URL-owner collection has exactly one row for each live document and is byte-identical to a full build with the same assigned IDs. Source-key and URL-owner objects may share a digest. A replacement in one root is released globally only when neither candidate root references it; its live interval stays open otherwise. `CheckPlan` verifies changed ownership rows independently; `check --deep` checks the full correspondence between docs, source keys and URLs.

## Failure codes

| Code | Meaning |
|---|---|
| `blocked` | The journal holds a pending head switch, a visible unverified or verified candidate, or an unresolved conflict |
| `conflict` | The head is neither parent nor candidate, or the conditional switch failed |
| `upload` | An object or manifest upload or read-back failed |
| `invalid_plan` | `CheckPlan` failed, or store and output paths overlap |
| `invalid_receipt` | A receipt is dry-run, unverified or does not match the candidate and parent |
| `corrupt_state` | A pointer, journal or private object cannot be read or fails validation |
| `verification` | Post-switch checks or the smoke check failed |
| `config_change_requires_complete` | The configuration changed in a change set that is not complete |
| `sort_type_conflict` | An upsert's sort type differs from that of another live document (TSURI-009.17) |
| `id_exhausted` | No free ID and `next` would overflow |
| `revision_exhausted` | The lineage is at revision 2⁶⁴ − 1; start a new lineage |
| `nothing_to_recover` | No journal, lost candidate, or a head still at the parent |

## Acceptance

| Scenario | Check |
|---|---|
| SC-007 | Editing document `a` from `obsolete` to `replacement` removes and adds it in search and preserves IDs. The unchanged `b` routing fixture contains 4,096 deterministic additional words and at least three body-term leaves. A descriptor-routed leaf contains only `b` postings, and neither extraction of `a` contains its keys. Its exact stored bytes and descriptor remain reachable after the edit, without a plan upload or host write. The observed host writes include the candidate manifest. Preparing the three submitted records analyses one and skips two. |
| SC-008 | Preparing presentation-only HTML changes with identical fingerprints returns an unchanged plan, with no public/private additions, releases, client-file or head delta. Private pointer, candidate, journal, object inventory and hosted bytes stay unchanged. Publishing that plan succeeds without host operations or a receipt. A separate application checkpoint advances only after verification of the retained generation; failed verification leaves it unchanged. |
| SC-012 | A failed object upload leaves the parent head readable and the candidate unpromoted; retrying the same plan completes the protocol. |
| SC-013 | After an uncertain head write: candidate visible → continue; parent → retried; another generation → `conflict` without overwrite; dry-run or unverified receipts cannot promote. |
| SC-018 | A failed smoke check after the head switch leaves a durable `head-visible-unverified` journal, blocks later publication, and verification-only recovery promotes; rollback is conditional. |
| SC-073 | On a 10,000-page corpus, a one-page edit analyses one document, reads no unchanged document record or fragment, and its object reads and writes stay within the TSURI-007.7 route bound. Delta verification accepts it, and rejects plans with a forged leaf row, a forged reused child and a stale manifest total. |
| SC-074 | Fault injection at every durable step of Prepare, Publish and Commit leaves a store that Settle, Recover or Rollback resolves to either the parent or the candidate, never a mixture. |
| SC-075 | IDs: a removed key's ID is not reused while any retained generation predates the removal; it is reused afterwards; re-inserting the same key during quarantine restores its ID. |

### Update, durability and ID assertions

| Assertion | Required observation |
|---|---|
| A-SC073-001 | A one-page edit in 10,000 pages analyses one document and reads no unchanged document record or fragment. |
| A-SC073-002 | Prepare and delta verification read only changed routes, edit windows and permitted transition probes; equal subtree payloads are not scanned. |
| A-SC073-003 | Candidate roots and exact object/release sets equal the independently reconstructed full result with the same IDs. |
| A-SC073-004 | Forged rows, copied children from another context, stale totals and incorrect private or public deltas fail before publication. |
| A-SC073-005 | Verification binds the exact parent/candidate snapshots; incomplete configuration changes and changed source identities fail without mutation. |
| A-SC074-001 | Returned failures at durable preparation, publication and commit boundaries preserve a recoverable parent or candidate. |
| A-SC074-002 | Abrupt process exits at those boundaries are resolved by Settle, Recover or Rollback without a mixed generation. |
| A-SC074-003 | A visible unverified candidate blocks further publication; rollback durably revokes a verified receipt before changing the head. |
| A-SC074-004 | Returned and abrupt GC failures retain the exact durable collection intent and delete only its owned, unreferenced objects. |
| A-SC074-005 | Dry runs do not mutate source state or the host; unresolved publication and GC intents block incompatible operations. |
| A-SC075-001 | A retained generation protects the removed holder's ID until every retained revision reaches its release revision. |
| A-SC075-002 | A returning protected holder restores its ID before any new-key allocation. |
| A-SC075-003 | Eligible IDs are allocated lowest first, to new keys in ascending byte order, without scanning unchanged document records. |
| A-SC075-004 | Exhaustion returns id_exhausted before uint32 overflow and leaves the registry and assignments unchanged. |
