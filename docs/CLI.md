# CLI, HTML attributes and deployment

Install the standalone CLI (`CGO_ENABLED=0`, no runtime dependencies):

```sh
go install github.com/rcarmo/tsuri/cmd/tsuri@latest
```

Every command writes one JSON object to `stdout` on success (exit code `0`), or `{"error":{"code":…,"message":…}}` to `stderr` (`2` for flag usage errors, `1` for runtime errors).

## Commands

```sh
# Index an HTML directory and publish atomically into --index-dir
tsuri update --state ./.tsuri-state --index-dir ./public/search --site ./public --complete \
  --metadata description,summary

# Query from the terminal (supports multi-profile merge, typeahead prefix, filters, sorts and --trace)
tsuri search --index-dir ./public/search --profiles en,pt,ja --prefix auto "静的サイト検索"

# Verify object digests and tree invariants (add --deep --state ... --site ... to verify full-rebuild byte identity)
tsuri check --index-dir ./public/search

# Delete unreferenced objects older than the newest 2 published manifests
tsuri gc --state ./.tsuri-state --index-dir ./public/search --keep 2 --apply

# Export a self-contained copy of the live generation to an empty directory
tsuri export --index-dir ./public/search --dest ./dist-search

# Preview locally (renders <tsuri-search> at / when --index-dir has no index.html)
tsuri serve --index-dir ./public/search --addr 127.0.0.1:8080
```

`--state`, `--index-dir`, `--site` and `--dest` have no default paths and must not overlap after symlink resolution (`unsafe_path`). Keep `--state` outside every HTTP-served directory.

## HTML indexing attributes

Every `data-tsuri-*` attribute accepts `data-pagefind-*` as an alias (`data-tsuri-*` takes precedence when both appear on one element):

| Attribute | Placement | Behaviour |
|---|---|---|
| `<html lang="…">` | `<html>` | Selects the language profile by primary BCP 47 subtag (`en`, `pt`, `de`, `es`, `fr`, `it`, `nl`, `sv`, `no`/`nb`/`nn`, `da`, `fi`, `zh`, `ja`, `ko`, or `unknown`). |
| `data-tsuri-body` | Content root(s) | Restricts body indexing on the page to marked subtrees (uses `<body>` when absent). |
| `data-tsuri-ignore` | Any element | Excludes the element's text, tokens and anchors from body indexing (`<nav>`, `<footer>`, `<script>`, `<style>`, `<form>`, `<svg>` and `<template>` are excluded automatically). |
| `data-tsuri-weight="0..10"` | Any element | Multiplies body token weight (`24` default; `h1`–`h6` default to `168`..`48`). |
| `data-tsuri-index-attrs="alt,title"` | Any element | Indexes listed attribute values before the element's text at the enclosing weight. |
| `data-tsuri-meta="name:value"` | Anywhere in document | Captures metadata (`--metadata name1,name2` indexes selected keys as searchable fields at weight `24`; `title` overrides the page title at weight `48`). Without `:value`, reads the element's text. |
| `data-tsuri-filter="field:value"` | Anywhere in document | Adds `value` to the document's `field` filter set for `Any` / `All` / `None` predicates and facet counts. |
| `data-tsuri-sort="field:value"` | Anywhere in document | Sets a `number` or `string` sort key for `field` (all live documents carrying `field` must share one inferred type). |
| `id="section-slug"` | `h1`–`h6` inside body | Records heading anchors for deep-linked `#section-slug` sub-results. |

## JSON Lines record input (`--records FILE`)

Static generators that already hold structured content can stream newline-delimited JSON instead of writing HTML files first:

```json
{"upsert":{"key":"posts/2026/cdc.html","url":"/posts/2026/cdc/","title":"CDC B-Trees","html":"<html lang=\"en\"><body><p>…</p></body></html>"}}
{"remove":"posts/2020/obsolete.html"}
```

Without `--complete`, omitted keys remain live. With `--complete`, any previously live key absent from the stream is removed.

## Two-pass `rsync` deployment and HTTP caching

Files under `objects/`, `manifests/` and `client/` are immutable SHA-256-named blobs. `head.json` switches new readers to the latest generation. Sync `--index-dir` to a remote host in two passes so open browser tabs never see a `head.json` whose objects are still uploading:

```mermaid
sequenceDiagram
    participant CI as Build host
    participant CDN as Static host / CDN
    participant Tab as Open browser tab (Gen N-1)
    CI->>CI: tsuri update && tsuri gc --keep 2 --apply
    CI->>CDN: Pass 1: rsync --exclude='/head.json' (upload Gen N blobs)
    Tab->>CDN: GET objects/<gen-N-1>.cbor.gz (still present)
    CI->>CDN: Pass 2: rsync --delay-updates --delete-after (swap head.json, prune Gen N-2)
```

```sh
# 1. Update local index and retain the newest 2 generations for open tabs
tsuri update --state /var/lib/site/tsuri-state --index-dir /var/www/site/search \
  --site /var/www/site --complete
tsuri gc --state /var/lib/site/tsuri-state --index-dir /var/www/site/search --keep 2 --apply

# 2. Pass 1: upload new immutable objects, manifests and client files without deleting old ones
rsync -a --exclude='/head.json' /var/www/site/search/ deploy@cdn-origin:/srv/http/site/search/

# 3. Pass 2: replace head.json and delete expired Gen N-2 files after upload finishes
rsync -a --delay-updates --delete-after /var/www/site/search/ deploy@cdn-origin:/srv/http/site/search/
```

Recommended HTTP response headers:

| Path pattern | `Cache-Control` | `Content-Type` and compression notes |
|---|---|---|
| `/search/head.json` | `no-cache, must-revalidate` | `application/json` |
| `/search/manifests/*.cbor.gz`, `/search/objects/*.cbor.gz` | `public, max-age=31536000, immutable` | `application/octet-stream`; serve stored bytes as-is without `Content-Encoding: gzip`, because the client checks SHA-256 over the `.cbor.gz` payload |
| `/search/client/<build-id>/*.js`, `*.wasm` | `public, max-age=31536000, immutable` | `text/javascript` and `application/wasm`; enable HTTP `Content-Encoding: gzip` or `br` |
