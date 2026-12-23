# cmd/tsuri

Standalone CLI (`prepare`, `publish`, `update`, `check`, `search`, `export`, `gc`, `serve`, `version`), built with `CGO_ENABLED=0` and zero external runtime dependencies.

```sh
go install github.com/rcarmo/tsuri/cmd/tsuri@latest
tsuri update --state .tsuri-state --index-dir public/search --site examples/site --complete
tsuri search --index-dir public/search --profiles en,pt --prefix auto fishing
tsuri serve --index-dir public/search --addr 127.0.0.1:8080
```

See [../../docs/CLI.md](../../docs/CLI.md) for full flag documentation, `data-tsuri-*` HTML attributes, JSONL record format and the two-pass `rsync --delete-after` deployment recipe.
