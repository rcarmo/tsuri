# Content-defined trees

`tree` implements the shared TSURI-006 layout for all ten collection roles.
It imports only the replacement object codec and the CBOR library.

- `Collection.Item` validates a typed row and owns its absolute-ID CBOR bytes.
  `Item.CBOR` and `Item.Aggregate` return copies. `Collection.Value` returns
  a decoded, caller-owned row.
- `Build` emits deterministic leaves and nodes until the complete embedded
  root tuple fits 4 KiB. Chunk sizes use canonical item bytes; emitted ID
  leaves use an absolute first ID followed by deltas.
- `Lookup` follows one route. Gaps between entries are absent without a leaf
  fetch. `Walk` starts at an inclusive lower bound and can stop in its current
  chunk; it does not retain prior decoded leaves.
- `Edit` re-chunks affected windows, including a predecessor and next-item
  look-ahead. It propagates changed entries upwards, grows or collapses the
  root, and returns only the closure additions and removals.
- `Diff` compares descriptors at equal heights before expanding changed
  nodes. It skips shared subtrees and never decodes a leaf.
- `Verify` checks every parent/child range, count, aggregate and context, then
  compares the root with a canonical full build. Cross-collection checks
  belong to the index/search verifier.
- `VerifyCanonical` streams row and entry sizes through the canonical cut
  rules at every level, including maximum-size lookahead and minimal root
  height. It visits owned rows and retains route metadata and one leaf rather
  than rebuilding the encoded closure.
- `CheckRoot` and `CheckKey` validate reader metadata before a fetch.
  `CheckChild` validates an immutable decoded child against its parent range,
  count, aggregate, level and collection context. It shares leaf and node
  checks with the native loader; it does not fetch or admit cached objects.
- `Totals` reads checked root counts and aggregates without fetching.
- `Describe` derives one object's checked range, count, aggregate and level
  with one fetch and no child traversal. It supplies metadata for presence probes.
- `HasReference` follows one metadata route to a known object level. It
  compares the digest and full entry metadata without fetching a leaf. This
  distinguishes an object replaced in one private lookup root from an object
  still shared by another root.
- `Observe` attaches synchronous per-context callbacks for successful fetches
  and completed leaf encodings. Repeated fetches and hash-identical or
  discarded re-cuts count; cached nodes do not. Nodes, fragments and manifests
  are not leaf encodings. A child observer does not alter its parent. Callers
  sharing a context across goroutines must supply concurrency-safe callbacks.

`Build`, `Edit` and `Lookup` return no partial result after a failure. `Walk`
may have called its visitor before failing; callers must not publish
accumulated rows until it succeeds. Fetchers receive the whole descriptor,
including its stored-byte limit. The request-local loader
rejects conflicting descriptors for one digest. It retains route nodes but
not decoded leaf records; no cache survives an operation. Observer callbacks
report completed work even when the surrounding operation later fails.

## Verification

```sh
make test-focused TEST_PKGS=./internal/rewrite/tree TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/tree TEST_RUN=.
```

`specs/tree.feature` runs the strict SC-070/071 driver. Tests cover all roles,
absolute/delta conversion, aggregates, variable-size edits, sparse edit
windows, root collapse, exact closure deltas, streaming and concurrent use.
The independent Bun generator `tools/tree-golden/gen.ts` supplies the frozen
role/level/key hash and boundary fixtures.
