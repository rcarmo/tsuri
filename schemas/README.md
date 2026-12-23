# Schemas and codec goldens

Format Major 3 wire schemas are defined in [../docs/spec/TSURI-005-format.md](../docs/spec/TSURI-005-format.md) and verified against independent TypeScript-generated CBOR/gzip and CDC cut vectors (`tools/format-golden/gen.ts` → `testdata/fixtures/format-goldens.json`, `tools/tree-golden/gen.ts` → `testdata/fixtures/tree-cdc.json`).
