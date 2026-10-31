# Tsuri 釣り

Tsuri (釣り, “fishing”) is a Go static-site search project under development. The planned library and CLI generate live segmented indexes for a browser client served from ordinary static or blob hosting.

**Current state:** the Go library, CLI and browser client implement extraction, EN/PT analysis, segmented indexing, filters/sorts, prefix/phrase queries and lazy display. Legacy incremental preparation uses gzip-compressed JSON snapshots; opt-in `record-update` uses immutable records and publishes v5 field-enabled generations. Local directory publication is implemented; remote host adapters and tagged releases are absent. Performance budgets, independent relevance approval and same-revision release receipts are incomplete. See [implementation status](docs/IMPLEMENTATION.md) for scoped test results and acceptance gaps.

## Planned contract

- Pure-Go indexing with `CGO_ENABLED=0`, without external executables or native FFI during ordinary indexing.
- Structured records, HTML and explicit upserts/removals; directory deletions require a complete scan.
- Incremental copy-on-write segments and a manifest containing only live data. No public tombstones, deletion deltas or empty deletion segments.
- Lazy browser loading of relevant segments and requested result fragments. No query server.
- Provider-neutral publication plans, dependency-first uploads, conditional head-last publication and recoverable private checkpoints.
- English and Portuguese first, with fixture-defined analysis and ranking. A shared Go/WASM query core is preferred, subject to measured budgets; TypeScript is the fallback.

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
| `make client` | Rebuilds `client/dist` with TinyGo |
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

The [standalone seeds](specs/features/tsuri-acceptance.feature) contain **21 scenarios** and [extraction.feature](specs/features/extraction.feature), [analysis.feature](specs/features/analysis.feature), [format.feature](specs/features/format.feature) and [index.feature](specs/features/index.feature) one focused scenario each, mapped to **13 requirement groups**. The [external seed](specs/external/consumer-integration.feature) contains **one scenario** for the fourteenth group, `TSURI-011`. It is checked for inventory integrity but excluded from standalone release acceptance. All seed execution and evidence fields are null.

Pagefind **v1.5.2**, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, is a pinned source and algorithm reference. Tsuri owns its format and client; Pagefind interoperability and reference builds are out of scope. Independent fixtures verify Tsuri's specified behaviour. See [NOTICE](NOTICE) before adapting upstream code.

## Layout

```text
cmd/tsuri/              user CLI
cmd/client-build/       development-only TinyGo build of the browser client
client/                 browser client: sources, TinyGo core, built assets, bootstrap
cmd/spec-check/         working development-only seed checker
analysis/              planned document/query analysis
index/                 planned indexing and postings
query/                 planned network-independent query core
format/                planned typed wire codecs
build/                 planned staging and publication plans
state/                 planned private transactional state
internal/specseed/     seed integrity checker and tests
docs/SPEC.md           requirements entry point
docs/spec/, docs/adr/   detailed contracts and decisions
specs/features/        standalone scenario seeds
specs/external/        external adapter seed
schemas/               future schema and independent golden vectors
testdata/               synthetic/licensed fixtures
tests/                 acceptance, browser and differential harnesses
examples/              site and Go consumer examples
web/                   static file handler and HTTP fetcher
.gitea/workflows/       scaffold CI; acceptance gate not yet implemented
```

The package boundaries are provisional. Keep private content and generated index/state out of the repository. The [implementation sequence](docs/IMPLEMENTATION.md) describes the first slice.

## Licence

MIT — Copyright (c) 2026 Rui Carmo. See [LICENSE](LICENSE). Preserve applicable upstream notices and record analyser, dictionary and generated-source provenance.

## Opt-in record-tree workflow

```sh
tsuri record-update --state ./private-records --out ./public-search \
  --site ./site --lineage example --metadata description,summary
tsuri search --out ./public-search --profile en heron
tsuri check --out ./public-search
```

This publishes a v5 body/title/selected-metadata generation with filters and
sorts. CLI hits include field-local excerpts and highlights. `record-update` bundles the embedded browser client for the normal interactive preview; staged `prepare --fields --metadata NAME,NAME` also exposes field selection. Metadata comes from
`data-tsuri-meta` attributes. A site scan does not infer removals on this path;
use explicit remove records. Keep private state outside all served directories.

See [CLI instructions](cmd/tsuri/README.md), [record-store operations](docs/RECORD-STORE.md),
[filesystem trust boundaries](docs/FILESYSTEM-TRUST.md) and [implementation status](docs/IMPLEMENTATION.md). Startup and public closure
verification still scan complete closures; affected filter values scan all their
members. Record-store field-v5 generations support removing the last document.
Legacy-ID migration and record-specific retention are unsupported. The body-only LAN prototype has not been replaced by this path.
