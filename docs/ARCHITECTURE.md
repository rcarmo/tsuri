# Architecture and vendored integration

Tsuri indexes HTML pages or JSON Lines records into immutable, content-addressed search trees and serves queries in Go or in a browser Web Worker without a search server. Both runtimes execute the same `analysis` and `search` packages over Format Major 3 objects. For measured build, memory, delta and query comparisons against Pagefind v1.5.2, see [decisions/pagefind-comparison.md](decisions/pagefind-comparison.md).

## Package boundaries

The write path and read path share `analysis`, `format` and `tree`, while keeping HTML parsing, filesystem state and OS locks out of the browser WebAssembly binary (`client/go-core`).

| Package | Responsibility | Linked into `core.wasm` |
|---|---|---|
| `analysis` | HTML5 extraction, UAX #29 segmentation, NFC/case/accent folding, English and Portuguese Snowball stemming | Yes (query/text path; `golang.org/x/net/html` stays indexing-only) |
| `format` | Typed deterministic CBOR + gzip envelope codec for Format Major 3 (`Kind` 1..10) and `head.json` | Yes |
| `tree` | Content-defined chunked B-trees (`Cuts`, `BuildStream`, `BuildSplicedStream`, range routing) | Yes |
| `index` | External k-way occurrence sorting, `ProfileIndex` assembly, `TermLeaf` and `PageLeaf` builders | No |
| `state` | Private `.tsuri` directory, binary `ids.bin` quarantine registry, dictionary-coded `records.bin` cache, 3-state journal | No |
| `build` | Streaming per-document change normalisation, clean-leaf reuse and `Prepare` | No |
| `publish` | Single-writer staging into `--index-dir`, batch `fsync`, atomic `head.json` swap and `N`-generation GC | No |
| `search` | `Engine`, parallel-batch cursors (`QueryCursor`, `DataBatchCursor`), `search.Run`, multi-profile merge | Yes |
| `internal/browsercore` | Synchronous step/batch reactor and JSON wire types between `worker.js` and `search` | Yes |
| `client` | Embedded `client/dist` assets, `tsuri-bootstrap-v1` loader and provenance checks | No |
| `web` | Local static preview server and bounded HTTP `Fetcher` | No |

## Format Major 3 layout

A published `--index-dir` contains `head.json`, `manifests/<sha256>.cbor.gz`, `objects/<sha256>.cbor.gz` and `client/<build-id>/*`. Every compressed record starts with `["TSURI", 3, minor, kind, payload]`.

- `head.json` (`Head`, ~620 B) names the top-level `Manifest`, the verified client entry (`client/<16-hex>/tsuri.js`) and `Head.Profiles` (`name`, `path`, `digest`, `size`) so a browser prefetches the active `ProfileIndex` in parallel with `core.wasm`.
- `Manifest` (`KindManifest = 1`, ~210 B) records the format version, analyser, build ID, searchable metadata list and `ProfileRef` descriptors.
- `ProfileIndex` (`KindProfileIndex = 2`, ~54 KiB gzip for 7,000 English pages on `R10k`) holds one language's level-1 tree roots (`Terms`, `Filters`, `Sorts`, `Pages`) plus flat parallel document columns: delta-coded `DocDeltas`, canonical-URL tie-break ranks (`URLRanks`, `0..N-1`) and packed `FieldWords` (`docCount * fieldCount`). BM25 length normalisation and canonical-URL tie-breaking require zero extra fetches.
- `TermLeaf` (`KindTermLeaf = 4`, 20 KiB target, 24 KiB inline posting limit, 64 KiB single-leaf root ceiling) packs `uint8` field indices, front-coded `TermList` keys, hoisted per-term `Surfaces` (`0` = `Term.Key`) and postings without per-posting word counts. Terms that spill into `PostingChunk` (`KindPostingChunk = 5`, 64 KiB target) store compact `(SummaryDocs, SummaryPrimary, SummaryVariant)` arrays on the `Term` so paged unquoted queries score from `TermLeaf` alone and fetch `IDs`-routed `PostingChunk`s only for the returned top-`K` page.
- `PageLeaf` (`KindPageLeaf = 10`, 4 KiB target) maps `DocID` ranges to `Fragment` SHA-256 digests and stored sizes.
- `Fragment` (`KindFragment = 9`, 1 page per object) stores canonical URL, title, display text, `[SpanGaps, SpanLens]` varint token spans, heading anchors and display metadata.

