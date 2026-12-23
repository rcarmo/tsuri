# client

The browser client ([TSURI-012](../docs/spec/TSURI-012-browser-runtime.md), [browser-runtime decision](../docs/decisions/browser-runtime.md)). Publishing a generation writes four immutable assets under `client/<build-id>/` (~299.2 KiB gzip total) and records the entry in `head.json`:

| Asset | Role |
|---|---|
| `tsuri.js` | Entry module. Verifies sibling SHA-256 digests and byte lengths, prefetches `Manifest` and the active `ProfileIndex` in parallel with `core.wasm`, starts the Web Worker and coalesces microtask `result.data()` calls into batch requests. |
| `worker.js` | Standard Web Worker. Fetches `head.json`, `manifests/<digest>.cbor.gz` and `objects/<digest>.cbor.gz` with concurrency 24 and drives the synchronous WASI reactor. |
| `wasm_exec.js` | Minimal (~1.5 KiB gzip) synchronous WASI Preview 1 shim with zero `poll_oneoff`, `WebAssembly.Suspending` or `WebAssembly.promising` imports. |
| `core.wasm` | Packages `search`, `format`, `tree`, `analysis` and `internal/browsercore` compiled with TinyGo 0.45.0 and Binaryen 134 (`wasm-opt -Oz --converge`). |

Pages load the client through the inline bootstrap (`client.Bootstrap()`, schema `tsuri-bootstrap-v1`):

```html
<script>/* contents of client.Bootstrap() */</script>
<script>
TsuriBootstrap.load({ head: '/search/head.json', trustedOrigin: location.origin, trustedPrefix: '/search/client/' })
  .then(async tsuri => {
    const r = await tsuri.search('fishing', { profiles: ['en', 'pt'], prefix: 'auto', page: { limit: 10 } });
    const items = await Promise.all(r.results.map(hit => hit.data()));
    el.innerHTML = tsuri.highlightHTML(items[0].excerpt, items[0].highlights);
  });
</script>
```

## Security and wire contract

- `TsuriBootstrap.load` imports only `client/<16-hex>/tsuri.js` beneath `trustedPrefix` on `trustedOrigin` after verifying its size and SHA-256 against `head.json` (`upgrade_bootstrap`, `untrusted_client`, `client_digest`).
- `tsuri.js` rejects any index whose `format_major` differs from `3` (`incompatible_format`).
- `Reactor.NextBatch` exchanges packed `uint64` `(ptr, len)` span descriptors synchronously inside the Web Worker, running identically in Chromium, Firefox and WebKit without JSPI or `COOP`/`COEP` cross-origin isolation.
- `search(text, {profile, profiles, prefix, filters, sort, facets, page})` resolves to `{total, results, facets}` (pass `prefix: 'auto'` in interactive search boxes so partial words such as `"perfor"` match `"performance"`); each result has a self-contained reference so the Worker retains no server-side cursor state between calls.

## Rebuilding `client/dist`

`client/dist` is committed so `cmd/tsuri` and `go mod vendor` consumers build with standard Go alone. Run `make client` (TinyGo 0.45.0 on Go 1.27.5 with `GOEXPERIMENT=nojsonv2`, LLVM 22.1.4, Binaryen 134) whenever `client/src/*` or WASM-imported Go packages change; `go test ./client` verifies `PROVENANCE.json` against source digests. Commit `client/dist` separately from source changes.
