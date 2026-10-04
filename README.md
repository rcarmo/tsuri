# Tsuri 釣り

Tsuri (釣り, “fishing”) is a Go static-site search project under development. The planned library and CLI generate live segmented indexes for a browser client served from ordinary static or blob hosting.

**Current state:** the library, the `tsuri` CLI and the browser client are implemented: HTML extraction ([TSURI-002](docs/spec/TSURI-002-extraction.md)); English and Portuguese analysis ([TSURI-003](docs/spec/TSURI-003-analysis.md), Portuguese rules provisional); the public object codec ([TSURI-005](docs/spec/TSURI-005-format.md)); index build and query, including filters, sorts, prefix and phrase queries and excerpts; incremental builds with private state (gzip-compressed JSON rather than the proposed SQLite) and head-last conditional publication; garbage collection; the CLI; and the TinyGo browser client ([TSURI-012](docs/spec/TSURI-012-browser.md)). Every standalone scenario passes except three. SC-002 waits for a reviewed extraction fixture. SC-016 waits for the browser benchmark profile, budgets and runtime choice to be agreed ([measurements](docs/decisions/browser-runtime.md)). SC-017 belongs to the release work, which has not started. Publication supports local directories only; there are no remote host adapters. There are no tagged releases.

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
