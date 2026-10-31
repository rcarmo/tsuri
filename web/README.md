# web

`web.Handler` serves a public output directory as static files for `tsuri serve` and tests: `GET` and `HEAD` only, no hidden paths or symbolic links, `head.json` revalidated, content-addressed objects and client assets immutable, `.wasm` as `application/wasm`. When the output has no `index.html`, `/` serves the built-in search preview page from package `client` (TSURI-012.4).

`head.json` omits `Last-Modified` and ignores date validators so publications within one second cannot reuse a stale head. Other files retain ordinary date-based conditional requests.

`web.Fetcher` reads an output over HTTP for `tsuri check`, `export` and `search --url`. It lives here so package `search`, and the browser core built from it, do not link `net/http`.

The browser client itself is in [`client`](../client/README.md).
