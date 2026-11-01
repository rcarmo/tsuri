# Tsuri 釣り

Tsuri (釣り, “fishing”) is a Go static-site search library and CLI. It builds live, content-addressed indexes for a browser client served from ordinary static or blob hosting, with no query server.

**Status:** being rewritten to a single [index layout](docs/decisions/index-layout.md) of content-defined chunked trees, sized for 65,536 pages. The phased plan is in [docs/IMPLEMENTATION.md](docs/IMPLEMENTATION.md). Until phase M8 lands, the code in this repository does not match the specification. Nothing is released.

## Contract

- Pure-Go indexing with `CGO_ENABLED=0`, without external executables or native FFI during ordinary indexing.
- Structured records, HTML and explicit upserts/removals; directory deletions require a complete scan.
- One layout: every collection is a content-defined chunked tree, so an incremental update is byte-identical to a full rebuild. A manifest contains only live data: no public tombstones, deletion deltas or empty deletion segments.
- Lazy browser loading of the tree nodes a query routes to and of requested result fragments.
- Provider-neutral publication plans, dependency-first uploads, conditional head-last publication and recoverable private checkpoints.
- English and Portuguese first, with fixture-defined analysis and ranking. One Go query core runs natively and in the browser (standard Go WASI with JSPI).

Sashimi, an internal project powering taoofmac.com, is an intended consumer. Tsuri builds, tests and releases independently; consumer adapters supply their own integration evidence.

## Start development

Use Go **1.27.1** or a newer compatible patched release. The minimum version is declared in `go.mod`.

```sh
cd tsuri
make check
```

The module path is `gitea.local/rcarmo/tsuri`. Run development commands from a checkout. Tagged CLI installation and remote module retrieval are not available yet.

| Command | Current behaviour |
|---|---|
| `make install` | Downloads declared Go dependencies |
| `make browser` | Runs the browser scenarios in headless Chromium |
| `make client` | Rebuilds `client/dist` with standard Go (WASI/JSPI) |
| `make bench-browser` | Writes a browser measurement report to `.artifacts/browser-report.json` |
| `make fmt` | Formats tracked Go source |
| `make lint` | Checks Go formatting and runs `go vet` |
| `make spec-check` | Validates seed IDs, headers, profiles and reciprocal mappings |
| `make test` | Runs unit tests |
| `make check` | Runs scaffold checks; does not establish product acceptance |
| `make bdd` | Runs standalone scenarios with Godog in strict mode; fails while any scenario is undefined. `make bdd BDD_TAGS=@SC-023` runs one scenario |
| `make build`, `make differential`, `make fuzz`, `make cross-build`, `make assets`, `make release-check` | Fail explicitly until their implementations and evidence exist |
| `make verify` | Release gate; deliberately fails while required suites are missing |

The seed scanner checks bounded headers and tags for inventory integrity; it does not execute scenarios. `make verify` requires behavioural suites and evidence.

## Specification and workflow

Start with [docs/SPEC.md](docs/SPEC.md) for requirements and [CONTRIBUTING.md](CONTRIBUTING.md) for contribution and evidence rules. [AGENTS.md](AGENTS.md) contains agent workflow instructions.

**Spec → reviewed Gherkin → executable failing case → implementation → passing revision-linked evidence.**

Scenarios live in [specs/features](specs/features/) and are rewritten from the specification in phase M9. The [external seed](specs/external/consumer-integration.feature) covers `TSURI-011` and is excluded from standalone release acceptance.

Pagefind **v1.5.2**, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, is a pinned source and algorithm reference. Tsuri owns its format and client; Pagefind interoperability and reference builds are out of scope. Independent fixtures verify Tsuri's specified behaviour. See [NOTICE](NOTICE) before adapting upstream code.

## Layout

```text
cmd/tsuri/              user CLI
cmd/client-build/       browser client build
client/                 browser client: sources, core, built assets, bootstrap
cmd/spec-check/         seed checker
analysis/               document and query analysis
format/                 object codec
tree/                   content-defined chunked trees
index/                  collection assembly and manifest
state/                  private store
build/                  change sets and Prepare
publish/                plan check, publication protocol, GC
search/                 query engine
web/                    static file handler and HTTP fetcher
internal/               browser core, stemmers, seed checker, locks
docs/                   SPEC.md, detailed specs, decisions, plan
specs/                  Gherkin scenarios and traceability
testdata/, tests/       fixtures and harnesses
examples/               site and Go consumer examples
```

Keep private content and generated index or state out of the repository.

## Usage (after phase M8)

```sh
tsuri update --state ./tsuri-state --out ./public-search --site ./site --complete \
  --lineage example --metadata description,summary
tsuri search --out ./public-search --profile en heron
tsuri check --out ./public-search
tsuri gc --state ./tsuri-state --out ./public-search --retention 48h --lifetime 10m --grace 1h
```

See [CLI instructions](cmd/tsuri/README.md) and [filesystem trust boundaries](docs/FILESYSTEM-TRUST.md). Keep private state outside all served directories.

## Licence

MIT — Copyright (c) 2026 Rui Carmo. See [LICENSE](LICENSE). Preserve applicable upstream notices and record analyser, dictionary and generated-source provenance.
