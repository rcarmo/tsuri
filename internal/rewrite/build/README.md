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

The staged scenarios cover these primitives only, not full SC-008 no-op,
SC-011 incremental equivalence, or SC-026 generation/query acceptance.

```sh
make test-focused TEST_PKGS='./internal/rewrite/build ./analysis' TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS='./internal/rewrite/build ./analysis' TEST_RUN=.
```

Remaining M4 work: collection/fragment/manifest assembly on shared trees,
Prepare with stored candidates, bounded edits/counters, private contribution
records and intervals, scratch-only dry runs, unchanged plans and `Output.Write`.
