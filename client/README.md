# client

The browser client (TSURI-012). Publishing a generation with the CLI adds four assets under `client/<build-id>/` and names the entry in `head.json`:

| Asset | Role |
|---|---|
| `tsuri.js` | Entry module. Verifies the other three against digests written at build time, starts the worker and returns the client API. |
| `worker.js` | Worker. Fetches the head, manifest and tree objects below the index base and relays calls to the core. |
| `wasm_exec.js` | Source-controlled WASI Preview1 adapter with JSPI clock suspension. |
| `core.wasm` | Packages `search` and `analysis` built with Go 1.27.1: the same query, ranking and analysis code as the CLI. |

A page loads them through the inline bootstrap, `tsuri-bootstrap-v1` (`client.Bootstrap()`):

```html
<script>/* contents of client.Bootstrap() */</script>
<script>
TsuriBootstrap.load({ head: '/search/head.json', trustedOrigin: location.origin, trustedPrefix: '/search/client/' })
  .then(async tsuri => {
    const r = await tsuri.search('fishing', { profile: 'en' });
    const d = await r.results[0].data();   // url, title, excerpt, highlights, subResults
    el.innerHTML = tsuri.highlightHTML(d.excerpt, d.highlights);
  });
</script>
```

The bootstrap loads only `client/<16 hex>/tsuri.js` below the trusted prefix on the trusted origin, and only when its size and SHA-256 match the head. Errors carry a `code`: `upgrade_bootstrap` for a head it does not understand, `untrusted_client` for any other entry path, `client_digest` for a mismatch. `search(text, {profile, filters, sort, facets, page})` resolves to `{total, results, facets}`. Each result has a generation-bound lazy reference; the worker retains no result registry. The entry rejects an index of another format major with `incompatible_format`. The client also offers `profiles()`, `stats()`, `analyseDocument()`, `analyseQuery()` and `close()`.

The reactor drives the core's snapshot, query and data cursors through scalar `Next`/`Supply` calls. Each supply belongs to its outstanding token; input bytes are borrowed only during that call. Query references and field displays are encoded into independent output before the cursor closes. The worker admits only `head.json`, `manifests/<digest>.cbor.gz` and `objects/<digest>.cbor.gz`, with lower-case SHA-256 digests. Lazy data validates statistics and values before fetching the selected fragment.

`client/dist` holds the built assets, committed so the CLI builds with Go alone. `make client` rebuilds them with Go 1.27.1 (`GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`) and writes runtime, toolchain, flags and source hashes in `PROVENANCE.json`; `go test ./client` fails when they are stale. Missing JSPI rejects startup; cross-origin isolation and forced collection are not required. `make browser` runs the browser scenarios and `make bench-browser` writes a measurement report.

Library callers bundle the assets with `WithClient`; the CLI always includes the embedded bundle. Keep regenerated assets in a separate commit from source changes, after their provenance has been checked.
