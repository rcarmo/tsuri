# Go embedding example

A generic consumer of the public library API (SC-020). It reads application records (key, URL, title, optional language, HTML fragment), prepares an incremental generation in memory, publishes it to a local directory, and promotes the private checkpoint only for a verified, non-dry-run receipt. Unchanged records are skipped by fingerprint without reanalysis. It imports only the standard library and Tsuri packages, and writes nothing besides the state and output directories.

```sh
go run ./examples/embed -state /tmp/embed-state -out /tmp/embed-out -records testdata/fixtures/embed/records-v1.json
go run ./examples/embed -state /tmp/embed-state -out /tmp/embed-out -records testdata/fixtures/embed/records-v2.json
```

Replace the record source with your application's model and `publish.LocalHost` with any `publish.Host` to target another static host under the same head-last barriers.
