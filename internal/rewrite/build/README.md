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

Remaining M4 work:
- parent/head reconstruction, ID assignment and stored-candidate Prepare;
- private docs/keys/URLs roots, interval updates and preparation counters;
- complete-input/configuration handling, scratch-only dry runs and unchanged plans;
- end-to-end `Output.Write` and bounded whole-Prepare acceptance.
