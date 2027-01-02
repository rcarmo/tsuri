# Tsuri 釣り

![Tsuri](docs/icon-256.png)

Tsuri (釣り, "fishing") is a static-site search indexer, Go library and WebAssembly browser client. It compiles HTML pages or JSON Lines records into immutable, SHA-256-addressed B-tree chunks that can be served from any static filesystem, object store or CDN without a search server. Native Go programs and browser Web Workers run the same query, BM25F ranking and excerpt code (`CGO_ENABLED=0`).

![Tsuri indexing and query flow](docs/images/architecture.svg)

## Why Tsuri

Static-site search tools that load every page into memory and slice word chunks by cumulative token count work well on small sites. On multi-thousand-page archives, full in-memory indexing reaches gigabyte memory peaks, and a three-word edit near the start of the alphabet shifts chunk cut points across almost every index file on the next deploy.

Tsuri uses content-defined chunked B-trees (Format Major 3) and a private per-document fingerprint cache to keep builds bounded and incremental:

- Indexing streams one document at a time into an external k-way merge. Indexing 10,000 pages (19.88M words, 173 MB HTML) peaks at 109.0 MiB process RSS on two cores.
- Unchanged pages skip HTML parsing, stemming and fragment compression. Clean parent B-tree leaves outside changed key ranges are spliced by descriptor without reading or re-compressing their bytes (`tsuri check --deep` verifies byte identity against a full rebuild).
- On the 10,000-page benchmark, a one-page typo edit finishes in 5.85 s and writes 8 files (112.6 KB, 0.07% of the public index). A no-op run finishes in 0.82 s and writes zero bytes.
- Local publication updates `head.json` atomically and retains the last `N` manifests (default 2), so a two-pass `rsync --delete-after` deploy never exposes missing chunks to open browser tabs.
- The codebase is pure Go (`CGO_ENABLED=0`) with two runtime external modules (`golang.org/x/net` for HTML5 parsing and `golang.org/x/text` for Unicode normalisation). Committed WebAssembly assets (`362.1 KiB` gzip-9 total) run synchronously in a standard Web Worker across Chromium, Firefox and Safari/WebKit without JSPI or `COOP`/`COEP` headers.

### Trade-offs and limits

- Cold full-build speed and bundle size: on small sites rebuilt from scratch on every deploy, Pagefind's in-memory Rust CLI finishes faster (5.4 s on 2,500 pages) and ships a smaller browser payload (155 KiB gzip vs 362 KiB gzip) with ~30 stemmers.
- Query model: clauses combine with `AND`. Tsuri matches Snowball stems, accent-folded variants, prefixes (`prefix: 'auto'`), quoted phrases and contiguous CJK character runs. It does not implement edit-distance typo tolerance or vector search.
- Snippet indirection: Tsuri verifies full 32-byte SHA-256 digests on every fetched record. Resolving snippets reads `4 KiB` `PageLeaf` objects before fetching per-page `Fragment`s, adding one parallel HTTP wave compared with inlining truncated hashes in a single metadata file.

## Quickstart

Install the CLI with Go 1.27.5+ (or download a static binary from GitHub Releases) and index an HTML directory:

```sh
go install github.com/rcarmo/tsuri/cmd/tsuri@latest

tsuri update \
  --state ./.tsuri-state \
  --index-dir ./public/search \
  --site ./public \
  --complete \
  --metadata description,summary
```

Preview the index locally at `http://127.0.0.1:8080/`:

```sh
tsuri serve --index-dir ./public/search --addr 127.0.0.1:8080
```

Add the `<tsuri-search>` custom element to a page (supports inline mode or a `⌘K` / `Ctrl+K` `<dialog>` modal, light/dark themes, keyboard navigation, facet chips and `#anchor` section links):

```html
<tsuri-search head="/search/head.json" modal shortcut="k" facets></tsuri-search>
<script>/* inline client.Bootstrap() */</script>
<script>/* inline client.UI() */</script>
```

Or call the JavaScript or Go APIs directly:

```js
const tsuri = await TsuriBootstrap.load({
  head: '/search/head.json',
  trustedOrigin: location.origin,
  trustedPrefix: '/search/client/',
});
const res = await tsuri.search('perfor', { profiles: ['en', 'pt'] }); // defaults: prefix 'auto', limit 20
const snippets = await Promise.all(res.results.map(hit => hit.data()));
```

```go
resp, err := search.Run(ctx, search.NewDirFetcher("./public/search"), search.Request{
    Text:     "静的サイト検索",
    Profiles: []string{"ja", "en"},
    Prefix:   search.PrefixAuto,
    Page:     &search.Page{Limit: 10},
})
```

## Measured numbers

