# Tsuri documentation

## User and integrator guides

| Guide | Contents |
|---|---|
| [CLI and static-host deployment](CLI.md) | HTML `data-tsuri-*` attributes, JSONL record stream, CLI commands, garbage collection and two-pass `rsync --delete-after` deployment |
| [Browser `<tsuri-search>` and JS API](BROWSER.md) | Drop-in `<tsuri-search>` custom element, CSS custom properties, keyboard shortcuts, `TsuriBootstrap.load` and Worker lifecycle |
| [Go library API](GO-API.md) | Streaming indexing (`build.PrepareStream`), atomic local publication (`publish.Publish`), `search.Run` and `go mod vendor` integration |

## Architecture, specification and benchmarks

| Document | Contents |
|---|---|
| [Architecture](ARCHITECTURE.md) | Package boundaries, Format Major 3 binary records, single-writer clean-leaf splicing, parallel query waves and dependency inventory |
| [Specification](SPEC.md) | System invariants and requirement groups (`TSURI-001`–`TSURI-014` in [spec/](spec/README.md)) |
| [Filesystem trust boundaries](FILESYSTEM-TRUST.md) | Path confinement (`os.Root`), `flock` serialisation and untrusted byte validation |
| [Decision records](decisions/README.md) | Ratified layout, browser runtime, `R10k` resource budgets and head-to-head Pagefind v1.5.2 comparisons |
