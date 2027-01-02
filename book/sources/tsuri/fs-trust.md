# Filesystem trust boundaries

Tsuri's local filesystem writers and fetchers execute with the calling process's permissions. Keep private `--state` and scratch directories outside every HTTP-served root, and enforce untrusted byte validation at the disk and network read boundary ([trust-boundary decision](decisions/trust-boundary.md)).

| Component | Path and link behaviour | Caller obligation |
|---|---|---|
| `internal/publicfs` & `publish.Publish` | Confines `--index-dir` mutations (`objects/`, `manifests/`, `client/`, atomic `head.json` rename) under `internal/dirlock` (`flock`) and rejects symlinks, non-regular files and overlapping `--state` / `--index-dir` / `--site` trees. | Supply a dedicated `--index-dir` owned by the local writer; never point `--state` inside a served directory. |
| `state.Store` | Owns `.tsuri` (`root.json`, `journal.json`, `ids.bin`, `records.bin`) under `dirlock`; validates magic/version headers and digests when opening cached state. | Treat `--state` as private local storage; do not expose it over HTTP or share it across concurrent hosts without POSIX `flock` semantics. |
| `search.DirFetcher` | Confines reads beneath the root, rejects symbolic links below it and enforces byte limits. `search` verifies SHA-256 digests and Format Major 3 schemas. | Supply a trusted local `--index-dir` or use `web.NewHTTPFetcher` for remote origins. |
| CLI site scan | Rejects symbolic links and non-regular files and verifies opened-file identity (`sameFile`); aborts `--complete` deletions on any unreadable entry (`incomplete_input`). | Pass `--complete` only when scanning the full live site root. |
| `web.Handler` | Serves only regular files beneath `--index-dir`, rejecting hidden path segments and symbolic links at every component. | Use `tsuri serve` for local preview; deploy production static files behind a standard HTTP server or CDN via two-pass `rsync --delete-after`. |
