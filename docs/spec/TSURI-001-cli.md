# TSURI-001 standalone CLI, directory scanning and export

This document refines [SPEC.md §9 and §10](../SPEC.md) for `cmd/tsuri`, package `web` and the embedding example. It freezes the CLI commands, flags, input schemas, output and errors, the directory scan, complete exports and the local static server. The browser client, bootstrap and client assets are specified in TSURI-012.

## Commands

Every command takes flags only in `--name value` or `--name=value` form, then the positional arguments it documents. Unknown flags, missing required flags, repeated single-value flags, invalid values and unexpected positional arguments fail with `usage`. Paths may be relative to the working directory.

| Command | Flags and arguments | Effect |
|---|---|---|
| `prepare` | `--state DIR` and exactly one of `--site DIR` or `--records FILE`; optional `--complete`, `--lineage NAME` (default `tsuri`), `--metadata NAME,NAME` | Builds the change set (TSURI-001.3–001.6) and prepares the next generation (TSURI-007.6), writing the candidate and `STATE/plan.json` (TSURI-001.7). Performs no public write. |
| `publish` | `--state DIR --out DIR`, optional `--dry-run` | Publishes the prepared candidate into `--out` with the local-filesystem publisher (TSURI-007), then commits the receipt. `--dry-run` validates the plan and writes nothing. |
| `update` | The union of the `prepare` and `publish` flags | `prepare` then `publish`. An unchanged plan skips publication. Prints the plan, receipt and counters as one object. |
| `recover` | `--state DIR --out DIR` | Runs verification-only recovery of an interrupted publication and commits its receipt. |
| `rollback` | `--state DIR --out DIR` | Conditionally restores the parent head of an unverified publication. |
| `check` | `--out DIR`; or `--deep --state DIR --out DIR` with `--site DIR` or `--records FILE` | Verifies the generation the head names (TSURI-006.14) and lists its reachable paths. `--deep` also runs the rebuild audit (TSURI-007.10). |
| `search` | `--out DIR`, optional `--profile P` (default `en`), `--filter FIELD:VALUE` (repeatable; any-of per field), `--exclude FIELD:VALUE` (repeatable), `--sort FIELD` or `--sort FIELD:desc`, `--facets`, `--trace`, `--limit N` (default 10, 1–1000); one positional `QUERY` (may be empty) | Explains a query: results with URL, score, positions, excerpt and UTF-16 highlight ranges, plus facets when requested. |
| `export` | `--out DIR --dest DIR` | Writes a complete export (TSURI-001.9). |
| `gc` | `--state DIR --out DIR --retention D --lifetime D --grace D`, optional `--retain MANIFEST-PATH` (repeatable), `--apply` | Prints the `PlanGC` plan (TSURI-008.5); `--apply` executes it with `CollectGarbage`. A retained manifest must name a retained generation, otherwise `usage`. Durations use Go syntax (`90m`, `48h`). |
| `serve` | `--out DIR`, optional `--addr HOST:PORT` (default `127.0.0.1:8080`) | Serves the public output with package `web` until interrupted. |
| `version` | none | Prints the CLI, format, analyser and ranking versions. |

