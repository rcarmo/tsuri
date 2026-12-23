# Browser `<tsuri-search>` Web Component and JavaScript API

Publishing an index writes four SHA-256-verified client files (`tsuri.js`, `worker.js`, `wasm_exec.js` and `core.wasm`, `362.1 KiB` gzip-9 total) under `<index-dir>/client/<build-id>/`. Pages load them through `client.Bootstrap()` (`< 4 KiB` inline loader), optionally paired with the `<tsuri-search>` custom element (`client.UI()`).

The WebAssembly core runs synchronously inside a standard Web Worker using WASI Preview 1 (`-scheduler=none`) across Chromium, Firefox and Safari/WebKit without JSPI or `COOP`/`COEP` cross-origin isolation headers.

```mermaid
sequenceDiagram
    participant Page as Main thread (bootstrap / UI)
    participant Worker as Web Worker (core.wasm)
    participant Host as Static host / CDN
    Page->>Host: Wave 1: GET head.json
    Page->>Host: Wave 2: parallel GET tsuri.js, worker.js, wasm_exec.js, core.wasm, Manifest, ProfileIndex
    Page->>Worker: Transfer compiled WebAssembly.Module + prefetched index bytes
    Page->>Worker: search("perfor", { prefix: "auto", page: { limit: 20 } })
    Worker->>Host: Parallel GET TermLeaf / PostingChunk wave (concurrency 24)
    Worker-->>Page: Compact ranked hits (DocID, score, positions)
    Page->>Worker: Coalesced dataBatch([ref0..ref7])
    Worker->>Host: Wave 1: PageLeafs -> Wave 2: Fragments (SHA-256 verified)
    Worker-->>Page: Excerpts, UTF-16 highlights and #anchor sub-results
```

## Drop-in `<tsuri-search>` Web Component

Include `client.Bootstrap()` and `client.UI()` in your template or static JS bundle, then place `<tsuri-search>` in the page:

```html
<!-- Inline search box with facet filter chips -->
<tsuri-search head="/search/head.json" facets autofocus></tsuri-search>

<!-- Or a trigger button that opens a <dialog> modal on click or Cmd+K / Ctrl+K -->
<tsuri-search head="/search/head.json" modal shortcut="k" facets></tsuri-search>

<script>/* client.Bootstrap() */</script>
<script>/* client.UI() */</script>
```

### Attributes

| Attribute | Default | Effect |
|---|---|---|
| `head` | `"/search/head.json"` | URL or path to `head.json` |
| `prefix` | `<head-dir>/client/` | Trusted path prefix under which `client/<build-id>/tsuri.js` must reside |
| `origin` | `location.origin` | Trusted origin for client scripts |
| `profile` | `"all"` (when `>1` profile) | `"all"` merges all index language profiles; or pin `"en"`, `"pt"`, `"ja"`, etc. |
| `placeholder` | `"Search…"` | Search input and modal trigger button label |
| `modal` | absent | Renders a trigger button and opens a native `<dialog>` modal on click or shortcut |
| `shortcut` | `""` | Single key (such as `"k"`) bound to `⌘<key>` / `Ctrl+<key>` to focus or toggle the modal |
| `facets` | absent | Displays interactive filter chips for indexed `data-tsuri-filter` fields |
| `page-size` | `"8"` | Results rendered per batch before clicking `Load more` |
| `debounce` | `"100"` | Input debounce in milliseconds |

Keyboard navigation supports `ArrowDown`, `ArrowUp`, `Enter` (opens the active result) and `Escape` (clears the input first, then closes the modal).

### Styling (CSS custom properties)

`<tsuri-search>` renders in light DOM with scoped `.tsuri-ui-*` classes and automatic `prefers-color-scheme: dark` defaults:

```css
tsuri-search {
  --tsuri-ui-bg: #ffffff;
  --tsuri-ui-fg: #18181b;
  --tsuri-ui-muted: #71717a;
  --tsuri-ui-border: #e4e4e7;
  --tsuri-ui-card: #f8fafc;
  --tsuri-ui-accent: #2563eb;
  --tsuri-ui-mark-bg: #fef08a;
  --tsuri-ui-mark-fg: #18181b;
  --tsuri-ui-radius: 8px;
  --tsuri-ui-font: system-ui, sans-serif;
}
```

## Headless JavaScript API (`TsuriBootstrap.load`)

```js
const tsuri = await TsuriBootstrap.load({
  head: '/search/head.json',
  trustedOrigin: location.origin,
  trustedPrefix: '/search/client/',
  profile: 'en', // optional hint to prefetch one ProfileIndex during bootstrap
});

const res = await tsuri.search('perfor', {
  profiles: ['en', 'pt'],                      // or profile: 'en'
  prefix: 'auto',                              // default: 'auto' ('explicit' | 'last' | 'auto' | 'all')
  filters: [{ field: 'category', any: ['guide'] }],
  sort: { field: 'updated', descending: true },
  facets: true,
  page: { offset: 0, limit: 20 },              // default: { limit: 20 }; pass null for unbounded
});

// Concurrent data() calls in the same microtask coalesce into one Worker batch:
const items = await Promise.all(res.results.map(hit => hit.data()));
for (const item of items) {
  // item: { url, title, excerpt, highlights: [{start, end}], subResults: [...], fields?: [...] }
  const safeHTML = tsuri.highlightHTML(item.excerpt, item.highlights);
}

const profiles = await tsuri.profiles(); // e.g. ['en', 'ja', 'pt']
const stats = await tsuri.stats();       // { requests, bytes, wasmMemory }
tsuri.close();
```

If an unexpected WebAssembly trap (`worker_failed`) terminates the Worker, clients loaded through `TsuriBootstrap.load` respawn a fresh Worker from the compiled `WebAssembly.Module` on the next call without re-downloading `core.wasm`.
