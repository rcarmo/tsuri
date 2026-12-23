# Tsuri specification

Tsuri (釣り, “fishing”) is a pure-Go (`CGO_ENABLED=0`) static-site search library, CLI and WebAssembly browser client (`github.com/rcarmo/tsuri`). It compiles HTML pages or JSON Lines records into content-addressed Format Major 3 B-tree objects served from any static filesystem or HTTP host without a query server.

## 1. System decisions

| Area | Contract |
|---|---|
| Module and build | Module path `github.com/rcarmo/tsuri`, `go 1.27.5`, `CGO_ENABLED=0`; no Rust, Node or external subprocesses during indexing. |
| Surfaces | Public Go packages (`analysis`, `format`, `tree`, `index`, `state`, `build`, `publish`, `search`, `client`, `web`), standalone CLI (`cmd/tsuri`), headless JS loader (`TsuriBootstrap.load`) and `<tsuri-search>` Web Component. |
| Index layout | Format Major 3 (`["tsuri", 3, 0, kind, payload]`): `head.json`, top-level `Manifest`, per-language `ProfileIndex` (`DocDeltas`, `URLRanks`, `FieldWords`, level-1 roots), `TermLeaf`, `PostingChunk`, `FilterLeaf`, `MemberChunk`, `SortLeaf`, `PageLeaf` and `Fragment`. |
| Incremental writer | Single local writer serialised by `flock` (`internal/dirlock`) over `--state` and `--index-dir`, reusing cached per-document records (`.tsuri/records.bin`) and clean parent B-tree leaves (`tree.BuildSplicedStream`) with byte-identical output to an uncached full rebuild (`tsuri check --deep`). |
| Live-only deletion | Published generations hold only live documents: no tombstones, deletion logs or empty leaves. Released `uint32` document IDs stay quarantined in `.tsuri/ids.bin` while any retained manifest references them. |
| Browser runtime | TinyGo 0.45.0 (`go1.27.5`, `-scheduler=none`) + Binaryen 134 synchronous WASI Preview 1 Web Worker (`362.1 KiB` gzip-9 client bundle) running across Chromium, Firefox and WebKit without JSPI or `COOP`/`COEP` headers. |
| Publication and sync | Local 3-state journal (`prepared` → `objects-written` → `head-replaced`), atomic `head.json` rename, `--keep N` manifest GC (default 2) and external two-pass `rsync --delete-after` mirroring. |

## 2. Detailed requirement groups

- [TSURI-001: CLI, directory scanning and export](spec/TSURI-001-cli.md)
- [TSURI-002: HTML extraction](spec/TSURI-002-extraction.md)
- [TSURI-003 & TSURI-004: Linguistic analysis, Snowball stemmers and CJK segmentation](spec/TSURI-003-analysis.md)
- [TSURI-005: Format Major 3 record codec](spec/TSURI-005-format.md)
- [TSURI-006: Content-defined chunked trees, `ProfileIndex` and BM25 ranking](spec/TSURI-006-index.md)
- [TSURI-007: Private `.tsuri` store, incremental preparation and local publication](spec/TSURI-007-incremental.md)
- [TSURI-008: Live-only deletion, ID quarantine and manifest GC](spec/TSURI-008-deletion.md)
- [TSURI-009: Query syntax, `PrefixMode`, phrases, filters, sorts, URL tie-breaking and multi-profile merge](spec/TSURI-009-query.md)
- [TSURI-012: Browser bootstrap, `<tsuri-search>` Web Component and synchronous WASI worker](spec/TSURI-012-browser.md)
- [TSURI-014: Clean-revision release verification](spec/TSURI-014-release-evidence.md)

## 3. Acceptance gates and budgets

Ratified `R10k` (`10,000` pages × `~2,000` source words) build, memory, storage, cold-transfer and browser budgets are defined in [decisions/resource-budgets.md](decisions/resource-budgets.md).

- `make check`: formatting, `go vet`, `spec-check`, harness checks and `-short` unit tests (`< 3 min` on 2 cores).
- `make test-full`: full unit, property, crash/fault-injection, two-pass sync and corpus suites across all packages.
- `make check-browser`: client provenance, `<tsuri-search>` UI component and search/highlight/fault suites across Chromium, Firefox and WebKit.
- `make verify`: executes all suites on a clean git tree, writes `RELEASE_REPORT` (`tsuri-release-report-v2`) and validates all 34 standalone scenarios with `cmd/release-check`.