## Single-writer incremental pipeline

`build.Prepare` and `publish.Publish` assume one local writer protected by `internal/dirlock` (`flock`) over both `--state` and `--index-dir`:

1. Site scans and JSONL streams yield one document at a time. Each document's fingerprint is compared against the parent `records.bin` cache (`TSRC\x03\x01`, gzip-6 with per-stream token/key dictionaries). Unchanged documents skip HTML parsing, word segmentation, stemming and fragment encoding; if every input is unchanged and `--complete` removes nothing, `Prepare` short-circuits with zero writes.
2. Changed documents emit new `Fragment`s and compact per-field term contributions. `state.Registry` (`ids.bin`) assigns stable `uint32` document IDs while quarantining deleted IDs referenced by retained manifests.
3. For incremental updates, `mergeParentProfileTerms` and `tree.BuildSplicedStream` splice dirty keys against the parent `Terms` tree in `--index-dir`. Clean leaves that overlap zero dirty keys and stay outside CDC cut windows reuse their existing descriptors without reading, decompressing or re-encoding their bytes (`tsuri check --deep` rebuilds from scratch without clean-leaf reuse and verifies digest identity).
4. `publish.Publish` writes missing objects under `--index-dir`, `fsync`s files and parent directories, advances the 3-state journal (`prepared` -> `objects-written` -> `head-replaced`) and atomically renames `head.json`. `publish.GC` walks the last `Keep` manifests (default 2) and deletes unreferenced objects.

## Query execution and browser worker

`search.QueryCursor` and `search.DataBatchCursor` emit deduplicated `[]Need` slices at each dependency wave:

- Native Go callers use `search.Run(ctx, fetch, req)` or `engine.Run(ctx, req)`, which prefetches `Manifest` and requested `ProfileIndex` objects in parallel and resolves each `[]Need` wave with bounded concurrency (default 8).
- Equal BM25 scores and equal sort keys break deterministically by profile request order, then canonical URL (`ProfileIndex.URLRanks`), then `DocID`.
- Multi-profile requests (`Request.Profiles: []string{"en", "pt"}`) load each profile's `ProfileIndex` in parallel, rank within each profile's BM25 statistics and merge results by normalised score (`score / profileMaxScore`) alongside summed facet counts.
- In the browser, `core.wasm` is compiled with TinyGo 0.45.0 (`-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap`) and Binaryen 134 (`wasm-opt -Oz --converge`). `client/src/wasm_exec.js` (~1.5 KiB gzip) provides a synchronous WASI Preview 1 shim with zero `poll_oneoff` or JSPI imports, running identically in Chromium, Firefox and WebKit without `Cross-Origin-Opener-Policy` or `Cross-Origin-Embedder-Policy` headers. `tsuri.js` coalesces concurrent `result.data()` calls across a microtask into one `dataBatch` Worker request.

## Dependency and licence inventory

`go.mod` declares four direct modules; `CGO_ENABLED=0` holds across all builds.

| Dependency | Version | Scope | Licence | Purpose |
|---|---|---|---|---|
| `internal/grapheme` (adapted from `github.com/rivo/uniseg` `v0.4.7`) | `v0.4.7` | Runtime (CLI, Go embed, `core.wasm`; upstream module retained as test oracle) | MIT | Packed `uint64` UAX #29 extended grapheme clustering |
| `golang.org/x/text` | `v0.45.0` | Runtime (CLI, Go embed, `core.wasm`) | BSD-3-Clause | Unicode NFC normalisation (`unicode/norm`) |
| `golang.org/x/net` | `v0.65.0` | Runtime (CLI / indexing only; excluded from `core.wasm`) | BSD-3-Clause | HTML5 tokeniser and parser (`golang.org/x/net/html`) |
| Snowball stemmers (`internal/stem`) | `v3.0.0` | Generated source in tree (CLI, Go embed, `core.wasm`) | BSD-3-Clause | English and Portuguese stemmers (`internal/stem/COPYING.snowball`) |
| `github.com/cucumber/godog` (+ 7 indirects) | `v0.16.0` | Test only (`tests/*`) | MIT / BSD-3-Clause / MPL-2.0 (`hashicorp/*` in test-only `go-memdb`) | Gherkin scenario runner; never imported by library, CLI or WASM packages |
| Go standard library | `go1.27.5` | Build and runtime | BSD-3-Clause | Compiler and standard packages (`GOEXPERIMENT=nojsonv2` on WASM) |
| TinyGo / LLVM / Binaryen (`wasm-opt`) | `0.45.0` / `22.1.4` / `134` | Maintainer `make client` build only | BSD-3-Clause / Apache-2.0 WITH LLVM-exception / Apache-2.0 | Compiles and optimises committed `client/dist/core.wasm` |

