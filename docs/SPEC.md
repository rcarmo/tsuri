# Tsuri specification

Tsuri (釣り, “fishing”) is a Go static-site search library, CLI and Web Worker client. It generates content-addressed search indexes served as immutable static files. Sashimi, powering taoofmac.com, vendors Tsuri.

**Status:** specification for the single-writer local layout ([index layout](decisions/index-layout.md)) and phased execution plan ([IMPLEMENTATION.md](IMPLEMENTATION.md)). Detailed contracts live in [docs/spec/](spec/) and [docs/decisions/](decisions/).

## 1. Decisions and requirements

| Area | Decision |
|---|---|
| Module and distribution | Module path `gitea.local/rcarmo/tsuri`, vendored by Sashimi at identifiable tagged revisions. Repository scripts and CI stay forge-neutral. |
| Workflow | Spec → Gherkin → failing test → implementation → verification, using the lightweight `tsuri-release-report-v2` contract ([TSURI-014](spec/TSURI-014-release-evidence.md)). |
| Integration | Public Go library (`analysis`, `format`, `index`, `build`, `publish`, `search`), standalone CLI (`cmd/tsuri`) and Web Worker JS/WASM client (`client/`). |
| Index generation | `CGO_ENABLED=0`; no Rust library, Pagefind binary, Node runtime or native FFI during indexing. |
| Input | Streaming site-directory scans and explicit JSONL/Go record upserts and removals. |
| Browser runtime | TinyGo WASI Preview 1 query core (`-scheduler=none`) invoked synchronously inside a Web Worker without JSPI or cross-origin isolation, paired with a small JS bootstrap and parallel Worker fetch driver ([browser runtime](decisions/browser-runtime.md)). |
| Hosting and sync | Local parameterised output (`--index-dir` / `Options.IndexDir`, no built-in default), copied to static hosting by an external two-pass sync (`objects/` and `manifests/` before `head.json`; deletes after `head.json` is live). |
| Routed loading | Load `head.json` and the active language's `ProfileIndex`, fetch matching leaves and any overflow chunks in parallel batches, and fetch requested result fragments concurrently. |
| Updates | One deterministic writer (`tree.Build` over a private record cache) reusing unchanged analyses and clean leaf descriptors, writing only missing digests to `--index-dir`. |
| Deletion | Live data only: no tombstones, overlays or public removal logs. |
| Reference | Pagefind v1.5.2 (`bf17396721be637cc67c8ed7ead1dc7b8ac43d96`) informs algorithms; Tsuri owns its format and client. |

Required query capabilities are BM25F-style ranking, prefixes, quoted phrases, title and metadata field matching, filters, negation, facets, typed sorts, weighted excerpts, UTF-16 highlight ranges and heading anchors. Fuzzy typo-tolerance, embeddings and vector search are out of scope.

## 2. Source-informed design

Tsuri combines stable document IDs, content-defined chunking and live-only per-profile directories.

### Architectural boundary

```text
Standalone HTML / JSONL       External consumer records
              └──────────────┬───────────────┘
                 streaming upserts / removals
                            ↓
        Tsuri Go builder + private record cache (.tsuri)
   fingerprint → extract/analyse changed → tree.Build (clean-leaf reuse)
                            ↓
      local --index-dir: batch-sync objects/manifests → atomic head.json
                            ↓
         external two-pass sync (objects first, head.json, deletes last)
                            ↓
                     static hosting / CDN
                            ↓
      JS bootstrap + Web Worker (parallel fetch batches ↔ sync WASM core)
```

Native Go (`search.Run`) and the browser worker run the same Go query, ranking and excerpt code. The private store and HTML parser stay out of the browser build.

## 3. Consumer and private state contracts

### Generic consumer contract

Consumers supply stable source keys, canonical published URLs, effective language, body/title content, searchable metadata, typed filters/sorts and anchors. Sparse record batches apply explicit upserts and removals without inferring deletion of omitted keys; complete directory scans infer deletion only after a full error-free walk.

A canonical search fingerprint covers transformed searchable body, title, URL, effective language, configured metadata, filters, sorts, anchors and the analyser/schema version. Unchanged fingerprints skip extraction, word analysis and fragment encoding. No-op inputs write zero objects and leave `head.json` and `root.json` untouched.

### Private state

Tsuri owns its private `.tsuri` directory under `internal/dirlock` and `os.Root` containment ([trust boundary](decisions/trust-boundary.md)):

- a compact **record cache** mapping `sourceKey` to `docID`, canonical URL, profile, search fingerprint, fragment descriptor and pre-sorted compact per-field term, filter and sort contributions;
- a compact binary **ID registry** outside `root.json` holding `nextID` and quarantined `(docID, releasedRevision)` pairs until no retained generation references them;
- `root.json` naming lineage, revision, configuration, manifest descriptor and retained generations;
- a 3-state publication **journal** (`prepared → objects-written → head-replaced`).

