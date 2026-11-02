# Generation and object loading

`Open`, `OpenWith` and `OpenManifest` load bounded generation metadata. Native loading drives the same `SnapshotCursor` that host callers advance with `Next` and `Supply`. A cursor accepts one outstanding need, owns its staged metadata and commits only after all metadata and client-declaration checks pass. Engines are single-owner.

`OpenWith` accepts a non-negative snapshot lifetime and an optional clock. Zero lifetime never expires. `Refresh` reads the head only after expiry; an unchanged manifest preserves its decoded identity. A failed refresh changes neither the pinned generation nor the expiry timestamp. Initial opening samples its clock after metadata loading; refresh samples before its first fetch. Replacement, cancellation and invalid supplies discard staged metadata. Supply tokens remain monotonic across successful refreshes and carry cursor ownership.

Object loading belongs to an outer request. Staged record cursors use the same token sequence as metadata loading. They validate full descriptors, codec context and a supplied parent-context check before lending immutable records to the request. Cache hits repeat context checks. Only successful outer requests admit their pending records; failures and replacements discard them. An unchanged or failed refresh preserves request identity, while a changed manifest clears requests and cached objects.

`Options.CacheBytes` bounds accounted pending and resident objects together: zero selects 32 MiB, and a negative value disables retention. Accounting includes typed structs, slice capacities, string bytes and a per-object allowance. Active borrowed query scratch, allocator rounding and unused map buckets are excluded. `CacheStats` reports the accounted working set. Eviction does not erase the active request's descriptor-conflict history.

Staged scenarios: `specs/snapshot.feature` (SC-005/010/022 metadata slice) and `specs/objects.feature` (SC-005 object-admission slice). Query routing, lazy result data, whole-generation verification and browser acceptance need separate tests.
