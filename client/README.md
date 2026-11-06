# client

The browser client (TSURI-012). Publishing a generation with the CLI adds four assets under `client/<build-id>/` and names the entry in `head.json`:

| Asset | Role |
|---|---|
| `tsuri.js` | Entry module. Verifies the other three against digests written at build time, starts the worker and returns the client API. |
| `worker.js` | Worker. Fetches the head, manifest and tree objects below the index base and relays calls to the core. |
| `wasm_exec.js` | Source-controlled WASI Preview1 adapter with JSPI clock suspension. |
| `core.wasm` | Packages `search` and `analysis` built with TinyGo 0.44.0 and optimised with Binaryen 131: the same query, ranking and analysis code as the CLI. |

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

The reactor drives the core's snapshot, query and data cursors through scalar `Next`/`Supply` calls. Each supply belongs to its outstanding token; input bytes are borrowed only during that call. Query references and field displays are encoded into independent output before the cursor closes. The worker admits only `head.json`, `manifests/<digest>.cbor.gz` and `objects/<digest>.cbor.gz`, with lower-case SHA-256 digests. Lazy data uses the manifest page table to fetch and validate only the selected fragment.

`client/dist` holds the built assets, committed so the CLI builds with Go alone. `make client` rebuilds them with TinyGo 0.44.0 (Go 1.27.1, LLVM 22.1.4), using `-target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath`, then Binaryen 131 `wasm-opt -Oz --converge`. `TINYGO` and `WASM_OPT` select the installed executables. Both tools are required only to rebuild the embedded client; native indexing uses ordinary Go. The build pins `GOEXPERIMENT=nojsonv2` to keep the smaller implementation behind the `encoding/json` compatibility API; unexpected internal panics trap. The builder writes the Go experiment, runtime, both tool commands and versions, and source hashes in `PROVENANCE.json`; `go test ./client` fails when they are stale. Missing JSPI rejects startup; cross-origin isolation and forced collection are not required. `make client-browser-check` runs the focused browser contracts and three-engine checks. `make browser` is the complete selected root BDD browser gate; `make bench-browser` writes a measurement report.

Library callers supply the assets through `build.Options.Client`; the CLI always includes the embedded bundle. Keep regenerated assets in a separate commit from source changes, after their provenance has been checked.

## Diagnostic compiler comparison

The optional compiler comparison builds diagnostic Go and TinyGo variants into
the disposable worktree root without replacing `client/dist`. Release budgets
require the full reference corpus.

```sh
make wasm-toolchain-build TINYGO=/path/to/tinygo WASM_OPT=/path/to/wasm-opt
make wasm-toolchain-fixture
make wasm-toolchain-benchmark
```

These targets use the existing portable `TSURI_TMP_ROOT` policy and
`TINYGOCACHE`; `TOOLCHAIN_BUILD` and `TOOLCHAIN_REPORT` can select other scoped
build/report paths. Playwright uses `PLAYWRIGHT_BROWSERS_PATH`.

The fixture is the seeded 1,000-page prefix of the R65k profile. Seven queries
cover EN/PT common terms, conjunction, a broad prefix, phrase, filter-only and
filtered sort. Each compiler uses the same index roots and native expected
counts, IDs, scores, order and lazy URLs. The diagnostic build exports heap and
GC counters. Two cold-worker rounds rotate compiler order; the second records
15 warm samples after three warmups. Startup covers `start()` through opening
the index, not browser launch or entry-module import. Network is loopback with
HTTP caching disabled; workers share one browser page per engine. Heap and GC
counters include the lazy detail checks outside query timers. No CPU/heap
profiles are captured.

TinyGo 0.44.0 works with the existing reactor ABI when built with
`-target=wasip1 -buildmode=c-shared -scheduler=none`. Its default Asyncify build
imports sockets outside the worker's allowlist. `-opt=2` favours speed;
`-opt=z` reduces size. The fourth diagnostic variant applies
`wasm-opt -O3 --converge` to the `-opt=2` module without fast-math flags.

TinyGo's `debug.SetMemoryLimit` and `debug.SetGCPercent` do not control its GC.
Successful small-corpus checks therefore do not establish the ordinary Go
runtime's memory behaviour, large-corpus safety or a universal latency win.
To run the existing three-engine acceptance suite against an explicit candidate
without changing distribution files, set
`TSURI_EXPERIMENT_WASM` to its absolute path. The fixture generator reassembles
the entry, sibling hashes, build identity and manifest assets normally; it does
not bypass validation.