Measured on `R10k` (10,000 pages × ~2,000 words = 19.88M words, 173.0 MB HTML, 70% English / 30% Portuguese, 2 searchable metadata fields, 3 filters and 2 sorts) inside an isolated `linux/arm64` cgroup with 2 CPU cores (`GOGC=100`, `GOMEMLIMIT=800MiB`):

| Measure | Result | Notes |
|---|---:|---|
| Full build time and peak RSS | 155.2 s, 109.0 MiB RSS | 529.4 MiB cgroup peak including OS page cache |
| 1-page typo edit (`typo:1`) | 5.85 s, 100.0 MiB RSS | Writes 8 objects / 112.6 KB (0.07% of public index) |
| 1-page 3-word insert (`insert3:1`) | 7.50 s, 95.6 MiB RSS | Writes 373 objects / 4.64 MB (2.9% of public index) |
| No-op update (`noop:1`) | 0.82 s, 44.7 MiB RSS | Writes 0 bytes; `head.json` stays untouched |
| Public index / source HTML ratio | 0.92× (151.6 MiB) | 85.6 MiB page fragments + 66.0 MiB search trees |
| Private `.tsuri` state | 13.7 MiB (9.0% of public) | Deflate-compressed `records.bin` + binary ID quarantine |
| Browser client bundle (gzip-9) | 362.1 KiB | `core.wasm` (351.3 KiB) + `tsuri.js` + `worker.js` + `wasm_exec.js` |
| Browser query latency (`R10k`, 10 snippets) | 308–508 ms cold / 7–49 ms warm | Chromium loopback p50; peak Worker WASM memory 14 MiB |

Detailed methodology, reproduction commands and comparisons against Pagefind v1.5.2 are in [docs/decisions/pagefind-comparison.md](docs/decisions/pagefind-comparison.md) and [docs/decisions/browser-performance-comparison.md](docs/decisions/browser-performance-comparison.md).

## Languages and query features

| Area | Supported behaviour |
|---|---|
| European Snowball v3.0.0 stemmers | English (`en`), Portuguese (`pt`), German (`de`), Spanish (`es`), French (`fr`), Italian (`it`), Dutch (`nl`), Swedish (`sv`), Norwegian (`no`, `nb`, `nn`), Danish (`da`) and Finnish (`fi`), with accented and accent-folded dual keys (`garca` ↔ `garça`, `bucher` ↔ `Bücher`, `pecheur` ↔ `pêcheurs`). |
| Zero-dictionary CJK segmentation | Chinese (`zh`), Japanese (`ja`), Korean (`ko`) and inline CJK runs emit positioned per-character tokens for Han ideographs, Hiragana and Katakana. Contiguous CJK query runs match as adjacent character phrases (`静的サイト検索`, `全文检索`) with exact UTF-16 `<mark>` highlights. |
| Other scripts (`unknown`) | NFC normalisation, case folding, NFD combining-mark removal, Greek final-sigma folding, `camelCase` / punctuation compound splitting and UAX #29 emoji grapheme clustering. |
| Ranking and filtering | Per-field BM25F (`title`, `h1`–`h6`, `body`, selected `data-tsuri-meta`), `prefix: 'auto'` typeahead, quoted phrases, `Any` / `All` / `None` filters, facet counts, numeric and string sorts, deterministic canonical-URL tie-breaking and multi-profile score merging. |

## Architecture book

The architecture book in `book/memo.md` explains the format, indexing pipeline, incremental writer and query engine in depth, with read performance priced in HTTP waves and bytes. It uses the book generator adapted from [rcarmo/glenda-roam](https://github.com/rcarmo/glenda-roam): `bun install && bun run build` renders the web edition and PDF into `book/site/`, and `bun run build:book` builds the PDF alone. Claims in the manuscript cite pinned copies of the documentation under `book/sources/`.

## Documentation

- [Documentation guide](docs/README.md)
- [CLI commands, HTML attributes and two-pass `rsync` deployment](docs/CLI.md)
- [Browser `<tsuri-search>` Web Component and JavaScript API](docs/BROWSER.md)
- [Embedding Tsuri in Go](docs/GO-API.md)
- [Architecture and Format Major 3 object layout](docs/ARCHITECTURE.md)
- [Specification](docs/SPEC.md) and [decision records](docs/decisions/README.md)

## Build and test

```sh
make check          # gofmt, go vet, spec-check and -short unit tests (< 3 min)
make test-full      # full unit, property, crash-recovery and corpus suites
make check-browser  # client provenance + Chromium, Firefox and WebKit suites
make bdd            # standalone Gherkin scenarios
make fuzz           # bounded format and text-analysis fuzzing
make bench-build    # cgroup build/update/query benchmark (BENCH_PROFILE=r1k|r5k|r10k)
make client         # rebuild client/dist (TinyGo 0.45.0, Go 1.27.5, Binaryen 134)
make verify         # clean-tree release gate across all suites and 34 scenarios
```

## Licence

MIT — Copyright (c) 2026 Rui Carmo. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