## Sashimi vendoring and deployment

Sashimi imports `github.com/rcarmo/tsuri` via `go mod vendor`. Because `client/dist` is committed in the repository, Sashimi builds with standard Go (`CGO_ENABLED=0`) and requires neither TinyGo, Binaryen nor Bun.

### Updating the vendored module in Sashimi

1. Confirm Tsuri `master` has committed both source changes and any regenerated `client/dist` assets, and has passed `make verify` and `make check-browser`.
2. In the Sashimi checkout, pull the target Tsuri commit and refresh `vendor/`:
   ```sh
   GOPRIVATE=github.com/rcarmo/tsuri go get github.com/rcarmo/tsuri@<commit-sha>
   go mod tidy
   go mod vendor
   ```
   `go mod vendor` copies only packages reachable from Sashimi's imports (`analysis`, `build`, `client`, `format`, `index`, `publish`, `search`, `state`, `tree`, `web`); `tests/*` and `godog` are excluded automatically.

### Configuring `--index-dir` and `Options.IndexDir`

Tsuri requires an explicit index directory and sets no default output path:

- CLI: pass both `--state <private-dir>` and `--index-dir <public-search-dir>` (for example `--state /var/lib/sashimi/tsuri-state --index-dir /var/www/site/search`). Keep `--state` outside every HTTP-served root.
- Go API: set `publish.Options{StateDir: stateDir, IndexDir: indexDir, Keep: 2}` and `build.Options{IndexDir: indexDir, Client: clientFiles}`. All URLs inside `head.json` and `Manifest` are relative to `IndexDir`, so the directory can be mounted at any URL prefix (such as `/search/`).
- Browser page integration: embed `client.Bootstrap()` inline and call:
  ```js
  const tsuri = await TsuriBootstrap.load({
    head: '/search/head.json',
    trustedOrigin: location.origin,
    trustedPrefix: '/search/client/',
  });
  const res = await tsuri.search(query, { profiles: ['en', 'pt'], prefix: 'auto', page: { limit: 10 } });
  const snippets = await Promise.all(res.results.map(r => r.data()));
  ```
- Native Go search: call `search.Run(ctx, search.NewDirFetcher(indexDir), search.Request{Text: q, Profiles: []string{"en", "pt"}, Page: &search.Page{Limit: 10}})`, or hold a long-lived `*search.Engine` opened with `search.Open` and call `engine.Refresh(ctx)` after local publications.

### Two-pass `rsync --delete-after` publication to a remote static host

Content-addressed files under `objects/`, `manifests/` and `client/` are immutable, while `head.json` switches readers to the new generation. Sync `--index-dir` to a remote static host in two passes so concurrent readers never observe a `head.json` referencing missing objects, and obsolete files are removed only after the new `head.json` is live:

```sh
# 1. Update local index and prune generations older than the last 2 manifests.
tsuri update --state /var/lib/sashimi/tsuri-state --index-dir /var/www/site/search \
  --site /var/www/site --complete --lineage sashimi
tsuri gc --state /var/lib/sashimi/tsuri-state --index-dir /var/www/site/search --keep 2 --apply

# 2. Pass 1: upload new immutable objects, manifests and client assets without deleting old ones.
rsync -a --exclude='/head.json' /var/www/site/search/ deploy@static-host:/srv/http/site/search/

# 3. Pass 2: atomically replace head.json and delete unreferenced objects after transfer completes.
rsync -a --delay-updates --delete-after /var/www/site/search/ deploy@static-host:/srv/http/site/search/
```

Serve `objects/`, `manifests/` and `client/` with `Cache-Control: public, max-age=31536000, immutable`, and serve `head.json` with `Cache-Control: no-cache` (or short `max-age` with revalidation). Do not add `Content-Encoding: gzip` to `.cbor.gz` responses unless the server decompresses on the fly; Tsuri verifies the compressed SHA-256 digest of the stored `.cbor.gz` bytes directly.
