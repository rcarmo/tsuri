# Publication plan envelopes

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

Exact global object deltas and interval membership require further verification
before publication can start.

```sh
make test-focused TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
```
