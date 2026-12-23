# Tsuri CLI

`tsuri` indexes a static site or JSON Lines records into private `--state` and publishes content-addressed Format Major 3 objects into `--index-dir` with atomic head-last replacement ([TSURI-001](../../docs/spec/TSURI-001-cli.md)). It builds with `CGO_ENABLED=0` and requires no external runtime executables.

```sh
go install ./cmd/tsuri
tsuri update --state .tsuri-state --index-dir public/search --site examples/site --complete
tsuri search --index-dir public/search --profiles en,pt fishing
tsuri serve --index-dir public/search --addr 127.0.0.1:8080
```

Every command writes one JSON object on standard output. Failures write `{"error":{"code":…,"message":…}}` on standard error and exit 1, or 2 for usage errors.

## Commands

| Command | Action |
|---|---|
| `prepare` | Stream inputs, update private `--state` and stage candidate objects under `--index-dir` without replacing `head.json`. |
| `publish` | Settle staged objects and atomically replace `head.json` under the 3-state journal (`--dry-run` checks without switching `head.json`). |
| `update` | Run `prepare` followed by `publish`; a no-op input writes zero objects and leaves `head.json` untouched. |
| `check` | Verify `head.json`, `Manifest`, `ProfileIndex` and every reachable object in `--index-dir`. `--deep --state DIR (--site DIR\|--records FILE)` rebuilds from scratch without clean-leaf reuse and verifies digest identity. |
| `search` | Execute a query via `search.Run` (`--profile P` or `--profiles P1,P2`, `--prefix explicit|last|auto|all`, `--filter`, `--exclude`, `--sort`, `--facets`, `--limit`, `--trace`). |
| `export` | Materialise and verify a complete copy of the live generation into an empty `--dest` directory. |
| `gc` | Walk the last `--keep N` (default 2) plus any `--retain MANIFEST` generations and list or (`--apply`) delete unreferenced objects. |
| `serve` | Serve `--index-dir` locally, rendering an interactive search preview at `/` when `--index-dir` has no `index.html`. |
| `version` | Print CLI, format (`3.0`), analyser and ranking versions. |

## Incremental updates and remote sync

- `--index-dir` and `--state` have no defaults and must not overlap each other or `--site`.
- Without `--complete`, a directory scan only upserts discovered pages. With `--complete`, pages absent from a complete scan are removed; any unreadable directory or file aborts with `incomplete_input` before mutating state or `head.json`.
- `--metadata NAME,NAME` indexes `data-tsuri-meta` attributes as searchable fields; changing the field set requires `--complete` (`config_change_requires_complete`).
- Interrupted local runs automatically settle or roll back from `.tsuri/journal.json` on the next `publish`, `update` or `gc` invocation.
- To mirror `--index-dir` to a remote static host, run two-pass `rsync` (copy `objects/`, `manifests/` and `client/` excluding `/head.json` first, then `rsync -a --delay-updates --delete-after`). See [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md).
