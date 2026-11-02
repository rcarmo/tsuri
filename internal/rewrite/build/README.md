# Prepare

`Normalise` and `Fingerprint` implement the input contracts in
[TSURI-007](../../../docs/spec/TSURI-007-incremental.md#prepare-inputs-and-fingerprints).

- Changes are last-wins, byte ordered and independently owned. Only winning
  document payloads are validated; ambiguous changes and invalid source keys
  are rejected before last-wins selection.
- Metadata is in `Document.Extraction.Fields`. Filters are sorted sets.
- Fingerprints bind analyser/configuration, URL, title, extraction and all
  metadata. They exclude source identity and use canonical CBOR arrays without
  an object envelope. Nil and empty collections encode identically.
- Validation here covers input identity, configuration and UTF-8. Typed public
  record validation belongs to the collection builder and format codec.
- These functions perform no term analysis, store reads, writes or remote I/O.

The input scenarios cover these primitives only, not full SC-008 no-op,
SC-011 incremental equivalence, or SC-026 generation/query acceptance.

```sh
make test-focused TEST_PKGS='./internal/rewrite/build ./analysis' TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS='./internal/rewrite/build ./analysis' TEST_RUN=.
```

`composeProfiles` is the pure public-collection stage of Prepare. It consumes
assigned effective changes, analyses each upsert once, edits statistics and
values directly through the shared tree, and composes the terms, filters and
sort editors. It derives checked profile/field totals, omits empty profiles,
checks live sort types across profiles and returns owned private contribution
records. Its global object delta cancels objects released and reintroduced by a
profile move. It performs no filesystem writes.

Profile composition is tested against complete generations, including exact
object bytes/releases, missing and zero-length fields, profile moves and empty
generations. Identity, ownership, malformed previous contributions, cancellation
and fetch failures have separate tests. The 10,000-document fixture changes one
document, fetches no fragments and emits five objects. It reads three distinct
posting chunks out of 17 (four posting fetches); all collections together make
23 fetches for 16 distinct objects. This measures public composition, not the
complete Prepare controller or full SC-073 acceptance.

## Stored candidates

`Prepare(ctx, store, changes, options)` routes private source keys and document
records, skips equal fingerprints, assigns IDs against published retention,
validates final URL ownership and composes the public profiles. Complete input
removes omitted holders; a changed configuration requires complete input and
rebuilds all public collections. An empty generation is valid.

Prepare updates docs, source keys, URL owners and revision intervals, installs
immutable objects and replaces `candidate.json`. It does not change the
published pointer or create a publication journal. An unchanged plan is
returned before revision allocation and writes no payload, including at the
maximum revision. A safe prepared journal is abandoned only for a fully
validated effective replacement; unresolved publication phases block Prepare.

Keys and URL owners can share objects. Per-root replacements are reconciled
against the other candidate root before global release. Additions are also
checked against the other parent root. A shared object keeps its open interval
until both roots stop referencing it. Interval bookkeeping is excluded from
its own membership ledger.

`Options.Client` is optional. Nil inherits declarations and the optional entry;
a supplied bundle replaces them. An empty entry selects library mode even with
assets. Published paths cannot acquire different bytes. The plan snapshots
only newly declared client files; inherited bytes are supplied separately when
materialising local output. Parent head identity is reconstructed from the
manifest declarations and stored canonical head hash.

`Plan.Reader()` overlays public/private additions on immutable source objects.
`Plan.Output(ctx, assets)` loads the complete public closure on demand and
returns an owned `index.Output`. Ordinary preparation does not walk that closure.
The caller verifies the delta against the plan's parent before publication.

Dry runs require an explicit scratch directory, disjoint from source and public
output after symlink resolution. They read source snapshots without locking or
settling it and store only the scratch candidate. A changed source pointer or
blocking publication journal invalidates the snapshot. The scratch candidate
may reference unchanged source objects; it is not an independent commit store.
Concurrent GC isolation is not provided by this optimistic snapshot.

Counters record actual successful fetches, completed leaf encodings, installed
immutable files and candidate JSON bytes. Existing identical files count zero
writes. The 10,000-document whole-Prepare test loads and analyses one holder,
reads no fragment, performs 134 source fetches, emits six public and 17 private
objects, releases 23 objects and completes 51 leaf encodings. Its installed
payload and pointer bytes total 155,164. Filesystem changes and complete public
and private roots are checked independently after the measured operation.
Delta-verifier rejection cases belong to `publish.CheckPlan`.
