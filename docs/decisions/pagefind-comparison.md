# Comparison with Pagefind v1.5.2

Tsuri (`2f6c2ee`, Format Major 3) indexes the 10,000-page, 19.88M-word `R10k` corpus inside a `109.0 MiB` peak process RSS (`529.4 MiB` cgroup peak) and updates a single edited page in `5.85–7.50 s` while rewriting `0.07%–2.9%` of public index bytes; Pagefind v1.5.2 builds small sites faster in memory and ships a smaller browser bundle (`155.3 KiB` vs `377.9 KiB`), but exceeds `1,650 MiB` on `R10k` and rewrites `98.6%` of English word chunks after a three-word edit on the 2,500-page fixture.

## Corpus, environment and provenance

All runs executed on `linux/arm64` inside isolated child cgroups with swap disabled (`memory.swap.max=0`, `memory.oom.group=0`) and two worker threads:

- Tsuri: commit `2f6c2eed621e413c698ab023ac7946a97482839d` (`CGO_ENABLED=0`, `GOMAXPROCS=2`, `GOFLAGS=-p=1`, `GOGC=100`, `GOMEMLIMIT=800MiB`), client `016325601634e97c` built with Go `1.27.1`, TinyGo `0.44.0` (`LLVM 22.1.4`) and Binaryen `131`.
- Pagefind: v1.5.2 reference commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`, `@pagefind/linux-arm64@1.5.2` extended binary (SHA-256 `f317d9624087db37e875e1f606aaf09e935a9fce9cf5122b989d7579cc669a8c`, `RAYON_NUM_THREADS=2`, `TOKIO_WORKER_THREADS=2`).
- Corpora (`internal/refcorpus`, seed `1`, 70% English / 30% Portuguese):
  - `2,500`-page comparative prefix: `1,779` English and `721` Portuguese pages, `19,944,032` B source HTML, mean `833` extracted words/page (`2.08M` total words). Pagefind ran with `--root-selector main` (body text only, zero filters or sorts).
  - `R5k`: `5,000` pages, `86.2 MB` source HTML, `9.91M` words (`~1,982` mean words/page), with 2 searchable metadata fields (`description`, `summary`), 3 filters (`section`, `year`, `tag`) and 2 sorts (`date`, `title`).
  - `R10k`: `10,000` pages (`7,062` English, `2,938` Portuguese), `172,974,903` B source HTML, `19,883,567` words (`1,988` mean, `1,519` median, `5,053` p95, `14,046` max), with the same metadata, filter and sort fields (`data-tsuri-*` for Tsuri; equivalent `data-pagefind-{body,meta,filter,sort}` attributes for Pagefind).

Extraction rules, stemmer tokenisation and BM25 parameters differ between the two engines. Match counts agree on the synthetic single-term, conjunction, phrase and prefix queries below, while ordered page ties and snippet boundaries remain engine-specific.

## Build time, memory scaling and incremental updates

| Workload and operation | Pagefind v1.5.2 (Rust, in-memory) | Tsuri `2f6c2ee` (Go, streaming + record cache) |
|---|---|---|
| `2,500` pages × `833` words (`2.08M` words, body only) full build | **5.43 s**, `865.8 MiB` cgroup peak | `14.8 s` on `R1k` (`2.0M` words, `145 MiB` cgroup) |
| `R5k`: `5,000` pages × `1,982` words (`9.91M` words) full build | Not run separately | **73.50 s**, **79.4 MiB RSS** (`379.8 MiB` cgroup peak) |
| `R10k`: `10,000` pages × `1,988` words (`19.88M` words + filters/sorts/meta) full build | **OOM at `1,100 MiB` and `> 1,650 MiB`** | **155.20 s**, **109.0 MiB RSS** (`529.4 MiB` cgroup peak, `0` OOM kills) |
| `R10k` no-op update (`noop:1`) | Full HTML re-parse required; rewrites `pagefind-entry.json` (`233 B`) | **0.82 s**, **44.7 MiB RSS**, **0 files / 0 B written**, `head.json` untouched |
| `R10k` 1-page typo edit (`typo:1`) | Full rebuild required (no incremental state) | **5.85 s**, **100.0 MiB RSS**, `8` new objects / `112.6 KB` (`0.07%`) |
| `R10k` 1-page 3-word insert (`insert3:1`) | Full rebuild required | **7.50 s**, **95.6 MiB RSS**, `373` new objects / `4.64 MB` (`2.9%`) |
| `R10k` 1-page `add:1` / `remove:1` | Full rebuild required | **20.37 s / 16.73 s**, **89.5–102.6 MiB RSS** |
| `R10k` 10-page edit (`body:10`) | Full rebuild required | **25.76 s**, **95.8 MiB RSS**, `1,152` new objects / `14.79 MB` |

Pagefind parses pages in parallel with Rayon and holds all extracted stems, word positions, page fragments and filter maps in memory before partitioning index chunks. That design achieves high full-build throughput on small sites (`5.43 s` for `2.08M` words), while memory grows linearly with total corpus occurrences (`865.8 MiB` at `2.08M` words and `> 1,650 MiB` at `19.88M` words).

Tsuri streams one document at a time, interns unique term keys into a pointer-free `packedFK` byte arena (`state.FieldKeyPacker`), writes `candidate.records.bin` before external k-way term sorting (`index.BuildTermsSorted`) and flushes staged objects in `4 MiB` batches (`publish.Publish`). Peak process RSS rises by `29.6 MiB` when doubling from `R5k` (`79.4 MiB`) to `R10k` (`109.0 MiB`).

## Incremental upload churn and static-host sync

| Property | Pagefind v1.5.2 (measured at `2,500` pages) | Tsuri `2f6c2ee` (measured on `R10k`, `10,000` pages) |
|---|---|---|
| Chunk boundary rule | Cumulative counter (`20,000` occurrence units per `.pf_index` file) | Content-defined chunking (rolling Gear hash over term keys) + clean-leaf splicing |
| 1-page 1-word edit (`typo:1`) | Shifts cumulative occurrence counts for alphabetically later terms | **`8` new files / `112,554` B** (`0.07%` of `158.99 MB` public index) |
| 1-page 3-word insert (`insert3:1`) | Rewrote **`143` of `145` (`98.6%`)** English `.pf_index` files (`4,667,489` B) | **`373` new files / `4,643,848` B** (`2.9%` of `158.99 MB` public index) |
| No-op rebuild | Rewrote `pagefind-entry.json` (`1` file / `233` B, language-map key order) | **`0` files / `0` B** (`head.json` and `root.json` untouched) |
| Multi-generation publication and GC | Overwrites output directory; concurrent readers can see mismatched `.pf_meta` and `.pf_index` | 3-state local journal, atomic `head.json` swap, `--keep N` manifest GC and two-pass `rsync --delete-after` |

In Pagefind, inserting three words into one English page shifted the cumulative 20,000-unit cut positions across the alphabet and invalidated `98.6%` of English word-index chunks. In Tsuri, `tree.BuildSplicedStream` reuses clean parent B-tree leaves whose key ranges contain zero dirty keys without decompressing or re-encoding them (`tsuri check --deep` verifies byte identity against an uncached rebuild).

## Storage and client bundle sizes

| Measure | Pagefind v1.5.2 | Tsuri `2f6c2ee` (Format Major 3) |
|---|---|---|
| Public index / source HTML ratio | **0.74×** (`14.72 MB` / `19.94 MB` at `2,500` pages, body only, `0` filters/sorts) | **0.92×** (`158.99 MB` / `172.97 MB` on `R10k`, including 2 searchable metadata fields, 3 filters and 2 sorts) |
| Bootstrap entry + language directory | `pagefind-entry.json` (`233` B) + `.pf_meta` (`15.7 KB` EN, `6.2 KB` PT at `2,500` pages) | `head.json` (`638` B) + `Manifest` (`175` B) + `ProfileIndex` (**`54.1 KiB` EN**, **`23.4 KiB` PT** on `R10k`) |
| Page-to-fragment digest table | Inline 12-character truncated hashes inside `.pf_meta` | Full 32-byte SHA-256 digests in `4 KiB` `PageLeaf`s (`105` files, `p50 = 3.0 KiB` gzip on `R10k`) |
| Per-page fragments | `1` `.pf_fragment` per page (`p50 = 2.4 KB` at `833` words/page) | `1` `Fragment` per page with `[SpanGaps, SpanLens]` varint spans (`p50 = 7.0 KiB` at `1,988` words/page) |
| Term and posting objects (`R10k`) | Indivisible per-word postings inside `.pf_index` (`p50 = 30.6 KB`, `max = 100.7 KB` at `2,500` pages) | `6,445` `TermLeaf`s (`p50 = 6.0 KiB`, `p95 = 15.6 KiB`) + `1,434` `PostingChunk`s (`p50 = 10.8 KiB`) |
| Private incremental state | `0` B | **`13.68 MiB`** (`14,349,408` B = **`9.0%`** of `R10k` public index) |
| Browser client assets (compressed) | **`155.3 KiB`** (`86,810` B JS + `72,209` B wrapped WASM) | **`377.9 KiB`** gzip (`tsuri.js` + `worker.js` + `1.5 KiB` `wasm_exec.js` + TinyGo `core.wasm`) |

## Cold and warm browser query transfer and latency

For phase-by-phase Chromium, Firefox and WebKit loopback and simulated-WAN (`25 ms` RTT, `20 Mbps`) waterfalls covering engine load, search latency, request pipelining and snippet retrieval, see [browser-performance-comparison.md](browser-performance-comparison.md).

Cold request and byte counts include opening the index, executing the English query and resolving `data()` on up to 10 results, excluding static client JS/WASM files:

| Query class (up to 10 `data()` snippets) | Pagefind v1.5.2 (`2,500` × `833`w pages, `2.08M` words) | Tsuri `2f6c2ee` (`R10k`: `10,000` × `1,988`w pages, `19.88M` words) | Tsuri `R10k` Chromium cold / warm p50 (`WASM` peak) |
|---|---:|---:|---:|
| Single mid-frequency word | **`13` req / `79.1 KB`** (`1` entry + `1` meta + `1` chunk + `10` frags) | **`24` req / `242.3 KB`** (`2` open + `3` query + `9` page + `10` frags) | **`308.6 ms` / `14.3 ms`** (`3.5 MiB`) |
| Common stopword (`the`) | **`13` req / `210.2 KB`** (`100.7 KB` single chunk at `2.5k` pages; unbounded per word) | **`40` req / `590.2 KB`** (`Term` score summaries skip `75%` of `PostingChunk`s) | **`482.4 ms` / `27.8 ms`** (`14.0 MiB`) |
| Two-word conjunction | **`14` req / `179.8 KB`** | **`41` req / `620.3 KB`** | **`427.8 ms` / `21.2 ms`** (`14.0 MiB`) |
| Exact two-word phrase | **`5` req / `77.0 KB`** (`1` hit) | **`27` req / `494.6 KB`** (`4` hits on `R10k`, docID-filtered) | **`375.6 ms` / `48.7 ms`** (`14.0 MiB`) |
| Five-character prefix (`*`) | **`13` req / `79.1 KB`** | **`28` req / `275.4 KB`** | **`307.6 ms` / `7.4 ms`** (`7.0 MiB`) |
| Filtered + sorted query | Separate `.pf_filter` chunks loaded on demand | **`42` req / `674.3 KB`** (`section:notes` + `date:desc`) | **`507.7 ms` / `29.7 ms`** (`14.0 MiB`) |
| Warm repeat in same Worker | **`0` req / `0` B** | **`0` req / `0` B** | **`7.4–48.7 ms`** |

Two structural choices account for the cold request difference:

1. `PageLeaf` indirection adds `8–10` concurrent `~3 KiB` reads during `dataBatch`: Pagefind places 12-character fragment hashes directly inside `.pf_meta`, whereas Tsuri validates full 32-byte SHA-256 digests (`320 KB` raw across 10,000 pages) and partitions them into `4 KiB` `PageLeaf`s so `ProfileIndex` remains `54.1 KiB` gzip.
2. Bounded `PostingChunk` splits vs indivisible word chunks: Pagefind never splits a single word's postings across `.pf_index` files, so `the` requires `1` chunk read (`100.7 KB` at `2.08M` words, growing linearly with corpus size). Tsuri caps `PostingChunk` targets at `64 KiB` decoded (`p50 = 10.8 KiB` gzip) to keep `TermLeaf`s compact (`p50 = 6.0 KiB` gzip), stores compact `(SummaryDocs, SummaryPrimary, SummaryVariant)` arrays on chunked `Term`s for zero-chunk BM25 scoring on paged queries, and fetches `PostingChunk`s only for the winning top-`K` document IDs.

## Runtime, integration and verification trade-offs

| Dimension | Pagefind v1.5.2 | Tsuri `2f6c2ee` |
|---|---|---|
| Build and vendoring toolchain | Rust, Cargo, `wasm-pack` and Node/`esbuild` (or prebuilt platform npm binary) | Pure Go (`CGO_ENABLED=0`), `go mod vendor` ready with committed `client/dist` (3 runtime modules: `uniseg`, `x/net`, `x/text`) |
| Native Go query execution | None (WASM client in browser or Node) | `search.Run` and `search.Engine` execute the identical Go query, ranking and excerpt code natively |
| Browser worker execution | Standard WebAssembly without JSPI or `COOP`/`COEP` | Synchronous WASI Preview 1 Web Worker (`1.5 KiB` `wasm_exec.js`) without JSPI or `COOP`/`COEP` across Chromium, Firefox and WebKit |
| Multi-language search | Client-side `mergeIndex` across separate sub-indexes | Built-in `Request.Profiles` (`["en", "pt"]`) with parallel `ProfileIndex` prefetch and normalised score merge |
| Content integrity verification | Truncated hashes in asset filenames; trusts HTTP payload bytes | SHA-256 digest, byte-length and Format Major 3 schema checks on every fetched object, plus `tsuri-bootstrap-v1` origin/prefix/digest checks |
| Bundled language stemmers | ~30 Snowball stemmers plus CJK segmentation | English and Portuguese Snowball v3.0.0 stemmers plus UAX #29 segmentation (extensible via `make stemmers`) |
