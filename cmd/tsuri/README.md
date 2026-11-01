# Tsuri CLI

`tsuri` indexes a static site or JSON Lines records into private state, publishes the generation to a public directory with head-last ordering, and checks, searches, exports, garbage-collects and serves the result. Commands, flags, inputs, output and errors are specified in [TSURI-001](../../docs/spec/TSURI-001-cli.md). It needs Go only; Cgo is not required.

This page describes the CLI after phase M8 of the [implementation plan](../../docs/IMPLEMENTATION.md).

```sh
go build -o tsuri ./cmd/tsuri
./tsuri update --state .tsuri-state --out public --site examples/site --complete
./tsuri search --out public fishing
./tsuri serve --out public            # http://127.0.0.1:8080/
```

Every command prints one JSON object. Failures print `{"error":{"code":…,"message":…}}` on standard error and exit 1, or 2 for usage errors.

## Commands

| Command | Use |
|---|---|
| `prepare` | Build the change set and the next generation in private state. No public write. |
| `publish` | Publish the prepared generation, head last, and commit the receipt. `--dry-run` checks the plan only. |
| `update` | `prepare` then `publish`. An unchanged site publishes nothing. |
| `recover` | Finish verifying an interrupted publication and commit it. |
| `rollback` | Restore the previous head after an unverified publication. |
| `check` | Verify the published generation. `--deep` also rebuilds from source in memory and compares. |
| `search` | Explain a query: URL, score, positions, field excerpts and UTF-16 highlights, filters, sorts and facets. |
| `export` | Write a complete, verified copy of the live generation for an empty static host. |
| `gc` | Print the garbage-collection plan; `--apply` deletes unreachable objects after the retention, lifetime and grace windows. |
| `serve` | Serve the output locally, with a search preview at `/` when the output has no `index.html`. |
| `version` | Print the CLI, format, analyser and ranking versions. |

## Updates

- Edit or delete pages, then run `update` again. Only changed pages are analysed, and only changed tree paths are written.
- Without `--complete` a scan never removes pages. With it, the scan is a complete snapshot of the site root and live pages it did not find are removed. An unreadable directory or page fails the scan with `incomplete_input` and changes nothing.
- `--records FILE` takes explicit upsert and remove records instead of a site scan.
- `--metadata NAME,NAME` selects `data-tsuri-meta` values as searchable fields. Changing the selection requires a complete scan or record set (`config_change_requires_complete`). HTML `<meta name=…>` tags are not searchable metadata.
- An interrupted publication blocks further updates until `recover` or `rollback` runs.

## Hosting

- To publish to another host, upload `public/` with your own tool: `objects/` and `manifests/` first, `head.json` last.
- Keep the state directory private. The CLI refuses state, site, output and export directories that overlap. See [filesystem trust boundaries](../../docs/FILESYSTEM-TRUST.md).

Each published generation includes the browser client ([`client`](../../client/README.md)). `cmd/client-build` rebuilds the client; `cmd/spec-check` and `cmd/analysis-eval` are development tools, not the user CLI.
