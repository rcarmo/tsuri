# Generation metadata loading

`Open`, `OpenWith` and `OpenManifest` load bounded generation metadata. Native loading drives the same `SnapshotCursor` that host callers advance with `Next` and `Supply`. A cursor accepts one outstanding need, owns its staged metadata and commits only after all metadata and client-declaration checks pass. Engines are single-owner.

`OpenWith` accepts a non-negative snapshot lifetime and an optional clock. Zero lifetime never expires. `Refresh` reads the head only after expiry; an unchanged manifest preserves its decoded identity. A failed refresh changes neither the pinned generation nor the expiry timestamp. Initial opening samples its clock after metadata loading; refresh samples before its first fetch. Replacement, cancellation and invalid supplies discard staged metadata. Supply tokens remain monotonic across successful refreshes and carry cursor ownership.

Staged scenarios: `specs/snapshot.feature` (SC-005/010/022 metadata slice). Query routing, object-cache admission, lazy result data, whole-generation verification and browser acceptance need separate tests.