Public `.cbor.gz` objects are stored once in `--index-dir`, never duplicated inside `.tsuri/objects`. Missing or corrupt private state fails closed and requires restoring a backup or rebuilding into a fresh lineage.

## 4. Single-writer generation without published deletions

Every generation is built deterministically by `tree.Build` over the live entries of the record cache. Because content-defined chunk cuts depend only on live sorted keys and canonical item sizes, a build that reuses clean parent leaf descriptors equals an uncached full rebuild byte for byte.

### Stable identities and partitioning

- Persistent `uint32` document IDs are allocated deterministically from the lowest eligible ID not held by a live document or quarantined by a retained generation.
- Every tree collection cuts chunks by content-defined hashing on the item key (`tsuri-cdc`).
- Production sizing targets `R10k` (10,000 pages averaging ~2,000 source words, ~20 million source words), with `R1k` and `R5k` checkpoints ([resource budgets](decisions/resource-budgets.md)).
- Format Major 3 separates role targets to balance cold HTTP request counts against transferred bytes: `TermLeaf` targets 16–24 KiB decoded with a bounded `InlineLimit` (16–32 KiB decoded) so rare and medium terms resolve in one compact leaf while Zipfian stopwords spill into 64 KiB `PostingChunk`s.

### Update algorithm

1. Stream input files or records one document at a time, computing fingerprints and discarding unchanged inputs without retaining their HTML or `Extraction`.
2. Release removed source keys into the ID quarantine for the new revision and allocate IDs for new keys.
3. Extract, analyse, encode missing fragments and persist pre-sorted compact contributions in the record cache only for added or changed documents, recording the union of old and new affected keys as `dirtyKeys`.
4. Stream all live cached contributions through binary k-way merge into `tree.Build`. When `tree.Cuts` closes a leaf `[Low..High, Count]` that overlaps zero `dirtyKeys` and matches a parent `Entry` present in `--index-dir`, reuse that `Entry` without CBOR assembly or gzip compression.
5. Emit each active language's `ProfileIndex`, the top-level manifest and `head.json`. `tsuri check --deep` rebuilds from the record cache without clean-leaf reuse and verifies identical digests.

### Deletes and retention

Removed documents disappear from `ProfileIndex`, term leaves, filter leaves and sort leaves; no tombstones or empty leaves are emitted. Garbage collection walks the last $N$ retained manifests (default 2) and deletes unreferenced objects, manifests and expired quarantine/cache entries.

## 5. Text analysis

Publish a versioned analysis contract (`tsuri-analysis-v1`) shared by indexing and querying.

### Extraction

Use `golang.org/x/net/html` to emit structured text, weight and anchor spans while excluding `<script>`, `<style>`, `<nav>`, `<footer>` and ignored subtrees. Support `data-tsuri-*` and `data-pagefind-*` body, ignore, meta, filter, sort and weight attributes.

### Tokenisation, stemming and positions

- Normalise text with coarse whitespace/punctuation splitting, case folding, NFD diacritic folding, compound/camel-case splitting, emoji/grapheme handling, original diacritic variants and Snowball 3.0.0 pure-Go stemmers for English (`en`) and Portuguese (`pt`), plus unstemmed `unknown`.
- Reuse repeated raw-word analyses within each document through bounded stack-local scratch without global mutable state.
- Body positions count display-token slots; compound parts and variants share a slot. Display spans record UTF-8 byte offsets during analysis and delta-encode `(gapDelta, tokenLength)` varints in fragments; highlights convert explicitly to UTF-16 code-unit ranges for JavaScript.

## 6. Format design and decoder contract

Public layout inside `--index-dir` (for example `public/_tsuri/`):

```text
<index-dir>/head.json                        mutable pointer, renamed atomically last
<index-dir>/manifests/<sha256>.cbor.gz       top-level manifest and per-language ProfileIndex
<index-dir>/objects/<sha256>.cbor.gz         tree nodes, leaves, chunks and fragments
<index-dir>/client/<build-id>/tsuri.js       verified entry module
<index-dir>/client/<build-id>/worker.js
<index-dir>/client/<build-id>/core.wasm
<index-dir>/client/<build-id>/wasm_exec.js
```

All paths inside `head.json` and manifests are relative to `--index-dir`. Objects use deterministic CBOR inside `[magic, major, minor, kind, payload]` compressed as single-member gzip (`OS = 255`) and named by stored-byte SHA-256.

Format Major 3 packs public records for minimal cold transfer:

- `ProfileIndex` holds one language profile's field totals, single-boundary-key level-1 `Terms` directory, filter/sort roots, sorted `docID`s, fragment digests/sizes, dense field word-count columns and canonical-URL tie-break ranks (`RoleStats` and `RoleValues` trees are retired).
- `TermLeaf` hoists `Analyser` and `Profile`, encodes `Field` as `uint8`, front-codes sorted `Term.Key`s, stores per-term `Surfaces` (`0` = `Term.Key`) and omits `Posting.WordCount`.
- `Fragment.Spans` delta-encodes `(gapDelta, tokenLength)` varints.
- Public readers enforce every framing, digest, size and schema check before materialising slices ([trust boundary](decisions/trust-boundary.md)).

