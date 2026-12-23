# Browser `<tsuri-search>` Web Component and JS API

Publishing an index writes four SHA-256-verified client assets (`tsuri.js`, `worker.js`, `wasm_exec.js`, `core.wasm`, `352.5 KiB` gzip-9 total) under `<index-dir>/client/<build-id>/`. Pages load them through `client.Bootstrap()` (`< 4 KiB` inline script), optionally paired with the `<tsuri-search>` custom element (`client.UI()`).

The WebAssembly core runs synchronously inside a standard Web Worker using WASI Preview 1 (`-scheduler=none`) across Chromium, Firefox and Safari/WebKit without JSPI or `COOP`/`COEP` cross-origin isolation headers.

## Drop-in `<tsuri-search>` Web Component

Inline `client.Bootstrap()` and `client.UI()` (or serve them from your static bundle) and place `<tsuri-search>` anywhere in the page:

```html
<!-- Inline search box with facets -->
<tsuri-search head="/search/head.json" prefix="/search/client/" facets autofocus></tsuri-search>

<!-- Or a compact trigger button opening a <dialog> modal on click or Cmd+K / Ctrl+K -->
<tsuri-search head="/search/head.json" prefix="/search/client/" modal shortcut="k" facets></tsuri-search>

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
| `placeholder` | `"Search…"` | Search input and modal trigger label |
| `modal` | absent | Renders a trigger button and opens a native `<dialog>` modal on click or shortcut |
| `shortcut` | `""` | Single key (e.g. `"k"`) bound to `⌘<key>` / `Ctrl+<key>` to focus or toggle modal |
| `facets` | absent | Displays interactive filter chips for indexed `data-tsuri-filter` fields |
| `page-size` | `"8"` | Results rendered per batch before clicking **Load more** |
| `debounce` | `"100"` | Input debounce in milliseconds |

Keyboard navigation supports `ArrowDown`, `ArrowUp`, `Enter` (opens selected result) and `Escape` (clears query, then closes modal).

### Styling (CSS custom properties)

`<tsuri-search>` renders in light DOM with scoped `.tsuri-ui-*` classes and automatic `prefers-color-scheme: dark` defaults. Override any token in CSS:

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

// Concurrent data() calls in the same microtask coalesce into one parallel Worker batch:
const items = await Promise.all(res.results.map(hit => hit.data()));
for (const item of items) {
  // item: { url, title, excerpt, highlights: [{start, end}], subResults: [...], fields?: [...] }
  const safeHTML = tsuri.highlightHTML(item.excerpt, item.highlights);
}

const profiles = await tsuri.profiles(); // e.g. ['en', 'ja', 'pt']
const stats = await tsuri.stats();       // { requests, bytes, wasmMemory }
tsuri.close();
```

If an unexpected WebAssembly trap (`worker_failed`) ever terminates the Worker, `TsuriBootstrap.load` clients automatically respawn a fresh Worker from the already-compiled `WebAssembly.Module` on the next call without re-downloading `core.wasm`.
