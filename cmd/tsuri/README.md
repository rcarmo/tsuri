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