The standalone checkout fixture builds its browser client from source using Go alone before preparing the example. Normal client builds use `-trimpath`; published WASM must not embed private checkout paths. Generated distribution files are not a substitute for this source-build check (SC-001).

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-001.1 | Success prints one JSON object on standard output and exits 0. Failure prints `{"error":{"code":…,"message":…}}` on standard error and exits 2 for `usage` and 1 otherwise. Codes from packages `state`, `build`, `publish`, `search` and `format` pass through unchanged; the CLI adds `usage`, `incomplete_input`, `unsafe_path`, `invalid_records`, `nothing_staged` and `dest_not_empty`, and reports any other failure as `failed`. | SPEC §9 |
| TSURI-001.2 | The site, state, output and destination directories are resolved through symbolic links and must be pairwise disjoint: none may equal or contain another, otherwise `unsafe_path`. | SPEC §9 |
| TSURI-001.3 | A site scan walks the site root without following links. Entries whose name starts with `.` are skipped with their subtrees. A symbolic link or other non-regular, non-directory entry fails with `unsafe_path`. Files ending in `.html` or `.htm` are pages; other files are ignored. HTML extraction accepts at most 8 MiB (`analysis.MaxHTMLBytes`); larger pages fail with `incomplete_input`. The scan's bounded file reader has a separate 16 MiB cap. Any error reading a directory or page fails with `incomplete_input`; nothing is staged, and the published state, head and existing staged plan are unchanged. | SPEC §9 |
| TSURI-001.4 | A page's source key is its slash-separated path relative to the root. Its URL is `/` plus that path, except that a final `index.html` or `index.htm` is dropped (`a/index.html` → `/a/`, `index.html` → `/`). URL path escaping preserves literal filename characters without changing source keys or slash separators (`a#b.html` → `/a%23b.html`, `a%20b.html` → `/a%2520b.html`). Its title is the `title` metadata field, else the whitespace-collapsed text of the document's first `title` element outside the body, else the text of its first `h1` anchor, else its URL. A record's explicit title is used as given. It is extracted with `ExtractHTML`. | SPEC §9 |
| TSURI-001.5 | Without `--complete` a scan only upserts: live documents that the scan did not find stay live. With `--complete` the caller declares the scan (or records file) a complete snapshot, and every live source key not in it is removed. `--metadata` (comma-separated, single-use) sets the selected metadata fields; omitting it keeps the published selection, and changing it requires `--complete` (TSURI-007.2). Body and title are always indexed. | SPEC §9 |
| TSURI-001.6 | A records file is JSON Lines; blank lines are skipped. Each line is exactly one of `{"upsert":{"key":K,"url":U,"title":T,"html":H}}` or `{"remove":K}`, decoded strictly, with non-empty `key` and `url`. A malformed line fails with `invalid_records` naming its line number. Removals are explicit; without `--complete`, records never infer deletions. | SPEC §9 |
| TSURI-001.7 | `prepare` writes a changed plan as the store's candidate (TSURI-007.6) and `STATE/plan.json`, replacing any previous unpublished candidate only after the new one is complete. An unchanged plan writes nothing and removes a previous unpublished candidate. Its output is the plan (lineage, revision, manifest, uploads, released count, counters) and `"unchanged"`. A blocking journal fails with `blocked`. `publish` without a candidate fails with `nothing_staged`. | SPEC §8 |
| TSURI-001.8 | `publish` checks the plan against the published state (`CheckPlan`) and publishes it with head-last ordering; it commits only a verified receipt. Its output is the receipt and report. The private state directory is never written into the output. | SPEC §8 |
| TSURI-001.9 | `export` verifies the generation in `--out`, then copies exactly its reachable paths, including `head.json`, into `--dest`, which must be missing or empty (`dest_not_empty`). It then verifies `--dest` alone and checks every copied object's SHA-256 against its path. Its output lists the paths and total bytes. An export holds no private state, plan or receipt. | SPEC §9 |
| TSURI-001.10 | `web.Handler(dir)` serves files under `dir` for `GET` and `HEAD` only. `/` serves `index.html`. It refuses paths with a segment starting with `.`, directories and symbolic links at any segment (404), and other methods (405). `head.json` is served with `Cache-Control: no-cache, must-revalidate` and no `Last-Modified` validator. Publications within one second must not reuse a stale head: date-conditional GET/HEAD requests, including validators cached from an older server, receive status 200; files under `manifests/` and `objects/` are served immutable as `application/octet-stream`. | SPEC §6, §9 |
| TSURI-001.11 | `web.Fetcher{Base, Client}` implements `search.Fetcher` over HTTP `GET` of `Base` plus the path. A non-200 status fails; a missing file maps to `fs.ErrNotExist`. It reads at most the limit plus one byte. Package `search` must not import `net/http`, so the browser query core does not link it. | SPEC §9 |
| TSURI-001.12 | `examples/embed` is a runnable consumer of the public API only: it reads JSON records (key, URL, title, optional language and an HTML fragment, wrapped in memory in a document declaring the record's language or the `-language` default `en`), prepares through `build.PrepareStore`, publishes through `publish.Publish`, and commits through `DirStore.Commit` only when the receipt is verified and not a dry run. It prints the work counters and whether the checkpoint was promoted. Neither it nor any non-test package of the module imports a package outside the standard library, the module and its declared third-party requirements. | SPEC §3, §9 |

## Acceptance

| Scenario | Check |
|---|---|
| SC-014 | After a complete indexed publication, a `--complete` scan of a site whose subtree is unreadable fails with `incomplete_input`; documents under it still match, nothing is staged, and the head and published state are byte-identical. |
| SC-019 | After three CLI publications in which later plans reuse earlier objects, `export` copied to a fresh directory serves every reachable object with its digest over HTTP, all fixture queries return the reviewed URLs through `web.Fetcher`, every request succeeds, and the export holds exactly the reachable paths. |
| SC-020 | Running `examples/embed` twice, where the second record set changes one record and keeps another, analyses one document and skips one, writes only the state and output directories, promotes nothing in a dry run, and imports no package outside the standard library, the module and its declared requirements. |

### Field-aware search output

`search --trace` adds `fetched`: the public paths the query read, in order, each as `{path, stored_bytes}`, with the head and manifest included. A path served from the engine cache within the command is not listed again. The harness of TSURI-006.20 counts requests from this list.

`search` returns `fields` in each hit: sorted field names with local positions, excerpt and UTF-16 highlights. Title- or metadata-only hits have no fabricated body positions or body highlights. Display derivation uses the loaded fragment and native FieldDisplays validation, not a second HTML parse or cross-field offsets.
