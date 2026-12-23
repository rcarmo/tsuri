# client

Package `client` embeds the prebuilt WebAssembly search bundle (`client/dist`), the `tsuri-bootstrap-v1` inline loader (`Bootstrap()`), the `<tsuri-search>` Web Component (`UI()`) and the `tsuri serve` preview page (`PreviewPage()`).

| Asset (`client/<build-id>/`) | Role |
|---|---|
| `tsuri.js` | Verified entry ES module; consumes parallel Wave-2 prefetches, defaults `search()` to `{ prefix: 'auto', page: { limit: 20 } }`, coalesces microtask `data()` batches and respawns trapped Workers. |
| `worker.js` | Standard Web Worker; fetches `.cbor.gz` objects with concurrency `24` and drives the synchronous WASI reactor. |
| `wasm_exec.js` | `1.5 KiB` gzip synchronous WASI Preview 1 shim (zero `poll_oneoff` or JSPI imports). |
| `core.wasm` | Shared `search`, `format`, `tree`, `analysis` (11 Snowball stemmers + CJK segmentation) and `internal/browsercore` compiled with TinyGo `0.45.0` (`go1.27.5`) and Binaryen `134` (`362.1 KiB` total client gzip-9). |

See [../docs/BROWSER.md](../docs/BROWSER.md) for `<tsuri-search>` attributes, CSS variables and JS API usage. Run `make client` whenever `client/src/*` or WASM-imported Go packages change, and commit `client/dist` separately from source changes.
