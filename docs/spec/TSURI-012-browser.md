# TSURI-012 browser client, `<tsuri-search>` and runtime measurement

Defines package `client`, `client/src/{bootstrap,tsuri,worker,wasm_exec,ui}.js`, `cmd/client-build` and `make bench-browser`.

## Client bundle and provenance (`TSURI-012.1`–`012.4`)

- Published generations write four immutable assets under `client/<16-hex-build-id>/`: `tsuri.js`, `worker.js`, `wasm_exec.js` (`1.5 KiB` gzip synchronous WASI Preview 1 shim with zero `poll_oneoff` or JSPI imports) and `core.wasm` (compiled from `./client/go-core` with TinyGo `0.45.0`, `go1.27.5`, `LLVM 22.1.4`, `GOEXPERIMENT=nojsonv2`, `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath` and Binaryen `134` `wasm-opt -Oz --converge`).
- `client/dist/PROVENANCE.json` (`tsuri-client-provenance-v3`, runtime `"tinygo-wasip1"`) pins compiler versions, commands, asset digests/sizes and the `internal/clientsrc` input digest; `go test ./client` fails if `client/dist` is stale or if `core.wasm` links `net/http`, `crypto/tls`, `regexp`, `encoding/json` or `github.com/rivo/uniseg`.

## Bootstrap, client API and `<tsuri-search>` (`TSURI-012.5`–`012.11`)

- `client.Bootstrap()` (`tsuri-bootstrap-v1`, `≤ 4,096 B`) fetches `head.json` (`cache: "no-cache"`), verifies `client/<16-hex>/tsuri.js` lies under `trustedOrigin` + `trustedPrefix`, pre-starts parallel Wave-2 fetches for sibling assets, `Manifest` and the active `ProfileIndex` on Format Major 3 heads (aborting via `AbortController` if entry SHA-256 verification fails), and imports `tsuri.js` from a `blob:` URL.
- `tsuri.js` rejects `format_major !== 3` (`incompatible_format`), verifies SHA-256 digests and sizes of `core.wasm`, `wasm_exec.js` and `worker.js`, compiles `core.wasm` asynchronously, runs the Worker with HTTP concurrency `24`, coalesces microtask `result.data()` calls into `dataBatch`, defaults `search(text, options)` to `{ prefix: 'auto', page: { limit: 20 } }`, and automatically respawns the Worker on subsequent calls if an unexpected trap occurs (`recover !== false`).
- `client.UI()` registers the `<tsuri-search>` custom element (used by `client.PreviewPage()` in `tsuri serve`), providing light/dark CSS custom properties, debounced typeahead, `ArrowUp`/`ArrowDown`/`Enter`/`Escape` navigation, optional `modal` `<dialog>` + `⌘K`/`Ctrl+K` shortcut, facet chips, section sub-results and safe HTTP(S)-only links.
