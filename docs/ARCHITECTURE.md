# Architecture

Tsuri compiles HTML pages or JSON Lines records into immutable, content-addressed search trees and runs queries in native Go or in a browser Web Worker without a search server. Both runtimes share the `analysis`, `format`, `tree` and `search` packages over Format Major 3 objects.

![Tsuri indexing and query flow](images/architecture.svg)

## Package boundaries

| Package | Responsibility | Linked into `core.wasm` |
|---|---|---|
| `analysis` | HTML5 extraction, 11 Snowball v3.0.0 stemmers, zero-dictionary CJK character segmentation, NFC/diacritic folding and UAX #29 emoji clustering | Yes (query/text path; `golang.org/x/net/html` stays indexing-only) |
| `format` | Typed deterministic CBOR + gzip envelope codec for Format Major 3 (`Kind` 1..10) and `head.json` | Yes |
| `tree` | Content-defined chunked B-trees (`Cuts`, `BuildStream`, `BuildSplicedStream`, range routing and verification) | Yes |
| `index` | External k-way occurrence sorting, `ProfileIndex` assembly, `TermLeaf`, `FilterLeaf`, `SortLeaf` and `PageLeaf` builders | No |
| `state` | Private `.tsuri` directory, binary `ids.bin` quarantine registry, dictionary-coded `records.bin` cache (`FieldKeyPacker`) and 3-state journal | No |
| `build` | Streaming per-document change normalisation, clean-leaf reuse, `PrepareStream` and `VerifyDeep` | No |
| `publish` | Bounded 4 MiB batch staging into `--index-dir`, `fsync` barriers, atomic `head.json` swap and `N`-generation manifest GC | No |
| `search` | `Engine`, parallel-batch cursors (`QueryCursor`, `DataBatchCursor`), `search.Run`, `PrefixMode` and multi-profile merge | Yes |
| `internal/browsercore` | Synchronous step/batch WASI reactor and reflection-free JSON wire codec (`internal/jsonwire`) | Yes |
| `client` | Embedded `client/dist` assets, `tsuri-bootstrap-v1` loader, `<tsuri-search>` Web Component (`client.UI()`) and provenance checks | No |
| `web` | Local static preview server and bounded HTTP `Fetcher` | No |

## Format Major 3 object graph

A published `--index-dir` holds `head.json`, `manifests/<sha256>.cbor.gz`, `objects/<sha256>.cbor.gz` and `client/<build-id>/*`. Every compressed record uses a single gzip member containing deterministic CBOR `["tsuri", 3, minor, kind, payload]`.

![Format Major 3 public object graph](images/format-major-3.svg)

- `head.json` (~640 B) names the top-level `Manifest`, the verified client entry (`client/<16-hex>/tsuri.js`) and `Head.Profiles` (`name`, `path`, `digest`, `size`) so `bootstrap.js` prefetches `core.wasm`, `worker.js`, `wasm_exec.js`, `Manifest` and the active `ProfileIndex` in one parallel HTTP wave (`[1, 6]`).
- `Manifest` (`KindManifest = 1`, ~200 B) records the format version, analyser, ranking version, client asset descriptors and `ProfileRef` list.
- `ProfileIndex` (`KindProfileIndex = 2`, 54.1 KiB gzip for 7,062 English pages on `R10k`) holds one language's B-tree roots (`Terms`, `Filters`, `Sorts`, `Pages`) and three parallel document columns: delta-coded `DocDeltas`, canonical-URL tie-break ranks (`URLRanks`, `0..N-1`) and dense `FieldWords` (`docCount * fieldCount`). BM25 length lookup and canonical-URL tie-breaking need zero extra fetches.
- `TermLeaf` (`KindTermLeaf = 4`, 20 KiB target, 24 KiB inline posting limit, 64 KiB single-leaf root ceiling) packs `uint8` field indices, UTF-8 rune-aligned front-coded `TermList` keys, hoisted per-term `Surfaces` (`0` = `Term.Key`) and postings without per-posting word counts. Terms exceeding `InlineLimit` spill into `PostingChunk` (`KindPostingChunk = 5`, 64 KiB target) and keep `(SummaryDocs, SummaryPrimary, SummaryVariant)` arrays on the `Term` so unquoted paged queries score from `TermLeaf` alone and fetch `IDs`-routed `PostingChunk`s only for the winning top-`K` hits.
- `FilterLeaf` (`KindFilterLeaf = 6`), `MemberChunk` (`KindMemberChunk = 7`) and `SortLeaf` (`KindSortLeaf = 8`, 64 KiB targets) store filter bitsets or deltas and typed numeric or string sort keys.
- `PageLeaf` (`KindPageLeaf = 10`, 4 KiB target) maps `DocID` ranges to 32-byte `Fragment` SHA-256 digests and byte lengths. Queries never read `PageLeaf`s; snippet requests (`result.data()`) route only the leaves covering displayed hits.
- `Fragment` (`KindFragment = 9`, one page per object) stores the canonical URL, title, display text, `[SpanGaps, SpanLens]` varint token spans, heading anchors and display metadata.

