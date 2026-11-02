# Private state

This staged package owns the private file store and ID registry. It uses the
replacement codec and tree packages; publication and application integration
are separate phases.

## Durable store

- `Open` resolves store and output paths without creating files. `Dir` and
  `OutputDir` expose those resolved paths for scratch separation checks. The paths
  must be disjoint, including after symlink resolution. Read-only `Root`,
  `Candidate` and `Journal` snapshots do not settle or create a store.
- `WithLock` shares an in-process queue and an OS directory lock, runs
  `Settle`, checks cancellation, then calls the operation. `Locked` is confined
  to that callback and expires on return, including panic. Directory mutation
  requires `flock` support; other targets return `invalid_plan`. Execution has
  been tested on Linux, not on the other supported Unix targets.
- Pointers and journals have 4 MiB and 64 KiB limits. JSON rejects unknown,
  duplicate and null required properties. Private roots use compact tuples
  and the tree's embedded-root limit. Configuration, roles, counts, retention
  order and UTC dates are checked before writing and after decoding.
- Pointer writes sync a temporary file, rename it and sync the directory.
  Objects are installed with a no-replace hard link and verified on reuse.
  Reuse syncs the object directory before trusting its entry. `ObjectWrites`
  returns an owned digest/size snapshot of files installed in the locked
  operation, including a linked file followed by a returned error. Identical
  existing files and failed pre-link attempts do not count. The method
  is available only while the lock is active and excludes temporary and
  pointer files.
  Reads are bounded and confined with `os.Root`; object digests, sizes and
  codec validity are checked before returning caller-owned bytes.
- `RecordVerified` derives retention from the published parent and receipt,
  writes the final candidate, then binds a verified journal to its exact
  bytes. Candidate content identity excludes the retention amendment.
- `Commit` checks the receipt, journal, candidate and exact published parent,
  promotes candidate to root and clears the journal. `Settle` finishes only
  an already-promoted, exactly bound root; it never promotes an unverified
  candidate. Receipts are controller-supplied evidence, not authentication.
- `CheckReady` blocks unresolved publication; `Discard` abandons only
  pre-switch work. The publication controller may `ClearJournal` after host
  reconciliation. GC must invalidate a pre-switch journal before changing
  its parent pointer, and cannot collect during an unresolved switch.

Private docs, source keys, URL owners and intervals use the shared tree engine.
Source-key and URL-owner roots both use the keys role and key-row encoding;
they have separate roots, not a shared string namespace. Pointer live counts
match across docs/keys/urls, and candidate content identity binds all three.
Retained seven-field generation tuples bind each URL root alongside docs and
source keys. These lookup routes permit bounded URL collision checks without
reading unchanged documents. Contribution keys survive storage; private
document records do not persist extraction text.

## ID registry

The registry implements TSURI-007.5 without scanning live document trees.

- `Release` records removals by ID and release revision. The caller supplies
  normalised removals: a last-wins upsert is not also a removal.
- `Allocate` needs only IDs routed for incoming live keys and the current
  published pointer's retained revision set, not a projected GC result.
- Protected returning holders are reserved first. Other unknown keys are
  sorted by bytes and receive the lowest available ID, then `next`.
- Free release rows stay recorded until allocation. They may name a source
  key that later lived under another ID; only a still-protected row restores
  its holder. More than one protected row for one key is corrupt state.
- `next == 2^32` is the sequential-exhaustion sentinel. Both the ID registry
  and revision JSON use exact unsigned integers, not floating-point values.
- Every result owns its release slice. Exhaustion returns no partial registry
  or assignment. Durable registry JSON rejects duplicate/unknown properties,
  null fields, invalid tuples and out-of-range IDs.

Strict SC-075 scenarios and a 2,000-generation map-based oracle cover retained
holders, repeated key lifetimes, lowest-free allocation and exhaustion.
The staged SC-074 store scenarios cover immutable writes, bounded decoding,
locking, cancellation and verified promotion. Fault tests inject returned
errors and abrupt subprocess exits at verification/commit durability points;
they do not establish the remote publication protocol's acceptance.

```sh
make test-focused TEST_PKGS=./internal/rewrite/state TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/state TEST_RUN=.
```
