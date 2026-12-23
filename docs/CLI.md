# CLI, HTML attributes and deployment

Install the standalone binary (`CGO_ENABLED=0`, no runtime dependencies):

```sh
go install github.com/rcarmo/tsuri/cmd/tsuri@latest
```

Every command prints a single JSON object on `stdout` on success, or `{"error":{"code":…,"message":…}}` on `stderr` (exit code `2` for usage errors, `1` otherwise).

## Commands

```sh
# Index an HTML directory and publish atomically into --index-dir
tsuri update --state ./.tsuri-state --index-dir ./public/search --site ./public --complete \
  --metadata description,summary

# Query from the terminal (supports multi-profile merge, typeahead prefix, filters, sorts and trace)
tsuri search --index-dir ./public/search --profiles en,pt,ja --prefix auto "全文検索"

# Verify object closure (add --deep --state ... --site ... to verify full-rebuild byte identity)
tsuri check --index-dir ./public/search

# Prune unreferenced objects older than the last 2 published manifests
tsuri gc --state ./.tsuri-state --index-dir ./public/search --keep 2 --apply

# Export a self-contained copy of the live generation to an empty directory
tsuri export --index-dir ./public/search --dest ./dist-search

# Preview locally (renders <tsuri-search> at / when --index-dir has no index.html)
tsuri serve --index-dir ./public/search --addr 127.0.0.1:8080
```

`--state`, `--index-dir`, `--site` and `--dest` have no built-in defaults and must be pairwise disjoint after symlink resolution (`unsafe_path`). Keep `--state` outside every HTTP-served directory.

## HTML indexing attributes

Every `data-tsuri-*` attribute also accepts `data-pagefind-*` as an alias (`data-tsuri-*` wins if both appear on the same element):

| Attribute | Placement | Behaviour |
|---|---|---|
| `<html lang="…">` | `<html>` | Selects language profile by primary BCP 47 subtag (`en`, `pt`, `de`, `es`, `fr`, `it`, `nl`, `sv`, `no`/`nb`/`nn`, `da`, `fi`, `zh`, `ja`, `ko`, or `unknown`). |
| `data-tsuri-body` | Content root(s) | Restricts indexing on the page to marked subtrees (falls back to `<body>` when absent). |
| `data-tsuri-ignore` | Any element | Excludes the element's text, tokens and anchors from body indexing (`<nav>`, `<footer>`, `<script>`, `<style>`, `<form>`, `<svg>` and `<template>` are excluded automatically). |
| `data-tsuri-weight="0..10"` | Any element | Multiplies body token weight (`24` default; `h1`–`h6` default to `168`..`48`). |
| `data-tsuri-index-attrs="alt,title"` | Any element | Indexes listed attribute values before the element's text at the enclosing weight. |
| `data-tsuri-meta="name:value"` | Anywhere in document | Captures metadata (`--metadata name1,name2` indexes selected keys as searchable fields at weight `24`; `title` overrides page title at weight `48`). Without `:value`, uses the element's text. |
| `data-tsuri-filter="field:value"` | Anywhere in document | Adds `value` to the document's `field` filter set for `Any`/`All`/`None` predicates and facet counts. |
| `data-tsuri-sort="field:value"` | Anywhere in document | Sets a `number` or `string` sort key for `field` (all live documents carrying `field` must share the same inferred type). |
| `id="section-slug"` | `h1`–`h6` inside body | Creates heading anchors for deep-linked `#section-slug` sub-results. |

## JSON Lines record input (`--records FILE`)

Generators that already hold structured content can stream newline-delimited JSON instead of scanning HTML files:

```json
{"upsert":{"key":"posts/2026/cdc.html","url":"/posts/2026/cdc/","title":"CDC B-Trees","html":"<html lang=\"en\"><body><p>…</p></body></html>"}}
{"remove":"posts/2020/obsolete.html"}
```

Without `--complete`, omitted keys remain live. With `--complete`, any previously live key absent from the stream is removed.

## Two-pass `rsync` deployment and HTTP caching

Files under `objects/`, `manifests/` and `client/` are immutable content-addressed blobs, while `head.json` atomically switches readers to the new generation. Sync `--index-dir` to a static host in two passes so concurrent readers never fetch a `head.json` whose objects are still uploading:

```sh
# 1. Update local index and keep the last 2 generations for in-flight browser tabs
tsuri update --state /var/lib/site/tsuri-state --index-dir /var/www/site/search \
  --site /var/www/site --complete
tsuri gc --state /var/lib/site/tsuri-state --index-dir /var/www/site/search --keep 2 --apply

# 2. Pass 1: copy new immutable objects, manifests and client files without deleting old ones
rsync -a --exclude='/head.json' /var/www/site/search/ deploy@cdn-origin:/srv/http/site/search/

# 3. Pass 2: atomically replace head.json and delete unreferenced files after transfer completes
rsync -a --delay-updates --delete-after /var/www/site/search/ deploy@cdn-origin:/srv/http/site/search/
```

Configure static-host HTTP headers as follows:

- `/search/head.json`: `Cache-Control: no-cache, must-revalidate` (`application/json`)
- `/search/manifests/*.cbor.gz` and `/search/objects/*.cbor.gz`: `Cache-Control: public, max-age=31536000, immutable` (`application/octet-stream` — do **not** add `Content-Encoding: gzip` unless your server decompresses on the fly, as Tsuri verifies the SHA-256 of the stored `.cbor.gz` bytes)
- `/search/client/<build-id>/*.js` and `*.wasm`: `Cache-Control: public, max-age=31536000, immutable` (`text/javascript` and `application/wasm`, served with HTTP `Content-Encoding: gzip` or `br`)
