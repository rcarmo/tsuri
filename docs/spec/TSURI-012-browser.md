# TSURI-012 browser client, bootstrap and runtime measurement

This document refines [SPEC.md §7](../SPEC.md) for the browser client, the bootstrap (TSURI-010, SC-022), browser parity of analysis and highlights (TSURI-003, TSURI-004), routed browser loading (TSURI-006) and the runtime decision (TSURI-012, SC-016). The runtime integration uses standard Go 1.27.1 WebAssembly in a Web Worker, with a WASI Preview1 adapter and JSPI suspension. Automatic GC is enabled. Memory and latency ceilings are set in the [browser runtime decision](../decisions/browser-runtime.md) and re-measured on the R65k corpus in phase M10. The browser shares the native Go query, analysis and format code; only I/O and the page API are JavaScript.

## Assets and provenance

| ID | Requirement | Basis |
|---|---|---|
| TSURI-012.1 | The client consists of `tsuri.js` (entry, an ES module), `worker.js`, `core.wasm` (Go 1.27.1, `GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`) and the source-controlled Preview1 adapter `wasm_exec.js`. They are published under `client/<build-id>/`, where `<build-id>` is the first 16 hex digits of the SHA-256 of the sorted lines `<name> <sha256>\n` of the four assets. `tsuri.js` and `worker.js` carry the digests of the files they load. | SPEC §6, §7 |
| TSURI-012.2 | The assets are prebuilt into `client/dist/` and embedded in Go package `client`. `client/dist/PROVENANCE.json` uses `tsuri-client-provenance-v2` and records the runtime (`go-wasip1-jspi`), exact Go version, the build flags, the SHA-256 of every asset and a SHA-256 over the sources that determine them (the client sources, the module's Go packages needed by `core.wasm` and `cmd/client-build`, `go.mod` and `go.sum`). A Go test fails when an asset or the source digest differs from the provenance; `make client` rebuilds. Building or installing the Go module uses the embedded assets and does not rebuild WASM or run Node or Rust. | SPEC §9 |
| TSURI-012.3 | A generation's manifest asset list contains the four client files with their path, digest and size (TSURI-005), and `head.json` names the entry in `client`. `build` adds the assets as uploads when the parent inventory lacks them; `search.Verify` reaches and checks them, so `export` copies them. A changed client changes the manifest and the head. `build.Options` may omit the client for library consumers that serve their own. | SPEC §6 |
| TSURI-012.4 | `web.Handler` serves `.js` as `text/javascript` and `.wasm` as `application/wasm` under `client/`, immutable. When the output has no `index.html`, `/` serves a built-in preview page with an inline bootstrap, a search box `#q`, a profile selector (default `en` when present) and a result list `#results`. The list's `data-state` is `idle`, `loading`, `done` or `error`; each result is an `li` whose first child is a link to the result URL, followed by its excerpt with marks. | SPEC §6, §9 |

## Bootstrap

| ID | Requirement | Basis |
|---|---|---|
| TSURI-012.5 | `client/bootstrap.js` implements contract `tsuri-bootstrap-v1` in at most 4 KiB. `TsuriBootstrap.load({head, trustedOrigin, trustedPrefix})` fetches the head with `cache: "no-cache"` and reads only `schema`, `format_major` and `client`. It never fetches or parses the manifest. | SPEC §6 |
| TSURI-012.6 | A head whose schema is not `tsuri-head-v1`, or that lacks a well-formed `client`, fails with code `upgrade_bootstrap` and a message naming the schema and asking for a newer bootstrap. `format_major` is not interpreted by the bootstrap. | SPEC §6 |
| TSURI-012.7 | The entry URL is the client path resolved against the head URL. It must have the trusted origin and a path beginning with the trusted prefix, with no `.` or `..` segment, query or fragment, otherwise `untrusted_client`. The bootstrap fetches the entry, checks its size and SHA-256 (`client_digest` on mismatch) and imports it from a `blob:` URL, then calls its `start({headURL, head, assetBase})`. | SPEC §6 |
| TSURI-012.8 | The entry supports format major 2. Another `format_major` fails with `incompatible_format` before the manifest is read. | SPEC §6 |

## Client API and worker

| ID | Requirement | Basis |
|---|---|---|
| TSURI-012.9 | `start` returns an object with `search(text, {profile, filters, sort, facets, page})` resolving to `{total, results, facets}`, where each result is `{id, score, data()}`; `data()` resolves to `{url, title, excerpt, highlights, subResults}`, with highlights as UTF-16 `{start, end}` ranges into `excerpt` and each sub-result `{title, url, excerpt, highlights}`; `highlightHTML(text, highlights)` returns HTML-escaped text with `<mark>` around each range; `analyseDocument(extraction)` and `analyseQuery(text, profile)` return the native analysis records; `profiles()` lists the manifest's language profiles; `stats()` returns `{requests, bytes}` fetched by the worker so far; `close()` terminates the worker. Errors reject with `{code, message}`, using the Go error codes. | SPEC §7 |
| TSURI-012.10 | The worker checks the digests of `wasm_exec.js` and `core.wasm` before evaluating them (`client_digest`). It holds one engine pinned as the native engine is (TSURI-008.6), with a ten-minute snapshot lifetime (`format.ClientSnapshotLifetime`). Before a lazy fetch after expiry it refreshes the head; references to a replaced generation fail with `inconsistent`. Native callers may explicitly select unbounded snapshots, but finite GC cannot protect those readers indefinitely. Head requests use `cache: "no-cache"`; other requests use the default cache. | SPEC §7 |
| TSURI-012.11 | `search` fetches only the head, manifest and the tree nodes, leaves and chunks on its routes (TSURI-006.10); fragments are fetched only by `data()`, and only that result's fragment. Lazy data also routes through the profile's statistics and values trees to validate the reference and locate its fragment. Objects already verified by the worker are not fetched again. | SPEC §7 |

Worker operations execute in arrival order, including `init`, `search` and `data`. Domain errors reject only their own call; later calls still execute. The worker must not overlap calls into the shared non-concurrent engine. The synchronous reactor uses scalar exports and explicit input/output buffer release, without Go Promise callbacks. JavaScript fetches and supplies missing objects between calls. It drives the engine's snapshot, query and data cursors directly, preserving the exact outstanding need, its token and its owning cursor. Supplied bytes are borrowed only during `Supply`; query references and field displays are serialised into independent output before the cursor is closed. `profiles()` reads the manifest's profile names. Filter-value listing drives a values-only query cursor and returns complete profile membership counts without reading member chunks, document statistics, values or fragments. All public object and fragment paths are content-addressed `objects/<digest>.cbor.gz`; manifests are `manifests/<digest>.cbor.gz`. Fetch admission accepts no other object namespace. Non-canonical paths, including trailing control characters, query strings and fragments, fail before a network request. SC-006 includes overlapping calls and failure recovery.

### Terminal worker lifecycle (TSURI-012.14)

Compilation and URL validation finish before a Worker is constructed. Construction failure revokes its Blob URL; every later startup failure terminates the worker exactly once. An initialisation rejection preserves its original error. A worker `error`, `messageerror`, invalid response envelope or unexpected Go runtime exit/rejection is terminal: pending and future transport calls reject with the first `worker_failed` cause, without posting further operations. `close()` is idempotent and rejects pending/future transport calls with `closed` unless a prior terminal cause already exists. Local profiles and successfully cached result data remain readable. No result registry is retained in the worker.

Responses are `{id, ok: true, value}` or `{id, ok: false, error: {code, message}}`, with a positive safe-integer id and non-empty string error fields. The two shapes do not mix value and error. Well-formed replies for unknown ids are ignored; malformed envelopes terminate the connection before removing a pending entry. A synchronous `DataCloneError` removes only its own pending entry and leaves the transport usable. Other send failures are terminal. Coded construction/compile errors retain their identity; uncoded boundary errors acquire a code.

The worker sends an out-of-band `{type: "terminal", error: {code: "worker_failed", message}}` on runtime failure. It fails outstanding/new requests exactly once and prevents queued operations entering the core. Late settlement cannot send another response. Reactor initialisation awaits `_initialize` exactly once through the Preview1 adapter before open. Export calls are promise-wrapped and serialised; fresh memory views are acquired after suspension. Missing JSPI fails startup explicitly. The adapter exposes no filesystem, sockets or environment and implements clock suspension without cross-origin isolation or forced GC. Export traps, unexpected imports, invalid ABI versions and protocol misuse are terminal; ordinary reactor error outputs permit the next queued call. Browser component regressions exercise these transitions without rebuilding WASM. They supplement rather than replace real-WASM SC-006 acceptance.

Queue admission limits, absolute watchdog deadlines, cancellable asset/body loading and request-byte limits remain unimplemented follow-up work. This lifecycle slice does not claim bounded queue memory or recovery from a CPU-stalled worker.

### Preview result loading

The preview displays five results initially and appends up to five on each **Load more** action. It calls `data()` only for the batch being displayed and uses the resolved data URL for links. The core still returns every compact match; this display limit is not engine pagination. Starting another search or clearing the query invalidates pending UI updates. Failed detail loads remain retryable without duplicating displayed items.

## Hot-postings browser closure (TSURI-012.15)

SC-028 exercises the client against a generation with canonical content-addressed objects and a chunked term (TSURI-006.5) with at least three posting chunks. Fixture construction uses the ordinary tree parameters, not reduced test-only chunk sizes. The matching and unrelated chunk descriptors are identified by decoding the generation's term and posting trees. Exact, prefix and phrase searches return the handwritten complete document-ID sets, with URLs resolved through data access and agree with native scores. Search loads every chunk of the matching term, skips unrelated postings and loads no fragment until result data is requested. A successful repeat makes no worker fetch.

A missing or same-size corrupt final block rejects the whole search with `fetch` or `digest_mismatch`, including prefix and phrase searches. The outer search error names the failed block; a worker HTTP 404 becomes `fetch` through the native reader's error wrapping. Retrying in the same worker requests the failed block and previously supplied blocks again; failed operations cannot commit their pending cache. After the host restores the block, the same worker returns complete results and remains usable. Fault responses and fixture objects use `Cache-Control: no-store` so browser HTTP caching cannot conceal worker-cache rollback. These checks establish closure and failure behaviour, not browser memory budgets.

## Measurement

| ID | Requirement | Basis |
|---|---|---|
| TSURI-012.12 | `make bench-browser` builds a corpus, publishes it, and runs the query suite in headless Chromium through the client. It writes a `tsuri-browser-report-v1` JSON report recording: runtime and toolchain versions; corpus identity (pages, source bytes); browser version; network profile; `measured: true`; each asset's stored and gzip-9 bytes and their total; language-data bytes (bundled in `core.wasm`, reported as such); per-query request counts and bytes; cold start (bootstrap call to ready); cold first-result and warm query latency p50 and p95; and peak memory with its `memory_method`: `performance.measureUserAgentSpecificMemory` on a cross-origin-isolated page where the browser offers it, otherwise the worker's wasm linear memory, which only grows and so is its peak, excluding the JavaScript heap. Compile-only sizes are reported under `static`, never as measured performance. | SPEC §7, §11 |
| TSURI-012.13 | The benchmark profile (corpus, query suite, browser, network) is `docs/decisions/browser-benchmark.json` and must be `agreed`. Budgets are read from `docs/decisions/browser-budgets.json`. A report passes only when every ratified budget is met, or when that file lists a reviewed exception for the failed budget with its reason, reviewer and date; `docs/decisions/browser-runtime.md` holds the measurements and rationale. With no ratified budgets the report fails with `unratified_budgets`. | SPEC §7, §11 |

Diagnostic runs may set `TSURI_BENCH_FIELDS=1` to add selected metadata fields and `TSURI_BENCH_PAGE_LIMIT=20` to select an engine page while retaining exact match totals. These modes record `searchable_fields` and `page_limit`, force a diagnostic verdict and preserve defaults when unset. Invalid settings fail before corpus preparation. Measured queries check page size, compact URL-free results and matched-field display when enabled.

Diagnostic runs may set `TSURI_BENCH_NO_ISOLATION=1` to omit COOP/COEP headers. They must verify the actual page isolation state, record `cross_origin_isolated`, and retain a diagnostic-only verdict even with otherwise ratified budgets. Other non-empty values are errors. The JSPI candidate has measured search without these headers in the exact engine builds listed in [browser-runtime.md](../decisions/browser-runtime.md); other browser versions require separate validation.

## Acceptance

| Scenario | Check |
|---|---|
| SC-001 | From a copy of the checkout's tracked and unignored files (`git ls-files -co --exclude-standard`), with a fresh home, offline module cache, Cgo disabled and an empty `PATH`, the CLI indexes and publishes `examples/site`; `tsuri serve` serves only the output; the preview page's search for "fishing" lists `/`; every request is a plain GET of `/` or a published file; no served file contains the state or site path, and state, staged and receipt paths are not found. |
| SC-003 | The worker's `analyseDocument` and `analyseQuery` equal the reviewed vectors and the native records for every document and query of each profile. |
| SC-004 | In the browser, the excerpt and sub-results of the highlight fixture equal the reviewed UTF-16 ranges, each display token is marked once, and `highlightHTML` of HTML-like text yields text nodes and `<mark>` elements only. |
| SC-006 | In a fresh browser context, a prefix spanning at least two term leaves fetches exactly the objects the native engine reads and no fragment. Unrelated term leaves are not requested. `data()` of the first result reads only its statistics/value routes and its fragment, matching the native request set. A repeated query makes no request and no worker fetch. All object paths use the canonical content-addressed namespace. |
| SC-016 | The report of TSURI-012.12 is produced from a browser run and is judged by TSURI-012.13. |
| SC-022 | A head naming format major 2 and a trusted entry loads the entry before any manifest request; an unsupported head schema fails with `upgrade_bootstrap`; entries outside the trusted origin or prefix fail with `untrusted_client` before any request for them. |

### Field display demonstration (SC-058)

Chromium must read a published EN/PT fixture through the ordinary
worker/WASM client. Title-only, metadata-only and body hits return field-labelled
lazy displays and profile-specific links. Phrases cannot cross field boundaries.
Filtering, exclusion, numeric descending sorting and next-page traversal preserve
live results. This isolated fixture does not replace the deployed body-only demo
or establish performance budgets.
