# TSURI-007 private state, updates and publication

This document refines [SPEC.md §3, §4 and §8](../SPEC.md). It covers the private store, change sets, ID allocation, the update algorithm, and the publication protocol with its journal, recovery and commit. Layout is in [TSURI-006](TSURI-006-index.md); deletion, retention and GC are in [TSURI-008](TSURI-008-deletion.md).

Packages: `state` (store), `build` (prepare), `publish` (plan check and protocol).

## Private store

A store is one directory, outside the public output after symbolic links are resolved:

| Path | Content |
|---|---|
| `root.json` | Published state pointer, schema `tsuri-state-2` |
| `candidate.json` | Prepared, unpublished state pointer, same schema |
| `journal.json` | Publication journal |
| `objects/<hex>.cbor.gz` | Content-addressed public and private objects of every retained generation and candidate |

A state pointer is compact JSON with these fields:

- `lineage` and `revision`
- `analyser`
- `config`: format minor, selected metadata fields
- `docs`, `keys` and `intervals` roots, as private descriptors or empty
- `ids`: `{"next", "quarantine":[[id, source_key, released_revision]…]}`; `next` is an unsigned integer in `[0, 2³²]`, with `2³²` meaning that sequential IDs are exhausted. Quarantine rows are sorted by ID and remain in the registry until restored or reallocated, including after retention makes them free.
- `retained`: `[[revision, manifest descriptor, docs root, keys root, published_at, superseded_at]…]`, sorted by revision. The final timestamp is empty for the current generation; times are RFC 3339 UTC.
- `manifest` and `head_tag` of the generation it describes

The store holds no extraction text and no whole-corpus snapshot.

## Requirements

| ID | Requirement |
|---|---|
| TSURI-007.1 | **Store integrity.** Pointer and journal files are written to a temporary file, synced and renamed, and the directory is synced after every rename or removal. Objects are written once under their digest, then synced. A pointer is read up to 4 MiB and a journal up to 64 KiB; larger, unparsable, or schema- or analyser-mismatched files are `corrupt_state`. Prepare (except dry run), Publish, Recover, Rollback, Commit and GC hold the store's exclusive lock (`flock` on the store directory, shared within the process). A missing `root.json` is a new, empty lineage. A store inside the public output, or a path that cannot be resolved, fails with `invalid_plan`. |
| TSURI-007.2 | **Configuration.** `config` holds the format minor and the sorted metadata field selection. Filters and sorts come from page metadata (TSURI-009.17/.20). A change set whose configuration differs from the published one is accepted only when it is complete (TSURI-007.3), and then every collection is rebuilt; otherwise it fails with `config_change_requires_complete`. |
| TSURI-007.3 | **Change sets.** A change set is an ordered list of upserts (source key, URL, title, extraction, metadata) and removals (source key), plus a `complete` flag. When a key appears several times, the last change wins. With `complete`, every live key absent from the set is removed. Source keys and URLs are non-empty; live URLs stay unique. Removing every document is allowed and gives an empty generation. |
| TSURI-007.4 | **Fingerprints.** A search fingerprint is the SHA-256 of the canonical CBOR of the analyser, configuration, URL, title, extraction and metadata. An upsert whose fingerprint equals the live document's is skipped without analysis. |
| TSURI-007.5 | **Document IDs.** A live key keeps its ID. A removed key's ID enters quarantine with its key and the revision that removed it. A quarantined ID becomes free when every retained generation has a revision at or above its release revision, so no retained generation contains the old holder. An empty retained list protects no released ID. Free rows remain in the registry until allocation, so finding the lowest free ID requires no scan of unchanged document records. A source key may occur in older free rows after receiving a different ID; only a still-protected row identifies a restorable holder, and there can be at most one such row per key. Re-inserting the same key before its quarantine ends restores its ID; restorations are reserved before allocating IDs to other new keys. New keys in one change set are taken in ascending byte order and receive the lowest free ID, then `next`. Allocation fails with `id_exhausted` before `uint32` overflow. |
| TSURI-007.6 | **Prepare.** `build.Prepare` performs no remote I/O and leaves `root.json` unchanged. It: (1) normalises the change set; (2) routes each key through the `keys` and `docs` trees; (3) skips unchanged fingerprints; (4) analyses changed documents; (5) derives edits per collection from old document records (their field keys, filters, sorts) and new analyses; (6) applies them with the tree editor (TSURI-006 [Editing](TSURI-006-index.md#editing)), reading only the affected leaves and nodes from `objects/`; (7) writes changed fragments; (8) encodes the manifest from the new roots and updates the totals from root aggregates; (9) writes new objects to `objects/` and `candidate.json`. When nothing changed it returns an unchanged plan and writes nothing. |
| TSURI-007.7 | **Bounded work.** Prepare reads at most: the routes of changed keys in the private trees; the leaves and chunks containing affected keys, IDs and memberships, with their paths to the root; and the old fragments of changed documents. It never reads or analyses unchanged documents. Work counters report documents analysed, objects read and written by role, bytes written, and chunks re-cut. |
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

## Failure codes

| Code | Meaning |
|---|---|
| `blocked` | The journal holds a pending head switch, a visible unverified or verified candidate, or an unresolved conflict |
| `conflict` | The head is neither parent nor candidate, or the conditional switch failed |
| `upload` | An object or manifest upload or read-back failed |
| `invalid_plan` | `CheckPlan` failed, or the store is inside the output |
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
| SC-007 | Editing document `a` from `obsolete` to `replacement` removes and adds it in search, keeps IDs, uploads none of the untouched objects, and analyses one document. |
| SC-008 | Preparing identical records plans no object or head write and leaves `root.json` unchanged. |
| SC-012 | A failed object upload leaves the parent head readable and the candidate unpromoted; retrying the same plan completes the protocol. |
| SC-013 | After an uncertain head write: candidate visible → continue; parent → retried; another generation → `conflict` without overwrite; dry-run or unverified receipts cannot promote. |
| SC-018 | A failed smoke check after the head switch leaves a durable `head-visible-unverified` journal, blocks later publication, and verification-only recovery promotes; rollback is conditional. |
| SC-073 | On a 10,000-page corpus, a one-page edit analyses one document, reads no unchanged document record or fragment, and its object reads and writes stay within the TSURI-007.7 route bound. Delta verification accepts it, and rejects plans with a forged leaf row, a forged reused child and a stale manifest total. |
| SC-074 | Fault injection at every durable step of Prepare, Publish and Commit leaves a store that Settle, Recover or Rollback resolves to either the parent or the candidate, never a mixture. |
| SC-075 | IDs: a removed key's ID is not reused while any retained generation predates the removal; it is reused afterwards; re-inserting the same key during quarantine restores its ID. |
