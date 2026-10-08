# Tsuri CLI

`tsuri` indexes a static site or JSON Lines records into private state, publishes the generation to a public directory with head-last ordering, and checks, searches, exports, garbage-collects and serves the result. Commands, flags, inputs, output and errors are specified in [TSURI-001](../../docs/spec/TSURI-001-cli.md). It needs Go only; Cgo is not required.

```sh
go build -o tsuri ./cmd/tsuri
./tsuri prepare --state .tsuri-state --site examples/site --complete
./tsuri publish --state .tsuri-state --out public
./tsuri search --out public fishing
./tsuri serve --out public            # http://127.0.0.1:8080/
```

Every command prints one JSON object. Failures print `{"error":{"code":…,"message":…}}` on standard error and exit 1, or 2 for usage errors.

- Edit or delete pages, then run `prepare` and `publish` again. Without `--complete` a scan never removes pages; with it, the scan is a complete snapshot of the site root and live pages it did not find are removed. An unreadable directory or page fails the scan with `incomplete_input` and changes nothing.
- `export --out public --dest copy` writes a complete, verified copy of the live generation for an empty static host.
- To publish to another host, upload `public/` with your own tool: objects, fragments and manifests first, `head.json` last.
- Keep the state directory private. The CLI refuses state, site, output and export directories that overlap.

Each published generation includes the browser client ([`client`](../../client/README.md)). `serve` shows a search preview page at `/` when the output has no `index.html`. `cmd/client-build` rebuilds the client; `cmd/spec-check` and `cmd/analysis-eval` are also development tools, not the user CLI.

### Opt-in record-tree update and publication

For a fresh private store and output (not a legacy snapshot migration):

```sh
tsuri record-update --state ./private-records --out ./public-search \
  --site ./site --lineage example --metadata description
```

This command prepares and publishes a v5 field-enabled generation, including
body/title/selected metadata, filters and sorts. `--records FILE` accepts the
existing explicit upsert/remove JSON format instead of scanning a site. A site
scan does not infer removals; use explicit remove records. Partition flags are
`--leaf-bytes`, `--docs-per-leaf` and `--fanout`; changing them or metadata selection
requires migration. Interrupted publication blocks updates until:

```sh
tsuri record-update --state ./private-records --out ./public-search --recover
```

The existing `serve`, `search` and `check` commands can read the published output.
This path retains a full private audit at process startup and full public closure
verification before publication. Filter values currently rebuild all their
members. Empty generations and migration of legacy IDs are not supported yet.
These limits mean this is usable opt-in publication, not end-to-end incremental
performance acceptance. Private state must not be served or manually changed.

Field-enabled `search` results include `fields`, each with a name, local positions,
excerpt and UTF-16 highlights. Title/metadata-only hits do not fabricate body
positions or highlights. `record-update --metadata description,summary` selects
metadata from `data-tsuri-meta` attributes; standard HTML `<meta name=...>` tags
are not automatically searchable metadata.

For record-store recovery and compatibility limits, see
[record-store operations](../../docs/RECORD-STORE.md). Legacy `rollback`, `recover`
and retention journals do not reconcile record-store private roots. Legacy `prepare --fields --metadata description,summary` selects v5 searchable fields through staged publication.

### Staged field preparation

```sh
tsuri prepare --state ./private --site ./site --complete \
  --fields --metadata description,summary
tsuri publish --state ./private --out ./public-search
tsuri search --out ./public-search --profile en heron
```

`--fields` without metadata selects body/title. `--metadata` requires `--fields`.
Omitting both flags preserves an existing published field selection or the
legacy body-only format. Unlike `record-update`, this path can infer removals
with `--complete` after a successful site scan.

`record-update` includes the embedded browser bundle in manifest/head references.
The normal `serve` preview can bootstrap it. Library preparation retains an
existing bundle when `WithClient` is omitted; an explicit bundle change creates
a new generation even when documents are unchanged.
