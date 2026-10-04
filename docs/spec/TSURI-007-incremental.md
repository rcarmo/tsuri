# TSURI-007 incremental builds, private state and publication

This document refines [SPEC.md §3, §4 and §8](../SPEC.md) for packages `state`, `build` and `publish`. It covers explicit upserts and removals with persisted document IDs and lexical partitions, the private state store, the publication plan, conditional head-last publication with a durable journal, receipts and promotion. Directory scanning, the CLI, metadata, filters, sorts, large-term document-range splits and garbage-collection execution are specified separately.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-007.1 | `state.State` (schema `tsuri-state-v1`) holds the lineage, revision, analyser version, partition options, the ID registry (every source key ever seen and the next ID), every live document's source key, URL, title, search fingerprint, extraction and analysis, the lower bounds of each profile's postings ranges, the current leaf entries, the object inventory of the current generation, and the published manifest and head. Reverse term memberships are derived from the stored analyses when state is loaded. | Tsuri |
| TSURI-007.2 | `state.DirStore` keeps `published.json.gz`, `candidate.json.gz` and `journal.json` in a private directory. Each file is written to a temporary file and renamed. A missing published file means a new, empty lineage. A published file that cannot be read, has another schema or another analyser fails; Tsuri never builds from partial state. The store must not be inside the public output directory. | Tsuri, deviation: file store instead of the proposed SQLite |
| TSURI-007.3 | A change set is an ordered list of upserts (source key, URL, title, extraction) and removals (source key). When a key appears several times, the last change wins. Source keys and URLs are non-empty; live URLs stay unique. | Tsuri |
| TSURI-007.4 | A search fingerprint is the SHA-256 of the canonical JSON of the analyser version, URL, title and extraction. An upsert whose fingerprint equals the live document's is skipped without analysis. | Tsuri |
| TSURI-007.5 | A new source key receives the next ID; new keys in one change set are allocated in ascending byte order of key. A key keeps its ID across edits, removal and re-insertion. IDs are never reused for another key; allocation fails before overflow. | Tsuri |
| TSURI-007.6 | Each profile's postings key space is cut by persisted lower bounds, the first being the empty string. A key belongs to the range with the greatest lower bound not above it. Bounds change only when a leaf splits. | Tsuri |
| TSURI-007.7 | A range is dirty when it contains a key of any changed document's old or new analysis. A dirty range is rebuilt from all live documents of its profile that have a key in it. An encoded leaf whose payload exceeds `LeafBytes` and has more than one term splits at the term where the cumulative payload first passes half, adding a lower bound; parts are rebuilt recursively. A range with no live keys has no leaf and no directory entry. A single term larger than `LeafBytes` forms one leaf (document-range splitting is pending). | Tsuri |
| TSURI-007.8 | Document values are cut into fixed ID buckets of `DocsPerLeaf` IDs. A bucket is dirty when a document in it changed. An empty bucket has no leaf. Each live document has one fragment. | Tsuri |
| TSURI-007.9 | Directories are rebuilt from the current leaf entries as in TSURI-006.5. Unchanged branches encode to the same bytes and are reused by digest. Statistics are recomputed from live documents. | Tsuri |
| TSURI-007.10 | `build.Prepare` performs no remote I/O and does not change published state. When nothing changed it returns an unchanged plan with no objects, no head and no candidate. Otherwise it increments the revision and returns a plan: the parent head, the candidate manifest and head, upload entries for objects not in the parent inventory, obsolete paths, work counters and the candidate state. Staged bytes are written to an `ObjectSink`. | Tsuri |
| TSURI-007.11 | Work counters report documents analysed, live records read to rebuild dirty leaves, leaves and directories encoded, objects staged and bytes staged. | Tsuri |
| TSURI-007.12 | Obsolete paths appear only in the plan's private cleanup list. No empty leaf, tombstone or removal list is staged or referenced. | Tsuri |
| TSURI-007.13 | `publish.CheckPlan` validates upload digests and sizes, paths under `objects/`, `fragments/` or `manifests/`, the candidate manifest and head, and that every object reachable from the candidate manifest is either uploaded or in the parent inventory. | Tsuri |
| TSURI-007.14 | `publish.Publish` journals `prepared`, uploads and reads back each new object and the manifest, verifies the whole closure at the host (`objects-verified`), then switches the head conditionally on the parent's ETag. An upload or verification failure stops before the head switch; the same plan may be retried. | Tsuri |
| TSURI-007.15 | When the head switch returns an uncertain result, the publisher reads the head back: the candidate means success; the parent means the guarded write is retried (at most three times); anything else stops with `conflict` and is never overwritten. A precondition failure is `conflict`. | Tsuri |
| TSURI-007.16 | After the switch the journal records `head-visible-unverified`. Publication then verifies the head's closure through the native search engine and runs the caller's smoke check. On failure, the journal remains `head-visible-unverified` with the candidate and parent, and every later `Publish` or `Prepare` from that store fails with `blocked`. | Tsuri |
| TSURI-007.17 | `publish.Recover` re-reads the head. When it shows the journal's candidate, recovery verifies and smoke-checks it and returns a verified receipt. `publish.Rollback` conditionally restores the parent head only while the head is still the candidate; it does not restore site pages. | Tsuri |
| TSURI-007.18 | A receipt names the lineage, revision, parent and candidate manifest digests, and whether it is verified or a dry run. `state.DirStore.Commit` promotes the candidate only for a verified, non-dry-run receipt matching the stored candidate and the current published parent, and then clears the journal. | Tsuri |
| TSURI-007.19 | A dry run performs `CheckPlan` and reports the phases without writing to the host, journal or state, and returns a dry-run receipt. | Tsuri |
| TSURI-007.20 | Public hosts receive only head, manifests, objects and fragments. Content types: `application/json` with `Cache-Control: no-cache, must-revalidate` for the head, `application/json` immutable for manifests, `application/octet-stream` immutable for objects. The local host stores bytes with no `Content-Encoding`. | Tsuri |

