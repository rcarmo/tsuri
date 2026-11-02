# Publication

`checkEnvelope` binds a plan to the exact published pointer snapshot and
canonical parent/candidate heads, manifest models and stored bytes. It checks
revision, lineage, retained generations and complete configuration changes.
An unchanged plan has no writable object, release or client-file delta.

Every supplied object is decoded against its descriptor. Digests are unique
across public/private lists; private-role nodes are private writes. The
candidate manifest occurs once among public uploads. Releases are ordered,
unique and disjoint from additions. Newly declared client bytes match their
manifest declarations, while published paths keep their digest and size.
Validation reads source snapshots and immutable bytes without writing.

`checkPrivate` derives effective changes by routing published holders and
resolving complete-set omissions. It allocates IDs against published retention,
independently analyses changed upserts and derives canonical private document,
source-key and final URL-owner roots through the shared tree editor. Root and
registry equality reject validly encoded but forged contributions or holders.
Sparse checks read no stored fragments; verification leaves source state and
preparation counters unchanged. The returned proof includes analyses and tree
deltas for public-tree and interval verification.

`checkPublic` derives the contextual public roots through shared low-level
statistics/value/tree, terms, filters and typed-sort editors. It compares the
canonical expected manifest, including every profile and field total. Complete
configuration changes rebuild from independently assigned IDs and may enumerate
the parent public graph; sparse edits use routed windows without fragment reads.
Its object lists are per-editor deltas, before global sharing reconciliation.

`CheckPlan` runs these stages, combines the per-editor deltas and reconciles
objects shared between source-key and URL-owner roots with bounded presence
probes. It derives interval membership edits, excludes interval bookkeeping
from that membership, and requires exact canonical additions and release sets.
It rechecks the published snapshot even after a verification failure; a changed
source pointer returns `conflict`. Verification performs no source/host writes,
produces no publication receipt and accepts scratch dry-run plans.

`LocalHost` uses the shared rooted `publicfs` writer for immutable uploads,
bounded reads and conditional head replacement. Process and advisory directory
locks serialise competing writers. Failed post-mutation durability steps return
`ErrUncertain`; callers reconcile by reading the head. Complete local exports use
the same writer. Host tests cover competing processes, cancelled lock waits,
immutable retries and injected durability failures.

`Publish` holds the private lock, checks the plan and durable additions, uploads
and reads back dependencies before the manifest, then journals and conditionally
switches the head. `Recover` uses persisted identity without the plan. `Rollback`
revokes verified receipts before restoring the parent. Both reconcile uncertain
responses; foreign heads become blocking conflicts. Private promotion remains a
separate `state.Commit` operation.

Publication and recovery require `Options.Verify`, the native engine callback
that opens and checks changed public contexts. The controller supplies bounded,
validated host reads and checks their durable local bytes. It also validates the
private-tree descriptor delta without fetching equal subtrees. `Options.Smoke`
runs after verification. `VerifyCandidate` implements the native callback: it
opens the explicit hosted manifest, checks candidate/parent models, diffs public
roots and binds additions to candidate parent metadata. Changed posting/member
roots are compared through their owning rows; candidate statistics check IDs and
field lengths. Only replacement fragments and changed client assets are fetched.
Equal subtrees and unchanged fragments are not scanned. An operation-local raw
cache is bounded at 8 MiB; decoded tree state belongs to individual reads. The
callback needs no preparation plan and does not acquire the store lock.

`specs/native.feature` covers native recovery/commit, sparse verification, and
reader expiry through publication and interval GC. Tests check failed-refresh
metadata ownership, refresh-before-read after collection, stale references,
contextual forgeries, configuration/profile transitions and visible-failure
rollback. The protocol suite covers
receipt identity, upload retry, smoke failure, recovery after reopen, guarded
rollback and returned/abrupt durability failures.

`PlanGC` scans interval membership, retained manifest assets and canonical private
filenames. It protects retained and candidate generations and their bookkeeping,
validates retention against snapshot lifetime/cache grace, and returns exact
sorted worklists without source or host writes. `CollectGarbage` reproduces a
fresh plan under lock, owns its worklists, installs target bookkeeping and records
a durable private intent before deletion. Retries require the exact validated
plan and unchanged source/candidate identities, including after partial orphan
deletion. Host deletion precedes private deletion and the private pointer commit.
A pending publication blocks collection; a pre-switch journal is cleared before
GC binds its parent. Completed intents permit idempotent retries. Source interval
bookkeeping remains protected for a subsequent pass.

GC tests compare worklists with complete public/private closure oracles, reject
forged lists, exercise asset expiry and ID reuse, protect pins and candidates,
and interrupt actual returned/abrupt durability boundaries. Reader expiry and
native-engine acceptance require search integration.

```sh
make test-focused TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
```
