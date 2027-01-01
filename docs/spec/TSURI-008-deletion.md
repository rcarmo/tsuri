# TSURI-008 live-only deletion, ID quarantine and manifest GC

## Live-only generations and ID quarantine (`SC-009`, `SC-075`)

- Removed or replaced documents contribute zero rows to the new generation's `ProfileIndex`, `TermLeaf`, `PostingChunk`, `FilterLeaf`, `MemberChunk`, `SortLeaf` and `PageLeaf` trees. No tombstones, deletion overlays or empty leaves are emitted.
- `state.Registry` (`ids.bin`) places each removed document's `uint32` ID in quarantine tagged with the revision that removed it. While any manifest in `Pointer.Retained` has `revision < releasedRevision`, that ID cannot be assigned to another `SourceKey` (preventing stale tabs from resolving a new document under an old ID). If the same `SourceKey` returns while quarantined, its ID is restored; once all retained manifests are at or past `releasedRevision`, the lowest free IDs are reallocated first in key byte order.

## Retained-manifest garbage collection (`publish.GC`, `SC-010`)

- `publish.GC(ctx, store, GCOptions{KeepGenerations, Retain, Apply})` retains the newest `KeepGenerations` committed manifests in `Pointer.Retained` (default `2`, minimum `1`) plus any explicitly pinned `Retain` manifest digests and any staged candidate.
- Walking each retained `Manifest` → `ProfileIndex` → reachable tree closure and declared client assets determines the exact live file set in `--index-dir`.
- Without `Apply`, `GC` reports the sorted unreachable paths without deleting files. With `Apply: true`, `GC` removes unreferenced `objects/`, `manifests/` and `client/` files from `--index-dir` (never `head.json`) and prunes expired generations from `Pointer.Retained`.
- `search.OpenWith` honours `SnapshotLifetime` (`format.ClientSnapshotLifetime = 10m` in the browser Worker): after expiry, the next operation re-reads `head.json`, clears cached objects if the manifest changed, and rejects `ResultReference`s from superseded generations with `inconsistent`.
