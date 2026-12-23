# Tsuri 釣り

Tsuri (釣り, “fishing”) is a pure-Go (`CGO_ENABLED=0`) static-site search indexer, Go library and WebAssembly browser client. It compiles HTML pages or JSON Lines records into content-addressed B-tree chunks served from any static filesystem or CDN without a query server.

## Quickstart

Install the CLI (Go 1.27.5+) and index an HTML site:

```sh
go install github.com/rcarmo/tsuri/cmd/tsuri@latest

tsuri update \
  --state ./.tsuri-state \
  --index-dir ./public/search \
  --site ./public \
  --complete \
  --metadata description,summary
```

Preview locally at `http://127.0.0.1:8080/`:

```sh
tsuri serve --index-dir ./public/search --addr 127.0.0.1:8080
```

Drop the `<tsuri-search>` Web Component into any page (inline or `⌘K` / `Ctrl+K` modal, automatic light/dark theme, keyboard navigation and facet chips):

```html
<tsuri-search head="/search/head.json" prefix="/search/client/" modal shortcut="k" facets></tsuri-search>
<script>/* inline client.Bootstrap() */</script>
<script>/* inline client.UI() */</script>
```

Or query headlessly in JavaScript or native Go:

```js
const tsuri = await TsuriBootstrap.load({
  head: '/search/head.json',
  trustedOrigin: location.origin,
  trustedPrefix: '/search/client/',
});
const res = await tsuri.search('perfor', { profiles: ['en', 'pt'] }); // prefix: 'auto', limit: 20 by default
const snippets = await Promise.all(res.results.map(hit => hit.data()));
```

```go
resp, err := search.Run(ctx, search.NewDirFetcher("./public/search"), search.Request{
    Text:     "全文検索",
    Profiles: []string{"ja", "en"},
    Prefix:   search.PrefixAuto,
    Page:     &search.Page{Limit: 10},
})
```

## Design and measured numbers

Measured on `R10k` (`10,000` pages × `~2,000` source words = `19.88M` words, `173.0 MB` HTML, 2 CPU cores, `GOGC=100`, `GOMEMLIMIT=800MiB`):

| Metric | Tsuri (`Format Major 3`) | Notes |
|---|---:|---|
| Full build peak RSS (`10k` pages, `19.9M` words) | **`109.0 MiB`** (`155.2 s` wall) | Streams one document at a time; external k-way merge |
| 1-page typo edit (`typo:1`) | **`5.85 s`**, **`100.0 MiB` RSS** | Writes `8` objects / `112.6 KB` (`0.07%` of public index) |
| 1-page 3-word insert (`insert3:1`) | **`7.50 s`**, **`95.6 MiB` RSS** | Content-defined chunking + clean B-tree leaf splicing |
| No-op update (`noop:1`) | **`0.82 s`**, **`0 B` written** | Leaves `head.json` and `.tsuri/root.json` untouched |
| Public index / source HTML ratio | **`0.92×`** (`151.6 MiB`) | Includes searchable metadata, 3 filters, 2 sorts and display fragments |
| Private `.tsuri` incremental state | **`13.7 MiB`** (`9.0%` of public) | Dictionary-coded `records.bin` + binary ID quarantine |
| Browser client bundle (gzip-9) | **`352.5 KiB`** | `core.wasm` + `tsuri.js` + `worker.js` + `1.5 KiB` `wasm_exec.js` |
| Browser runtime requirements | Standard WebAssembly + Worker | Synchronous WASI Preview 1; no JSPI, `COOP` or `COEP` headers |

For head-to-head build, upload-churn and multi-browser waterfall measurements against Pagefind v1.5.2, see [docs/decisions/pagefind-comparison.md](docs/decisions/pagefind-comparison.md) and [docs/decisions/browser-performance-comparison.md](docs/decisions/browser-performance-comparison.md).

## Language and query capabilities

- **11 Snowball v3.0.0 stemmers**: English (`en`), Portuguese (`pt`), German (`de`), Spanish (`es`), French (`fr`), Italian (`it`), Dutch (`nl`), Swedish (`sv`), Norwegian (`no` / `nb` / `nn`), Danish (`da`) and Finnish (`fi`), with accented + accent-folded variant indexing so queries match with or without diacritics (`garca` ↔ `garça`, `bucher` ↔ `Bücher`, `pecheur` ↔ `pêcheurs`).
- **Zero-dictionary CJK segmentation**: Chinese (`zh`), Japanese (`ja`), Korean (`ko`) and inline CJK runs inside any page segment Han ideographs, Hiragana and Katakana into per-character positioned tokens and evaluate contiguous CJK query runs as exact adjacent phrases (`全文検索`, `搜索引擎`, `釣り`) with character-exact UTF-16 `<mark>` highlights.
- **Unicode fallback (`unknown`)**: all other scripts receive NFC normalisation, case folding, NFD mark stripping, Greek final-sigma folding, camelCase/compound splitting and UAX #29 emoji clustering.
- **Query features**: BM25F field-weighted ranking (`title`, headings, `body`, `data-tsuri-meta`), typeahead prefix matching (`prefix: 'auto'`), quoted exact phrases, `Any` / `All` / `None` filter predicates, facet counts, numeric and string sorts, deterministic canonical-URL tie-breaking, multi-profile normalised score merging, weighted excerpts and `#anchor` section sub-results.
- **Scope boundaries**: Tsuri uses `AND` semantics across query clauses and does not implement Levenshtein fuzzy typo-tolerance or vector/embedding search.

## Documentation

- [Documentation index](docs/README.md)
- [CLI, HTML attributes and two-pass `rsync` deployment](docs/CLI.md)
- [Browser `<tsuri-search>` Web Component and JavaScript API](docs/BROWSER.md)
- [Embedding Tsuri in Go](docs/GO-API.md)
- [Architecture and Format Major 3 layout](docs/ARCHITECTURE.md)
- [Normative specification](docs/SPEC.md) and [decision records](docs/decisions/README.md)

## Development commands

```sh
make check          # gofmt check, go vet, spec-check and -short unit tests (< 3 min)
make test-full      # full property, fault-injection and corpus suites across all packages
make check-browser  # client provenance + Chromium, Firefox and WebKit suites
make bdd            # standalone Godog acceptance scenarios
make fuzz           # bounded format and analysis fuzzing
make bench-build    # isolated 1 GiB cgroup build/update/query benchmark (BENCH_PROFILE=r1k|r5k|r10k)
make client         # rebuild client/dist with TinyGo 0.45.0 (Go 1.27.5) and Binaryen 134
make verify         # clean-tree release gate across all suites and 34 acceptance scenarios
```

## Licence

MIT — Copyright (c) 2026 Rui Carmo. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
