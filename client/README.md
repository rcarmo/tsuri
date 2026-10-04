# client

The browser client (TSURI-012). Publishing a generation with the CLI adds four assets under `client/<build-id>/` and names the entry in `head.json`:

| Asset | Role |
|---|---|
| `tsuri.js` | Entry module. Verifies the other three against digests written at build time, starts the worker and returns the client API. |
| `worker.js` | Worker. Fetches index objects below the index base and relays calls to the core. |
| `wasm_exec.js` | TinyGo's JavaScript runtime support. |
| `core.wasm` | Packages `search` and `analysis` built with TinyGo: the same query, ranking and analysis code as the CLI. |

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

The bootstrap loads only `client/<16 hex>/tsuri.js` below the trusted prefix on the trusted origin, and only when its size and SHA-256 match the head. Errors carry a `code`: `upgrade_bootstrap` for a head it does not understand, `untrusted_client` for any other entry path, `client_digest` for a mismatch. `search(text, {profile, filters, sort, facets})` resolves to `{total, results, facets}`. The worker holds each result set until the page can no longer reach its `data()` handles. The entry rejects an index of another format major with `incompatible_format`. The client also offers `profiles()`, `stats()`, `analyseDocument()`, `analyseQuery()` and `close()`.

`client/dist` holds the built assets, committed so the CLI builds with Go alone. `make client` rebuilds them with TinyGo and writes `PROVENANCE.json`; `go test ./client` fails when they are stale. `make browser` runs the browser scenarios and `make bench-browser` writes a measurement report.
