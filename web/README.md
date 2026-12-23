# web

Package `web` provides `web.Handler` (used by `tsuri serve`) and `web.Fetcher` (bounded HTTP `search.Fetcher` used by `cmd/tsuri`, kept separate from `search` so `core.wasm` never links `net/http`).

- `Handler` serves `GET` and `HEAD` requests for regular files beneath `--index-dir`, rejecting hidden segments and symlinks at every path component, serving `head.json` with `Cache-Control: no-cache, must-revalidate` and serving `manifests/`, `objects/` and `client/` as immutable.
- When `--index-dir` has no `index.html`, `/` serves `client.PreviewPage()` (`<tsuri-search>` with strict `Content-Security-Policy`).