## 7. Query execution and Web Worker client

`search` exposes both batched non-blocking cursors (for the browser Worker) and synchronous `search.Run(ctx, fetch, request)` (for Go callers and `cmd/tsuri search`):

1. Validate `head.json` and load the requested `ProfileIndex` objects (`Request.Profile` or `Request.Profiles`, prefetched in parallel with `core.wasm` during browser startup).
2. Emit deduplicated `Needs []Need` batches so all clause/field `TermLeaf`, `FilterLeaf` and `SortLeaf` reads run concurrently in 1 HTTP batch, followed by at most 1 concurrent batch for overflow `PostingChunk` or `MemberChunk` objects.
3. Score matches by `docID`-ordered k-way merge using `ProfileIndex` dense field word counts, one reused per-document scratch slice for same-slot deduplication and phrase adjacency, and a bounded top-$K$ min-heap (`keepCandidate`). Break equal scores and equal sort values by canonical URL (via `ProfileIndex` tie rank, zero extra fetches), then `docID`. Multi-profile requests rank within each profile and merge by normalised score.
4. Fetch `result.data()` fragments concurrently across the Worker boundary and compute weighted excerpts and UTF-16 highlight ranges lazily for displayed hits.

The TinyGo WASI reactor runs synchronously inside the Web Worker without `poll_oneoff` or JSPI, supporting Chromium, Firefox and WebKit without cross-origin isolation.

## 8. Local publication and external sync contract

Tsuri writes directly to local `--index-dir` (`Options.IndexDir`, required, no default) and has no remote upload adapter:

1. Acquire private `.tsuri` lock and `--index-dir` lock (`internal/dirlock`).
2. Record `prepared` in `journal.json`.
3. Materialise missing `objects/`, `client/` and `manifests/` files in a destination-local staging directory (materialising the full closure when `--index-dir` is empty), `fsync` written files, link into place and `fsync` each target directory once per batch; record `objects-written`.
4. Atomically rename temporary `head.json` over `<index-dir>/head.json` and `fsync` `<index-dir>`; record `head-replaced`, promote `root.json` and clear the journal.

External static-host deployment must obey three rules:

1. Copy new `objects/`, `manifests/` and `client/` files before `head.json`.
2. Delete unreferenced files only after the new `head.json` is live (`rsync` two-pass recipe with `--exclude=/head.json` first, then `head.json` + `--delete-after`).
3. Serve hashed objects/manifests/client files with `Cache-Control: public, max-age=31536000, immutable` and `head.json` with `Cache-Control: no-cache, must-revalidate`.

GC retains the last $N$ generations (default 2) so tabs holding the previous generation continue resolving lazy fetches across a deployment.

## 9. Library and CLI contract

Package responsibilities:

- `analysis`: HTML extraction, Unicode/Snowball document and query analysis.
- `format`: deterministic CBOR/gzip codec, `head.json`, `Manifest`, `ProfileIndex` and typed records.
- `tree`: content-defined chunker, builder (with clean-leaf reuse) and validated readers.
- `index`: streaming term/filter/sort/fragment assembly.
- `state`: private record cache, binary ID registry, `root.json` and 3-state journal.
- `build` / `publish`: single-writer preparation, `--index-dir` batch staging, atomic head swap and $N$-generation manifest GC.
- `search`: batched cursors, zero-map streaming scorer and synchronous `search.Run`.
- `client` / `web`: verified JS bootstrap, synchronous WASM worker and local static preview handler.

## 10. Delivery plan

Execution follows P0 through P7 in [IMPLEMENTATION.md](IMPLEMENTATION.md).

## 11. Acceptance gates and budgets

Production and intermediate budgets for build wall time, update latency, peak RSS, index/state ratios, cold request counts, cold transfer bytes, dependent RTT stages and browser execution are defined in [resource-budgets.md](decisions/resource-budgets.md).

- `make check`: formatting, `go vet`, `spec-check`, harness checks and `-short` unit tests (`< 3 min` on 2 cores).
- `make test-full`: full unit, property, crash/fault-injection, two-pass sync and corpus suites with per-package timeouts.
- `make check-browser`: Chromium, Firefox and WebKit search, field, highlight and HTTP fault-recovery suites without JSPI.
- `make verify`: `check`, `test-full`, standalone `bdd`, `differential-native`, `fuzz`, `cross-build`, `assets` and `release-check`.

## 12. Source references

Reference source is Pagefind v1.5.2, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, and Snowball v3.0.0 (`internal/stem/README.md`). Retain all MIT and BSD 3-clause notices in [NOTICE](../NOTICE).

## 13. Licence and authorship

MIT License — Copyright (c) 2026 Rui Carmo. See [LICENSE](../LICENSE) and [NOTICE](../NOTICE).
