# Tsuri 釣り

Tsuri (釣り, “fishing”) is a pure-Go (`CGO_ENABLED=0`) static-site search indexer, Go library and WebAssembly browser client (`gitea.local/rcarmo/tsuri`). It compiles HTML pages or JSON Lines records into content-addressed Format Major 3 trees served from any static filesystem or HTTP host without a query server.

## Capabilities

- Single-writer incremental indexing (`build`, `state`, `publish`): streams documents one at a time, caches analysed per-document records in `records.bin`, splices unchanged B-tree leaves without re-compression and produces public digests identical to an uncached full rebuild (`tsuri check --deep`).
- Compact Format Major 3 index (`format`, `tree`, `index`): per-language `ProfileIndex` objects hold flat document deltas, BM25 field word-count columns and canonical-URL tie-break ranks; `TermLeaf` packs front-coded keys, hoisted surfaces and chunked score summaries; `Fragment` delta-encodes display spans. On the 10,000-page, ~19.9M-word `R10k` corpus, the public index is 0.92× source HTML size and private `.tsuri` state is 9.0% of public output.
- Shared Go query core (`search`, `analysis`): runs natively via `search.Run` / `search.Engine` and in a synchronous, non-JSPI TinyGo WASI Web Worker across Chromium, Firefox and WebKit without `COOP`/`COEP` headers (~378 KiB gzip total client bundle).
- Parallel fetch stages: prefetches `Manifest` and active `ProfileIndex` objects in parallel, batches concurrent tree-leaf and overflow-chunk reads (`Needs []Need`), breaks equal-score ties by canonical URL with zero extra fetches and merges multi-profile (`en`/`pt`) rankings by normalised score.
- Atomic local publication and two-pass remote sync: requires an explicit `--index-dir` (relative URLs, mountable at any path prefix), commits `head.json` last under a 3-state journal and pairs with two-pass `rsync --delete-after` for static hosts.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for package boundaries, Sashimi vendoring steps and deployment recipes, [docs/SPEC.md](docs/SPEC.md) for normative requirements, [docs/decisions/resource-budgets.md](docs/decisions/resource-budgets.md) for ratified `R10k` measurements, [docs/decisions/pagefind-comparison.md](docs/decisions/pagefind-comparison.md) for the build/storage comparison with Pagefind v1.5.2, and [docs/decisions/browser-performance-comparison.md](docs/decisions/browser-performance-comparison.md) for the multi-browser waterfall analysis.

## Build and test

Requires Go **1.27.1** or a compatible patched 1.27 release (`CGO_ENABLED=0`). Rebuilding `client/dist` (`make client`) additionally uses TinyGo 0.44.0 (with Go 1.27.1) and Binaryen 131 (`wasm-opt`); ordinary Go builds and `go mod vendor` consumers use the committed `client/dist` directly.

| Command | Action |
|---|---|
| `make check` | Runs `gofmt` check, `go vet`, `spec-check`, harness checks and `-short` unit tests (< 3 min) |
| `make test-full` | Runs full property, fault-injection and corpus suites across all packages |
| `make check-browser` | Verifies `client/dist` provenance and runs browser contracts in Chromium, Firefox and WebKit |
| `make bdd` | Runs standalone Godog acceptance scenarios (`BDD_TAGS=@SC-083` selects one scenario) |
| `make fuzz` | Runs bounded `FuzzDecodeRecord` and `FuzzAnalyseText` targets |
| `make bench-build` | Measures build, incremental edits and cold-query traces in a 1 GiB cgroup (`BENCH_PROFILE=r1k\|r5k\|r10k`) |
| `make bench-browser` | Runs the Playwright browser latency and memory benchmark |
| `make build` | Builds `tsuri` into `$(TSURI_TMP_ROOT)/build/tsuri` |
| `make client` | Rebuilds `client/dist` with TinyGo 0.44.0 and Binaryen 131 |
| `make verify` | Clean-checkout release gate: runs all suites, writes `RELEASE_REPORT` and validates `release-check` |

## CLI quickstart

```sh
tsuri update --state ./.tsuri-state --index-dir ./public/search --site ./examples/site --complete \
  --lineage example --metadata description,summary
tsuri search --index-dir ./public/search --profiles en,pt fishing
tsuri check --index-dir ./public/search --deep --state ./.tsuri-state --site ./examples/site
tsuri gc --state ./.tsuri-state --index-dir ./public/search --keep 2 --apply
tsuri serve --index-dir ./public/search --addr 127.0.0.1:8080
```

See [cmd/tsuri/README.md](cmd/tsuri/README.md), [client/README.md](client/README.md) and [docs/FILESYSTEM-TRUST.md](docs/FILESYSTEM-TRUST.md). Keep `--state` outside every served directory.

## Layout

```text
cmd/tsuri/              CLI (prepare, publish, update, check, search, export, gc, serve, version)
cmd/client-build/       TinyGo + wasm-opt asset builder for client/dist
cmd/refcorpus/          R1k / R5k / R10k benchmark generator and cgroup runner
cmd/spec-check/         Requirement and scenario seed integrity checker
cmd/release-check/      Clean-revision release report validator
analysis/               HTML extraction, UAX #29 tokeniser, folding and stemming
format/                 Format Major 3 typed CBOR + gzip record codec and head.json
tree/                   Content-defined chunked B-trees and clean-leaf stream splicing
index/                  External occurrence merge and Major 3 profile/tree assembly
state/                  Private .tsuri store, binary ID quarantine and record cache
build/                  Streaming change normalisation and incremental Prepare
publish/                Local --index-dir staging, 3-state journal, atomic head swap and GC
search/                 Parallel-batch cursors, search.Run, ranking and multi-profile merge
client/                 Browser bootstrap, synchronous WASI worker and built client/dist
web/                    Local static preview server and bounded HTTP Fetcher
internal/               browsercore reactor, Snowball stemmers, dirlock, publicfs, evidence
docs/                   ARCHITECTURE.md, SPEC.md, detailed specs and decision records
specs/, tests/          Gherkin features, traceability seed and acceptance drivers
examples/               Example static site and Go embedder
```

## Licence

MIT — Copyright (c) 2026 Rui Carmo. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
