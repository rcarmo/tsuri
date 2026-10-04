# TSURI-008 live-only deletion, retention and garbage collection

This document refines [SPEC.md §1, §4 and §8](../SPEC.md) ("Deletion", "Retention and garbage collection", `PlanGC`) for packages `build`, `state`, `publish` and `search`. It covers what a generation may contain after removals, the private record of published generations, the garbage-collection plan and its execution, and snapshot expiry in the native reader. Immediate privacy erasure of historical objects is a separate operation and is not specified here.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-008.1 | A generation describes only live documents. A removed or replaced document's old terms, filter memberships, document values, fragment and statistics are absent from every object of the new generation. | SPEC §1 |
| TSURI-008.2 | A postings or filter range, or a document-values bucket, left without keys or documents has no leaf, no directory entry and no staged object. No empty leaf, tombstone, deletion delta or removal list is staged or referenced (TSURI-007.12). Paths of the parent that the candidate no longer references are listed only in the plan's private `Obsolete` list. | SPEC §4 |
| TSURI-008.3 | Over a new generation, a removed document matches no plain word, prefix, phrase or filter; it counts in no facet or filter value; it passes no negated filter, takes no place in sort order, and its fragment is never requested. | SPEC §4 |
| TSURI-008.4 | `state.DirStore` keeps `history.json` (schema `tsuri-history-v1`): one entry per committed generation of the store's lineage, in revision order, holding the revision, manifest reference, sorted inventory paths, `published_at` and, once a later generation is committed, `superseded_at` (RFC 3339 UTC). `Commit` records the new generation, and the predecessor's `superseded_at`, before it promotes the candidate; a retried `Commit` does not record a generation twice. The time is the receipt's `VerifiedAt`, set by `publish.Publish` from `Options.Now` (default the system clock). The history file is written like other state files and read up to 64 MiB; a malformed history fails with `corrupt_state`. | Tsuri |
| TSURI-008.5 | `publish.PlanGC(store, GCOptions{Now, Retention, SnapshotLifetime, CacheGrace, Retain})` performs no remote I/O and changes nothing. `Retention` must exceed `SnapshotLifetime + CacheGrace`, otherwise it fails with `invalid_retention`. A generation is *retained* when it is current (no `superseded_at`), when `superseded_at` is later than `Now − Retention`, when `Retain` lists its manifest, or when a journal in progress names it as parent. Other generations are *expired*. The plan deletes every inventory path of an expired generation that is in no retained generation's inventory and not in the stored candidate's inventory; `head.json` is never deleted. Paths are sorted. The plan records a SHA-256 of the history it was computed from. | SPEC §4, §8 |
| TSURI-008.6 | `publish.CollectGarbage(ctx, store, host, plan)` requires a host that implements `Deleter`. Under the store lock it fails with `conflict` when the history no longer has the plan's digest, deletes each planned path (a missing path counts as deleted), and only after every deletion succeeds removes the expired generations from the history. After a failure the history is unchanged and the same plan can be retried. `LocalHost` implements `Deleter`. | SPEC §8 |
| TSURI-008.7 | `search.OpenWith(ctx, fetcher, search.Options{SnapshotLifetime, Now})` pins the generation named by the head when it opens. A zero `SnapshotLifetime` never expires. Once `Now() − opened ≥ SnapshotLifetime`, the next request first reads `head.json` again and, when it names another manifest, opens and verifies that manifest, empties the object cache and pins the new generation; only then does it fetch other objects. A `Result` belongs to the generation that produced it: `Fragment` for a result of a replaced generation fails with `stale_result` and fetches nothing. | SPEC §4 |

## Failure codes

| Code | Meaning |
|---|---|
| `invalid_retention` | `Retention` does not exceed `SnapshotLifetime + CacheGrace`. |
| `conflict` | The history changed between `PlanGC` and `CollectGarbage`. |
| `stale_result` | A result's generation is no longer the reader's pinned generation. |

## Acceptance

| Scenario | Check |
|---|---|
| SC-009 | With one term per leaf, removing document `a` drops the leaf of its only term from the new manifest, stages no empty leaf, tombstone or removal file, and rewrites the shared postings and filter leaves without `a`. Over the new generation, `a` is absent from words, prefixes, phrases, filter-only and negated filters, facet counts and sort order, no result fetches its fragment, and its obsolete paths are only in the plan's `Obsolete` list. Expectations are in `testdata/fixtures/deletion/expected.json`. |
| SC-010 | A reader pinned to generation 1 with a ten-minute snapshot lifetime still finds and loads a removed document's segment and fragment after generation 2 is published without it; generation 2 neither uploads nor reaches them. After the lifetime, the reader's next request reads the head and the new manifest before any other object, finds nothing, and an old result's fragment fails with `stale_result`. `PlanGC` deletes nothing while generation 1 is retained, then exactly generation 1's obsolete paths, none reachable from generation 2; `CollectGarbage` deletes them and generation 2 still verifies. |
