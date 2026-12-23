# Go embedding example

Runnable consumer of the public Go API (`SC-020`), using `state.Open`, `build.Prepare`, `publish.Publish` and `search.Run` with no external dependencies:

```sh
go run ./examples/embed -state ./embed-state -index-dir ./embed-out -records testdata/fixtures/embed/records-v1.json
go run ./examples/embed -state ./embed-state -index-dir ./embed-out -records testdata/fixtures/embed/records-v2.json
go run ./examples/embed -state ./embed-state -index-dir ./embed-out -records testdata/fixtures/embed/records-v1.json -dry-run
```

See [../../docs/GO-API.md](../../docs/GO-API.md) for streaming indexing and `search.Engine` caching patterns.
