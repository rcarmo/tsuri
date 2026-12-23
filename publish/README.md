# publish

Package `publish` commits prepared candidate generations into `--index-dir` and collects unreferenced objects across retained manifests (`Publish`, `GC`).

- `Publish` acquires `flock` locks over `--state` and `--index-dir`, writes `.tsuri/journal.json` (`prepared`), links staged `.cbor.gz` objects and client assets into `--index-dir` in bounded `4 MiB` batches (`internal/publicfs`) with file and directory `fsync`s (`objects-written`), atomically renames `head.json`, promotes `.tsuri/root.json` (`head-replaced`) and removes staging.
- `GC` walks the newest `Keep` manifests (default `2`) plus any pinned manifest digests and deletes unreferenced files from `--index-dir` while preserving `head.json`.
