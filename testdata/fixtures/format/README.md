# Format goldens

The 95 cases are written by `bun tools/format-golden/gen.ts testdata/fixtures/format`, which has its own CBOR encoder and does not use the Go codec. Cases and expected failure codes follow [TSURI-005](../../../docs/spec/TSURI-005-format.md). Do not regenerate them from the Go encoder.