## Single-writer incremental pipeline

`build.PrepareStream` and `publish.Publish` serialise local mutations through `internal/dirlock` (`flock`) over both `--state` and `--index-dir`:

1. Site scans and JSONL streams yield one document at a time. Each document's fingerprint is checked against `.tsuri/records.bin` (`TSRC\x03\x01`, deflate-compressed with a front-coded term dictionary). Unchanged documents skip HTML parsing, word analysis and fragment encoding; when nothing changed, `PrepareStream` exits with zero writes.
2. Changed documents emit new `Fragment`s and interned varint-packed `FieldKeys` (`state.FieldKeyPacker`). `candidate.records.bin` streams to scratch and drops `FieldKeys` from RAM before external k-way term sorting starts, keeping `R10k` full-build peak RSS at 109.0 MiB.
3. `state.Registry` (`ids.bin`) assigns deterministic `uint32` document IDs while quarantining deleted IDs referenced by retained manifests.
4. On incremental updates, `mergeParentProfileTerms` and `tree.BuildSplicedStream` splice dirty keys against the parent `Terms` tree in `--index-dir`. Clean leaves that overlap zero dirty keys and sit outside CDC cut windows reuse their existing descriptors without reading or re-compressing their bytes (`tsuri check --deep` rebuilds without clean-leaf reuse and checks byte identity).
5. `publish.Publish` links staged objects into `--index-dir` in 4 MiB batches, `fsync`s files and directories, advances `.tsuri/journal.json` (`prepared` → `objects-written` → `head-replaced`) and atomically renames `head.json`. `publish.GC` retains the newest `Keep` manifests (default 2) and deletes unreferenced objects.

## Query execution and synchronous WASI worker

`search.QueryCursor` and `search.DataBatchCursor` emit deduplicated `[]Need` waves:

- Native Go callers use `search.Run(ctx, fetch, req)` or `engine.Run(ctx, req)`, resolving each `[]Need` wave with bounded concurrency (default 16).
- Multi-word phrases defer chunked and high-DF words until all phrase words' `TermLeaf`s are read, intersecting `SummaryDocs` across the full phrase before opening `IDs`-routed `PostingChunk`s.
- Equal BM25 scores and equal sort keys break ties by profile request order, then canonical URL (`ProfileIndex.URLRanks`), then ascending `DocID`.
- Multi-profile requests (`Request.Profiles`) load each profile's `ProfileIndex` in parallel, rank within each profile's BM25 statistics and merge results by normalised score (`score / profileMaxScore`) alongside summed facet counts.
- `core.wasm` compiles with TinyGo 0.45.0 (`go1.27.5`, `GOEXPERIMENT=nojsonv2`, `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap`) and Binaryen 134 (`wasm-opt -Oz --converge`), using `internal/jsonwire`, `internal/grapheme` and 4,096-position result slabs so `encoding/json` and multi-spec Unicode tables stay out of the `362.1 KiB` gzip-9 client bundle.

For measured build, memory and browser waterfall comparisons against Pagefind v1.5.2, see [decisions/pagefind-comparison.md](decisions/pagefind-comparison.md) and [decisions/browser-performance-comparison.md](decisions/browser-performance-comparison.md).

## Dependency and licence inventory

| Dependency | Version | Scope | Licence | Purpose |
|---|---|---|---|---|
| `golang.org/x/text` | `v0.45.0` | Runtime (CLI, Go API, `core.wasm`) | BSD-3-Clause | Unicode NFC/NFD normalisation (`unicode/norm`) |
| `golang.org/x/net` | `v0.65.0` | Runtime (CLI / HTML indexing only; excluded from `core.wasm`) | BSD-3-Clause | HTML5 tokeniser and parser (`golang.org/x/net/html`) |
| Snowball stemmers (`internal/stem`) | `v3.0.0` | Generated source in tree (`en`, `pt`, `de`, `es`, `fr`, `it`, `nl`, `sv`, `no`, `da`, `fi`) | BSD-3-Clause | Pure-Go stemmers (`internal/stem/COPYING.snowball`) |
| `internal/grapheme` (from `github.com/rivo/uniseg`) | `v0.4.7` | Adapted source in tree (upstream module kept as test oracle) | MIT | Packed `uint64` UAX #29 extended grapheme clustering (`internal/grapheme/LICENSE.txt`) |
| `github.com/cucumber/godog` (+ 7 indirects) | `v0.16.0` | Test only (`tests/*`) | MIT / BSD-3-Clause / MPL-2.0 | Gherkin scenario runner; excluded from library, CLI and WASM builds |
| Go standard library | `go1.27.5` | Build and runtime | BSD-3-Clause | Compiler and standard packages |
| TinyGo / LLVM / Binaryen (`wasm-opt`) | `0.45.0` / `22.1.4` / `134` | Maintainer `make client` build only | BSD-3-Clause / Apache-2.0 WITH LLVM-exception / Apache-2.0 | Compiles and optimises committed `client/dist/core.wasm` |