## Deviation from SPEC.md

[SPEC.md](../SPEC.md) proposes SQLite through `modernc.org/sqlite` for local state. This slice stores each state as gzip-compressed JSON (`tsuri-state-v1`) instead, to avoid the dependency while the schema settles. The `DirStore` contract (atomic files, fail-closed loading, receipts, journal) is the same, so a SQLite store can replace it behind the same API.

## Failure codes

| Code | Meaning |
|---|---|
| `blocked` | The journal holds a visible, unverified candidate or an unresolved conflict |
| `conflict` | The head is neither parent nor candidate, or the conditional switch failed |
| `upload` | An object or manifest upload or read-back failed |
| `invalid_plan` | `CheckPlan` failed |
| `invalid_receipt` | A receipt is dry-run, unverified or does not match the candidate and parent |
| `corrupt_state` | Published or candidate state cannot be read |
| `verification` | The visible head's closure or the smoke check failed after the switch |
| `nothing_to_recover` | `Recover` or `Rollback` found no journal, lost candidate state, or a head still at the parent |

## Acceptance

| Scenario | Check |
|---|---|
| SC-007 | With one term per leaf, editing document `a` from `obsolete` to `replacement` removes and adds it in search, keeps IDs, keeps an unrelated leaf's object key without uploading it, and analyses one document. |
| SC-008 | Preparing identical records plans no object or head write, leaves the manifest and published state unchanged, and the hosting application's own revision can be recorded separately. |
| SC-012 | A failed object upload leaves the parent head readable and the candidate unpromoted; retrying the same plan verifies dependencies and then the manifest before the conditional head switch. |
| SC-013 | After an uncertain head write: candidate visible → continue; parent → retried; another generation → `conflict` without overwrite; dry-run or unverified receipts cannot promote. |
| SC-018 | A failed smoke check after the head switch leaves a durable `head-visible-unverified` journal, blocks later publication, keeps candidate state, and verification-only recovery promotes; rollback is conditional. |
