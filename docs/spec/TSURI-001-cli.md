# TSURI-001 standalone CLI, directory scanning and export

Defines `cmd/tsuri`, `web.Handler`, `web.Fetcher` and `examples/embed`.

## Commands

Every command prints one JSON object on `stdout` on success (exit `0`), or `{"error":{"code":…,"message":…}}` on `stderr` (exit `2` for `usage`, `1` otherwise). `--state` and `--index-dir` have no built-in defaults and must be pairwise disjoint from `--site` and `--dest` after symlink resolution (`unsafe_path`).

| Command | Flags | Effect |
|---|---|---|
| `prepare` | `--state DIR --index-dir DIR (--site DIR\|--records FILE) [--complete] [--lineage NAME] [--metadata NAME,NAME]` | Streams inputs, skips unchanged fingerprints, stages candidate objects under `--state/staging` and saves `.tsuri/plan.json` without modifying `--index-dir`. |
| `publish` | `--state DIR --index-dir DIR [--dry-run]` | Links staged objects into `--index-dir` in bounded batches, `fsync`s directories, atomically renames `head.json` under the 3-state journal, and promotes `root.json`. |
| `update` | Union of `prepare` and `publish` flags (`[--dry-run]`) | Runs `prepare` then `publish`; an unchanged input writes zero objects and leaves `head.json` untouched. |
| `check` | `--index-dir DIR [--deep --state DIR [--site DIR\|--records FILE]]` | Verifies `head.json`, `Manifest`, `ProfileIndex`es and every reachable object. `--deep` rebuilds without clean-leaf reuse (and re-indexes `--site`/`--records` in scratch when given) to verify byte-identical digests. |
| `search` | `--index-dir DIR [--profile P\|--profiles P1,P2] [--prefix MODE] [--filter F:V]... [--exclude F:V]... [--sort F[:desc]] [--facets] [--trace] [--limit N] QUERY` | Runs `search.Run` and prints hits with URL, score, field excerpts, UTF-16 highlights, sub-results, facets and optional `--trace` phases. |
| `export` | `--index-dir DIR --dest DIR` | Verifies `--index-dir` and copies its exact live reachable closure (`head.json`, manifests, objects and client assets) into an empty `--dest`, then verifies `--dest`. |
| `gc` | `--state DIR --index-dir DIR [--keep N] [--retain MANIFEST]... [--apply]` | Retains the last `--keep N` (default `2`) manifests plus any `--retain` digests and lists or (`--apply`) deletes unreferenced files and expired ID quarantines. |
| `serve` | `--index-dir DIR [--addr HOST:PORT]` | Serves `--index-dir` locally (`GET`/`HEAD`, default `127.0.0.1:8080`), rendering `<tsuri-search>` at `/` when `--index-dir` has no `index.html`. |
| `version` | none | Prints CLI, format (`3.0`), analyser and ranking versions. |

Each `search` hit includes `sub_results`, an array of matched heading sections. Each section has `id`, `title`, `url`, `excerpt` and `highlights`. Highlight ranges are UTF-16 offsets into that section’s excerpt.

## Site scanning and JSONL records

- Directory scans skip hidden entries (`.name`), reject symlinks and non-regular files (`unsafe_path`), index `.html`/`.htm` files up to `8 MiB` (`analysis.MaxHTMLBytes`), and abort before mutating state on any read failure (`incomplete_input`).
- Without `--complete`, scans and `--records` streams only upsert (plus explicit `{"remove":K}` lines in JSONL). With `--complete`, any previously live key absent from a complete scan or JSONL file is removed.
- `web.Handler` serves `head.json` with `Cache-Control: no-cache, must-revalidate` (suppressing `Last-Modified` date caching) and serves `manifests/`, `objects/` and `client/` with `Cache-Control: public, max-age=31536000, immutable`.
