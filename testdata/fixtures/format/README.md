# Format goldens

Written by `bun tools/format-golden/gen.ts testdata/fixtures/format`, which has its own CBOR encoder and does not use Tsuri's Go code. Cases and expected failure codes are described in [TSURI-005-format.md](../../../docs/spec/TSURI-005-format.md#acceptance). Do not regenerate them from the Go encoder.
