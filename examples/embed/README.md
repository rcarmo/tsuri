# Go embedding example

A consumer of the public library API (SC-020). It reads application records (key, URL, title, optional language, HTML fragment), opens a private store with `state.Open`, and prepares an incremental generation with `build.Prepare`. Publication uses native `publish.VerifyCandidate`; the example commits a verified receipt under the store lock. Unchanged records need no analysis. It imports only the standard library and Tsuri packages.

A dry run prepares in disjoint disposable scratch and calls `publish.CheckPlan` without constructing a host or changing either store. Scratch uses the CLI's portable project-named root and is removed on exit.

```sh
go run ./examples/embed -state ./embed-state -out ./embed-out -records testdata/fixtures/embed/records-v1.json
go run ./examples/embed -state ./embed-state -out ./embed-out -records testdata/fixtures/embed/records-v2.json
go run ./examples/embed -state ./embed-state -out ./embed-out -records testdata/fixtures/embed/records-v1.json -dry-run
```

Replace the record source with your application's model and `publish.LocalHost` with any `publish.Host` to target another static host under the same head-last barriers.
