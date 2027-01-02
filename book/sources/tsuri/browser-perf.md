# Browser waterfall comparison against Pagefind v1.5.2

Status: measured across Chromium, Firefox and WebKit on `R1k` (`1,000` pages, `~2.0M` words) on loopback and simulated WAN (`25 ms` RTT, `20 Mbps`).

Requirements: TSURI-006, TSURI-009, TSURI-012.

On an identical 1,000-page, 2.0M-word corpus (`R1k`) with filters, sorts and searchable metadata:

- Cold `search()` after bootstrap runs `2.0×–4.3×` faster in Tsuri than in Pagefind v1.5.2 over a simulated `25 ms` RTT, `20 Mbps` link (`77.9–214.8 ms` vs `325.5–564.0 ms`, where Pagefind defers WASM and `.pf_meta` downloads into the first `search()` call).
- Warm high-frequency searches (`"the"`) run `9.7×–14.5×` faster in Tsuri (`10.0–13.0 ms` vs `121.0–189.0 ms`) because `TermLeaf` score summaries avoid unpacking all occurrences across the corpus.
- Pagefind finishes initial page-script `init()` faster (`51–61 ms` lazy JS stub vs `239–275 ms` eager 2-wave WASM + `ProfileIndex` bootstrap in Tsuri), fetches 10 cold snippets in one HTTP wave (`73–104 ms` vs `152–207 ms` across `PageLeaf` → `Fragment` in Tsuri), and runs warm low-DF or exact-phrase searches in `1.6–4.0 ms` vs `7.0–33.0 ms` in Tsuri.

## Method and testbed

Both engines indexed the same generated `R1k` HTML site (`1,000` pages averaging `~2,000` source words, `~2.0M` words total, 70% English / 30% Portuguese, `description` and `summary` metadata, `section` / `year` / `tag` filters, `date` / `title` sorts):

- Tsuri indexed `R1k` inside a `750 MiB` cgroup at `106.6 MiB` peak memory (`17.6 MB` public output, `1.8 MB` private state). The waterfall tables below were captured with the 2-profile (`en` + `pt`) `ffa0b359f0255682` build (`299.2 KiB` gzip-9); adding the 9 extra European Snowball stemmers and CJK support in `21d045511bfd770a` increases `core.wasm` by `62.9 KiB` gzip-9 (`362.1 KiB` total, `~25 ms` extra cold transfer at `20 Mbps`).
- Pagefind v1.5.2 (`@pagefind/linux-arm64@1.5.2`, `RAYON_NUM_THREADS=2`, `TOKIO_WORKER_THREADS=2`) exceeded `750 MiB` on `R1k` (`oom_kill = 1`) and succeeded inside a `1,050 MiB` cgroup at `806.0 MiB` peak memory in `4.77 s` (`17.0 MB` public output).
- Headless Playwright drove Chromium, Firefox and WebKit (`serviceWorkers: 'block'`, `Cache-Control: no-store`, fresh `BrowserContext` per cold query, 15 warm iterations per query) against a local HTTP server applying `Content-Encoding: gzip` (level 6) to `.js`, `.json` and `.wasm` assets while serving pre-compressed `.cbor.gz` and `.pf_*` objects as stored.
- Network profiles:
  - Loopback (`0 ms` added RTT, unrestricted throughput) across Chromium, Firefox and WebKit to isolate WASM compilation, Worker startup, decoding, scoring and snippet extraction CPU time.
  - Simulated WAN/CDN (`25 ms` server delay per request plus `2.5 MB/s` = `20 Mbps` per-response pacing) in Chromium to measure HTTP request waves.

## Bootstrap, search and snippet waterfall (`25 ms` RTT, `20 Mbps` WAN and multi-engine warm loopback)

Bracketed counts (`[1,6]`) denote sequential HTTP request waves and parallel requests per wave:

| Query (`R1k`, `en`, top 10) | Tsuri WAN `boot` + `search` + `data10` = Total | Pagefind v1.5.2 WAN `init` + `search` + `data10` = Total | Tsuri warm `search` p50 (Chromium / Firefox / WebKit) | Pagefind warm `search` p50 (Chromium / Firefox / WebKit) |
|---|---:|---:|---:|---:|
| `single_term` (`peend`) | `266.1[1,6] + 77.9[1] + 174.6` = 518.6 ms | `52.8[1] + 337.5[1,1,2,1] + 75.4[10]` = 465.7 ms | 7.5 / 7 / 7 ms | 2.0 / 4 / 3 ms |
| `common_word` (`the`) | `239.0[1,6] + 161.2[1,4] + 177.1` = 577.3 ms | `61.3[1] + 564.0[1,1,2,1] + 246.8[10]` = 872.1 ms | 10.3 / 13 / 10 ms | 125.4 / 189 / 121 ms |
| `two_words` (`the peend`) | `247.2[1,6] + 187.8[2,5] + 207.0` = 642.0 ms | `56.2[1] + 469.7[1,1,2,2] + 83.1[10]` = 609.0 ms | 14.1 / 15 / 16 ms | 37.8 / 52 / 34 ms |
| `exact_phrase` (`"the peend"`) | `274.7[1,6] + 195.9[2,5] + 152.3` = 622.9 ms | `61.0[1] + 367.4[1,1,2,2] + 87.1[9]` = 515.5 ms | 29.5 / 33 / 26 ms | 1.6 / 2 / 2 ms |
| `prefix` (`peend*`) | `243.9[1,6] + 124.0[3] + 182.5` = 550.4 ms | `50.7[1] + 325.5[1,1,2,1] + 73.3[10]` = 449.5 ms | 19.8 / 18 / 16 ms | 2.1 / 3 / 3 ms |
| `filtered_sort` (`the` + filter + sort) | `266.4[1,6] + 214.8[2,1,3] + 202.6` = 683.8 ms | `54.0[1] + 505.7[1,1,2,2] + 104.2[10]` = 663.9 ms | 10.9 / 14 / 13 ms | 38.1 / 53 / 36 ms |

## Snippet retrieval (`Promise.all` of 10 `result.data()` calls)

| Query (`R1k`, 10 snippets) | Tsuri cold `data10` (loopback / WAN) | Pagefind cold `data10` (loopback / WAN) | Tsuri warm `data10` p50 (Chromium / Firefox / WebKit) | Pagefind warm `data10` p50 (Chromium / Firefox / WebKit) | Tsuri `data10` reqs / KiB | Pagefind `data10` reqs / KiB |
|---|---:|---:|---:|---:|---:|---:|
| `single_term` | 54.2 / 174.6 ms | 36.2 / 75.4 ms | 3.0 / 4 / 4 ms | 4.5 / 8 / 5 ms | 17 / 108.0 KiB | 10 / 66.1 KiB |
| `common_word` | 51.4 / 177.1 ms | 192.8 / 246.8 ms | 9.0 / 12 / 9 ms | 119.4 / 164 / 31 ms | 16 / 90.3 KiB | 10 / 260.2 KiB |
| `two_words` | 72.2 / 207.0 ms | 56.3 / 83.1 ms | 11.0 / 13 / 10 ms | 16.6 / 18 / 8 ms | 17 / 108.0 KiB | 10 / 66.1 KiB |
| `exact_phrase` | 56.8 / 152.3 ms | 45.4 / 87.1 ms | 3.1 / 6 / 4 ms | 7.0 / 8 / 4 ms | 14 / 170.2 KiB | 9 / 127.7 KiB |
| `prefix` | 56.8 / 182.5 ms | 37.3 / 73.3 ms | 2.7 / 4 / 4 ms | 4.9 / 7 / 4 ms | 18 / 103.0 KiB | 10 / 66.1 KiB |
| `filtered_sort` | 101.2 / 202.6 ms | 47.4 / 104.2 ms | 12.8 / 16 / 12 ms | 23.0 / 32 / 14 ms | 17 / 139.9 KiB | 10 / 97.1 KiB |

## Architectural causes of the differences

1. Two-wave bootstrap (`[1, 6]`): `bootstrap.js` fetches `head.json` in Wave 1 and prefetches `tsuri.js`, `worker.js`, `wasm_exec.js`, `core.wasm`, `Manifest` and the active `ProfileIndex` in parallel in Wave 2 (`MAX_CONCURRENCY = 24` in `worker.js`). Modal UI instances (`<tsuri-search modal>`) defer this load until pointer hover, focus or `⌘K`/`Ctrl+K`.
2. Compact query contract (`SC-006`, `SC-030`): `QueryCursor` never reads `PageLeaf` or `Fragment` objects during `search()`. When `result.data()` is called, `DataBatchCursor` resolves `PageLeaf` SHA-256 descriptors in Wave 1 and fetches `Fragment`s in Wave 2 (`~85–100 ms` extra on cold WAN compared with Pagefind's truncated hashes inside `.pf_meta`). Once cached in Worker memory, `dataBatch` extracts all 10 weighted excerpts and UTF-16 highlight ranges in `2.7–12.8 ms`.
3. Phrase candidate intersection: `fieldMatcher` reads `TermLeaf`s for all phrase words first and intersects `SummaryDocs` across the full phrase before opening `IDs`-routed `PostingChunk`s, keeping warm stopword phrases (`"the peend"`) at `26–33 ms` across all three browser engines.
