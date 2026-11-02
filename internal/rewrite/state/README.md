# Private state

The ID registry implements TSURI-007.5 without scanning live document trees.
Durable pointers, objects, locking and commit/recovery are the remaining M3
work; this package is not yet an integrated state store.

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

```sh
make test-focused TEST_PKGS=./internal/rewrite/state TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/state TEST_RUN=.
```
