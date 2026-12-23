# search

Package `search` implements the Format Major 3 query, snippet and whole-generation verification engine shared by native Go and `core.wasm` (zero `net/http`, `encoding/json` or HTML parser dependencies).

- `Run`, `Engine.Run` and `Engine.RunData` prefetch `Manifest` and requested `ProfileIndex` objects in parallel and execute deduplicated `[]Need` waves with bounded concurrency (`DefaultConcurrency = 16`).
- `QueryCursor` supports `PrefixMode` (`""` / `"explicit"`, `"last"`, `"auto"`, `"all"`), chunked-term score summaries (`SummaryDocs`, `SummaryPrimary`, `SummaryVariant`), full-phrase `SummaryDocs` candidate intersection, `Any`/`All`/`None` filters, facets, numeric/string sorts, zero-fetch canonical-URL tie-breaking (`URLRanks`) and multi-profile normalised score merging (`Request.Profiles`).
- `DataBatchCursor` resolves `PageLeaf` → `Fragment` in parallel waves and computes weighted excerpts, UTF-16 highlight ranges and `#anchor` sub-results.
- `Verify` and `VerifyManifest` audit every reachable tree cut, digest, count and cross-collection invariant in `--index-dir`.
