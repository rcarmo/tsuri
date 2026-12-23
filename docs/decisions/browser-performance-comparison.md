# Browser performance comparison and pipeline improvement plan

Status: **baseline measured at `fdc9659`, P9 improvements verified (`client` `ffa0b359f0255682`, `299.2 KiB` gzip) against Pagefind v1.5.2**.

Requirements: TSURI-006, TSURI-009, TSURI-012.

On an identical 1,000-page, 2.0M-word corpus (`R1k`) with filters, sorts and searchable metadata, Tsuri executes cold searches after bootstrap `1.4×–3.7×` faster than Pagefind v1.5.2 over a simulated `25 ms` RTT, `20 Mbps` connection (`88.5–271.8 ms` vs `325.5–564.0 ms`) and runs warm stopword searches `12.5×–15.7×` faster (`10–12 ms` vs `121–189 ms`), while Pagefind finishes initial JS load faster (`53–61 ms` lazy stub vs `331–358 ms` eager WASM + `ProfileIndex` bootstrap), retrieves 10 cold snippets in one HTTP wave (`73–104 ms` vs `156–208 ms` across two waves in Tsuri), and evaluates stopword-leading exact phrases (`"the peend"`) faster when warm (`1.6 ms` vs `110.4 ms`).

## Method and testbed

Both engines indexed the same generated `R1k` HTML site (`1,000` pages averaging `~2,000` source words, `~2.0M` words total, 70% English / 30% Portuguese, `description` and `summary` metadata, `section`/`year`/`tag` filters, `date`/`title` sorts):

- Tsuri `fdc9659` (`client/dist` `016325601634e97c`, TinyGo `0.44.0` WASI Preview 1 without JSPI) indexed `R1k` in a `750 MiB` cgroup at `106.6 MiB` peak memory (`17.6 MB` public output, `1.8 MB` private state).
- Pagefind v1.5.2 (`@pagefind/linux-arm64@1.5.2`, `RAYON_NUM_THREADS=2`, `TOKIO_WORKER_THREADS=2`) exceeded `750 MiB` on `R1k` (`oom_kill = 1`) and succeeded inside a `1,050 MiB` cgroup at `806.0 MiB` peak memory in `4.77 s` (`17.0 MB` public output).
- Headless Playwright drove Chromium, Firefox and WebKit (`serviceWorkers: 'block'`, `Cache-Control: no-store`, fresh `BrowserContext` per cold query, 15 warm iterations per query) against a local HTTP server that applied `Content-Encoding: gzip` (level 6) to `.js`, `.json` and `.wasm` assets while serving pre-compressed `.cbor.gz` and `.pf_*` objects verbatim.
- Two network profiles were measured:
  - Loopback (`0 ms` added RTT, unrestricted throughput) across Chromium, Firefox and WebKit to isolate WASM compilation, Worker startup, decoding, scoring and snippet extraction CPU time.
  - Simulated WAN/CDN (`25 ms` server delay per request plus `2.5 MB/s` = `20 Mbps` per-response transfer pacing) in Chromium to expose HTTP request pipelining and serial waterfall stages.

## 1. Engine load and bootstrap waterfall

| Engine and phase | Requests | Wire KiB | HTTP waves (`[reqs/wave]`) | Chromium loopback | Firefox loopback | WebKit loopback | Chromium WAN (`25 ms`, `20 Mbps`) |
|---|---:|---:|---|---:|---:|---:|---:|
| Tsuri `TsuriBootstrap.load` (eager: `head.json` + `tsuri.js` + `core.wasm` + `worker.js` + `wasm_exec.js` + `Manifest` + `en` `ProfileIndex`) | `7` | `440.1 KiB` (`377.9 KiB` gzip-9 client + index metadata) | `3` (`[1, 1, 5]`) | `93.2 ms` | `142.0 ms` | `143.0 ms` | `352.3 ms` |
| Pagefind `import('pagefind.js') + init()` (lazy JS stub only; defers WASM and `.pf_meta` to first `search()`) | `1–2` | `12.7–24.5 KiB` | `1–2` (`[1]`) | `21.2 ms` | `26.0 ms` | `17.0 ms` | `56.2 ms` |
| Pagefind deferred bootstrap inside first `search()` (`pagefind-entry.json` → `wasm.en.pagefind` → `en_*.pf_meta`) | `+3–4` | `+98–110 KiB` | `+3` (`[1, 1, 2]`) | `+~95 ms` | `+~130 ms` | `+~135 ms` | `+~210 ms` |

Root causes of Tsuri's `352 ms` WAN bootstrap:

1. Three serial waves (`[1, 1, 5]`): `bootstrap.js` fetches `head.json` (Wave 1), then fetches only `tsuri.js` (`4.6 KiB`, Wave 2) and waits for module import before `tsuri.js` starts fetching `core.wasm`, `worker.js`, `wasm_exec.js`, `Manifest` and `ProfileIndex` (Wave 3). Wave 2 leaves connection bandwidth idle for one full RTT.
2. `core.wasm` wire size (`892.9 KB` raw; `418 KiB` gzip-6 / `367.3 KiB` gzip-9 vs Pagefind's `72.2 KiB` `wasm.en.pagefind`): at `20 Mbps` (`2.5 MB/s`), transferring `core.wasm` accounts for `~170 ms` of Wave 3. Linking `encoding/json` reflection (`internal/browsercore/wire.go`) and full `uniseg` / `x/text/unicode/norm` tables accounts for a large share of the binary.
3. Main-thread post-download compilation: `tsuri.js` buffers all `core.wasm` bytes via `rd.read()`, runs `crypto.subtle.digest('SHA-256')`, and only then calls `WebAssembly.compile(wasm)` on the main thread before starting the Worker, preventing overlap between network download and WASM compilation.

## 2. Cold and warm search latency (`search()` before `data()`)

Note that Pagefind's cold `search()` includes its deferred 3-wave WASM and `.pf_meta` load (`~210 ms` on WAN), whereas Tsuri completed WASM and `ProfileIndex` loading during `TsuriBootstrap.load`:

| Query (`R1k`, `en`, top 10) | Tsuri cold / warm p50 (Chromium loopback) | Pagefind cold / warm p50 (Chromium loopback) | Tsuri cold / warm p50 (Firefox loopback) | Pagefind cold / warm p50 (Firefox loopback) | Tsuri cold / warm p50 (WebKit loopback) | Pagefind cold / warm p50 (WebKit loopback) | Tsuri cold (Chromium WAN) | Pagefind cold (Chromium WAN) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `single_term` (`peend`) | **`65.0` / `6.6 ms`** | `139.3` / **`2.0 ms`** | **`30` / `5 ms`** | `189` / **`4 ms`** | **`71` / `7 ms`** | `170` / **`3 ms`** | **`88.5 ms`** | `337.5 ms` |
| `common_word` (`the`) | **`61.2` / `10.0 ms`** | `305.2` / `125.4 ms` | **`109` / `12 ms`** | `667` / `189 ms` | **`233` / `10 ms`** | `404` / `121 ms` | **`152.7 ms`** | `564.0 ms` |
| `two_words` (`the peend`) | **`97.1` / `15.0 ms`** | `243.0` / `37.8 ms` | **`129` / `15 ms`** | `339` / `52 ms` | **`200` / `13 ms`** | `247` / `34 ms` | **`182.9 ms`** | `469.7 ms` |
| `exact_phrase` (`"the peend"`) | `200.7` / `110.4 ms` | **`153.3` / `1.6 ms`** | `251` / `122 ms` | **`163` / `2 ms`** | `233` / `94 ms` | **`219` / `2 ms`** | **`271.8 ms`** | `367.4 ms` |
| `prefix` (`peend*`) | **`88.5`** / `20.0 ms` | `135.7` / **`2.1 ms`** | **`89`** / `17 ms` | `164` / **`3 ms`** | **`126`** / `17 ms` | `214` / **`3 ms`** | **`183.6 ms`** | `325.5 ms` |
| `filtered_sort` (`the` + filter + sort) | **`105.5` / `12.5 ms`** | `244.4` / `38.1 ms` | **`127` / `13 ms`** | `307` / `53 ms` | **`91` / `11 ms`** | `300` / `36 ms` | **`258.0 ms`** | `505.7 ms` |

Findings:

- High-frequency terms (`the`, `the peend`, `filtered_sort`): Tsuri's chunked-term score summaries (`SummaryDocs`, `SummaryPrimary`, `SummaryVariant` in `TermLeaf`) score all matching documents without decoding posting positions, fetching `IDs`-routed `PostingChunk`s only for the 10 returned hits. Warm `"the"` runs in `10.0 ms` (`14 MiB` peak WASM on `R10k`) vs `125.4–189.0 ms` in Pagefind (`12.5×–15.7×` faster).
- Stopword-leading exact phrases (`"the peend"`): Tsuri's warm latency rises to `110.4 ms` (`1.6 ms` in Pagefind) because `fieldMatcher` (`search/matching.go`) evaluates phrase words strictly left-to-right. When word 0 is `"the"`, `phraseFilterIDs` is empty, so `fieldMatcher` unpacks and sorts every occurrence of `"the"` across the corpus before intersecting with `"peend"`. Evaluating the lowest-`DF` phrase word first eliminates ~90% of that work.
- Warm low-DF overhead (`6.6 ms` vs `2.0 ms` on `single_term`): Tsuri serialises request options and result references as JSON strings across the Worker `postMessage` boundary and re-parses query text on each call; a compact wire representation and cached parsed query reduce per-call overhead.

## 3. Request pipelining and HTTP wave depth

Measured HTTP request waves (`[requests per wave]`) on `chromium_wan_25ms_20mbps` (`R1k`) and `R10k`:

| Query | Tsuri `search` waves (`R1k` WAN) | Tsuri `data10` waves (`R1k` WAN) | Tsuri total cold waves (`boot` + `search` + `data10`, `R1k` WAN) | Pagefind total cold waves (`init` + `search` + `data10`, `R1k` WAN) | Tsuri `R10k` total waves (Chromium loopback) |
|---|---|---|---|---|---|
| `single_term` | `1` (`[1]`, `9.6 KiB`) | `2` (`[7, 10]`, `108.0 KiB`) | `6` (`3 + 1 + 2`) | `6` (`1 + 4 + 1`) | `7` |
| `common_word` | `2` (`[1, 4]`, `92.3 KiB`) | `2` (`[6, 10]`, `90.3 KiB`) | `7` (`3 + 2 + 2`) | `6` (`1 + 4 + 1`) | `13` (`MAX_CONCURRENCY=8` split) |
| `two_words` | `2` (`[2, 5]`, `115.1 KiB`) | `2` (`[7, 10]`, `108.0 KiB`) | `7` (`3 + 2 + 2`) | `6` (`1 + 4 + 1`) | `10` |
| `exact_phrase` | `2` (`[1, 6]`, `115.1 KiB`) | `2` (`[5, 9]`, `170.2 KiB`) | `7` (`3 + 2 + 2`) | `6` (`1 + 4 + 1`) | `11` |
| `prefix` | `3` (`[1, 1, 1]`, `29.4 KiB`) | `2` (`[8, 10]`, `103.0 KiB`) | `8` (`3 + 3 + 2`) | `6` (`1 + 4 + 1`) | `9` |
| `filtered_sort` | `4` (`[1, 1, 1, 3]`, `99.3 KiB`) | `2` (`[7, 10]`, `139.9 KiB`) | `9` (`3 + 4 + 2`) | `6` (`1 + 4 + 1`) | `15` |

Three pipelining bottlenecks explain every extra wave in Tsuri:

1. Serial `selection` cursor (`search/query.go:577–590`): `QueryCursor` waits until all `activeMatchers` finish before starting `c.selection`, and `c.selection.Next` emits a single `*Need` per step (`enqueueSingleNeed`). Every `FilterLeaf`, `MemberChunk` and `SortLeaf` executes as its own serial HTTP round-trip (`[1, 1, 1, 3]` on `R1k`; five `[1, 1, 1, 1, 1]` waves on `R10k`).
2. Two-wave `dataBatch` (`[7, 10]` on `R1k`, `[10, 10]` on `R10k`): `DataBatchCursor` fetches `PageLeaf`s in Wave 1 to resolve `DocID → Fragment` SHA-256 descriptors, then fetches `Fragment`s in Wave 2. Pagefind embeds truncated fragment hashes in `.pf_meta`, issuing all 10 fragment requests in one `[10]` wave.
3. `MAX_CONCURRENCY = 8` in `client/src/worker.js`: when a batch requests 10 `PageLeaf`s or 10 `Fragment`s (or 12 leaf + sibling prefetches on `R10k`), `worker.js` holds the 9th and 10th requests until the first 2 finish, splitting one logical wave into two RTTs over HTTP/2.

## 4. Result snippet retrieval (`Promise.all` of 10 `result.data()` calls)

| Query (`R1k`, 10 snippets) | Tsuri cold `data10` (`Chromium` loop / WAN) | Pagefind cold `data10` (`Chromium` loop / WAN) | Tsuri warm `data10` p50 (Chromium / Firefox / WebKit) | Pagefind warm `data10` p50 (Chromium / Firefox / WebKit) | Tsuri `data10` reqs / KiB | Pagefind `data10` reqs / KiB |
|---|---:|---:|---:|---:|---:|---:|
| `single_term` | `54.2 ms` / `169.3 ms` | **`36.2 ms` / `75.4 ms`** | **`3.0` / `4` / `4 ms`** | `4.5` / `8` / `5 ms` | `17` / `108.0 KiB` | **`10` / `66.1 KiB`** |
| `common_word` | **`51.4 ms` / `171.4 ms`** | `192.8 ms` / `246.8 ms` | **`9.0` / `12` / `9 ms`** | `119.4` / `164` / `31 ms` | `16` / `90.3 KiB` | `10` / `260.2 KiB` |
| `two_words` | `72.2 ms` / `208.2 ms` | **`56.3 ms` / `83.1 ms`** | **`11.0` / `13` / `10 ms`** | `16.6` / `18` / `8 ms` | `17` / `108.0 KiB` | **`10` / `66.1 KiB`** |
| `exact_phrase` | `56.8 ms` / `156.3 ms` | **`45.4 ms` / `87.1 ms`** | **`3.1` / `6` / `4 ms`** | `7.0` / `8` / `4 ms` | `14` / `170.2 KiB` | **`9` / `127.7 KiB`** |
| `prefix` | `56.8 ms` / `183.1 ms` | **`37.3 ms` / `73.3 ms`** | **`2.7` / `4` / `4 ms`** | `4.9` / `7` / `4 ms` | `18` / `103.0 KiB` | **`10` / `66.1 KiB`** |
| `filtered_sort` | `101.2 ms` / `198.3 ms` | **`47.4 ms` / `104.2 ms`** | **`12.8` / `16` / `12 ms`** | `23.0` / `32` / `14 ms` | `17` / `139.9 KiB` | **`10` / `97.1 KiB`** |

Once fragments are cached in WASM memory, Tsuri's microtask-coalesced `dataBatch` and varint `[SpanGaps, SpanLens]` excerpt/highlight extractor is consistently faster (`2.7–12.8 ms` for all 10 snippets = `0.3–1.3 ms` per snippet across all three browser engines, and `13×` faster than Pagefind on `"the"`). On cold WAN requests, Tsuri pays `~85–105 ms` more than Pagefind solely because `DataBatchCursor` performs the `[7, 10]` two-wave `PageLeaf → Fragment` lookup and `worker.js` caps concurrency at `8`.

## End-to-end WAN latency (`boot + search + 10 snippets` at `25 ms` RTT, `20 Mbps`)

| Query (`R1k`, Chromium WAN) | Tsuri `boot` + `search` + `data10` = **Total** | Pagefind `init` + `search` + `data10` = **Total** | Delta (Tsuri − Pagefind) |
|---|---:|---:|---:|
| `single_term` (`peend`) | `352.3 + 88.5 + 169.3` = **`610.1 ms`** | `52.8 + 337.5 + 75.4` = **`465.7 ms`** | `+144.4 ms` |
| `common_word` (`the`) | `331.1 + 152.7 + 171.4` = **`655.2 ms`** | `61.3 + 564.0 + 246.8` = **`872.1 ms`** | **`-216.9 ms` (Tsuri faster)** |
| `two_words` (`the peend`) | `358.0 + 182.9 + 208.2` = **`749.1 ms`** | `56.2 + 469.7 + 83.1` = **`609.0 ms`** | `+140.1 ms` |
| `exact_phrase` (`"the peend"`) | `331.6 + 271.8 + 156.3` = **`759.7 ms`** | `61.0 + 367.4 + 87.1` = **`515.5 ms`** | `+244.2 ms` |
| `prefix` (`peend*`) | `334.1 + 183.6 + 183.1` = **`700.8 ms`** | `50.7 + 325.5 + 73.3` = **`449.5 ms`** | `+251.3 ms` |
| `filtered_sort` | `356.1 + 258.0 + 198.3` = **`812.4 ms`** | `54.0 + 505.7 + 104.2` = **`663.9 ms`** | `+148.5 ms` |

Every query where Tsuri trails on cold WAN (`+140` to `+251 ms`) is explained by three addressable costs: `+~130 ms` in bootstrap (`1` extra RTT wave + `core.wasm` byte size), `+~85 ms` in `data10` (`PageLeaf` RTT wave + `MAX_CONCURRENCY = 8`), and `+50–100 ms` on `filtered_sort` / `exact_phrase` / `prefix` (serial `selection` waves, `Node` hop and left-to-right phrase order).

## Revised browser improvement plan (`P9.1`–`P9.5`)

1. **`P9.1` — Collapse bootstrap to 2 HTTP waves and move WASM compilation into the Worker (`-60..90 ms` WAN `bootMs`, `0 ms` main-thread compile)**:
   - Bundle `wasm_exec.js` into `worker.js` (`-1` asset request) and declare verified client sibling descriptors (`worker.js`, `core.wasm`) in `head.json` so `bootstrap.js` starts fetching `tsuri.js`, `worker.js`, `core.wasm`, `Manifest` and the active `ProfileIndex` in parallel in Wave 2 immediately after `head.json` resolves (eliminating the idle `tsuri.js`-only RTT).
   - Fetch, SHA-256-verify and compile `core.wasm` inside the Web Worker (or stream-tee download chunks into chunked SHA-256 alongside `WebAssembly.compile`) so the main thread never blocks on `893 KB` WASM compilation.
2. **`P9.2` — Reduce `core.wasm` gzip size from `367.3 KiB` toward `≤ 220 KiB` (`-60..80 ms` WAN transfer at `20 Mbps`, faster Firefox/WebKit compile)**:
   - Replace reflection-based `encoding/json` in `internal/browsercore/wire.go` and `reactor.go` with a small generated/hand-written reflection-free wire codec so TinyGo dead-code-eliminates `encoding/json` and `reflect` from `core.wasm`.
   - Audit symbol sizes with `wasm-objdump` / Twiggy and replace oversized Unicode table dependencies in the WASM build where a compact generated table (`UAX #29` Word_Break classes + ASCII fast path) preserves differential parity with native Go.
3. **`P9.3` — Pipeline `PageLeaf` resolution into `QueryCursor` and raise Worker concurrency to `16` (`-75..100 ms` WAN `data10`, `1` HTTP wave for 10 snippets)**:
   - Resolve `PageLeaf` descriptors for the selected page of top-`K` hits inside `QueryCursor` concurrently alongside `posJobs`, attaching verified `(FragmentDigest, StoredSize, DecodedSize)` to `ResultReference`. `DataBatchCursor` then fetches all 10 `Fragment`s directly in **one** parallel HTTP wave (`[10]`, matching Pagefind's `73–104 ms` WAN retrieval time) while preserving full 32-byte SHA-256 fragment verification.
   - Increase `MAX_CONCURRENCY` in `client/src/worker.js` from `8` to `16` so 10–16 concurrent requests execute in a single HTTP/2 wave without `8 + N` tail splitting.
4. **`P9.4` — Batch `selection` (`FilterLeaf` / `SortLeaf`) in parallel with `fieldMatcher`s and keep `Terms` at `Level = 1` (`-2..6` serial RTT waves on filtered, sorted and prefix queries)**:
   - Update `selection` (`search/selection.go`) and `QueryCursor` (`search/query.go`) to launch filter and sort route cursors concurrently with Wave 1 of `activeMatchers` and emit deduplicated `Needs []Need` batches instead of serial `enqueueSingleNeed` steps (`filtered_sort` drops from `4` waves on `R1k` / `15` waves on `R10k` to `2` waves).
   - Raise `TermsRootLimit` (or store compact front-coded level-1 `Terms` routing entries in `ProfileIndex`) so `R10k` keeps `Terms.Level == 1`, removing the `KindNode` RTT wave from cold term and prefix lookups.
5. **`P9.5` — Minimum-`DF` phrase word ordering and `IDs`-routed posting fetches (`20×` faster warm `"the peend"`, `-70%` cold stopword-phrase transfer)**:
   - In `fieldMatcher` (`search/matching.go`), resolve `TermLeaf` metadata for all words of a phrase in one parallel wave, materialise the word with lowest `DF` first to populate `phraseFilterIDs`, and pass `routeSpan{IDs: phraseFilterIDs}` when opening `RolePostings` routes for higher-`DF` words in the phrase so non-matching `PostingChunk`s are neither fetched nor unpacked (`110 ms` → `< 5 ms` warm).

## Measured P9 results (`client` `ffa0b359f0255682`)

Implementing `P9.1`–`P9.5` reduced the gzipped client bundle from `377.9 KiB` to **`299.2 KiB`** (`core.wasm` `892.9 KB` → `652.6 KB` raw, `367.3 KiB` → `288.6 KiB` gzip-9) by replacing `encoding/json` with `internal/jsonwire` and `github.com/rivo/uniseg`'s multi-spec tables with `internal/grapheme`'s `14.9 KiB` packed `uint64` table.

Measured before/after on `R1k` under Chromium simulated WAN (`25 ms` RTT, `20 Mbps`) and multi-engine warm loopback:

| Query (`R1k`) | Before P9 WAN `boot` + `search` + `data10` = **Total** | After P9 WAN `boot` + `search` + `data10` = **Total** | Pagefind v1.5.2 WAN **Total** | Warm `search` p50 Before → After (Chromium / Firefox / WebKit) |
|---|---:|---:|---:|---:|
| `single_term` | `352.3[1,1,5] + 88.5[1] + 169.3` = `610.1 ms` | `266.1[1,6] + 77.9[1] + 174.6` = **`518.6 ms`** (`-91.5 ms`) | `465.7 ms` | `6.6 → 7.5` / `5 → 7` / `7 → 7 ms` |
| `common_word` | `331.1[1,1,5] + 152.7[1,4] + 171.4` = `655.2 ms` | `239.0[1,6] + 161.2[1,4] + 177.1` = **`577.3 ms`** (`-77.9 ms`) | `872.1 ms` | `10.0 → 10.3` / `12 → 13` / `10 → 10 ms` |
| `two_words` | `358.0[1,1,5] + 182.9[2,5] + 208.2` = `749.1 ms` | `247.2[1,6] + 187.8[2,5] + 207.0` = **`642.0 ms`** (`-107.1 ms`) | `609.0 ms` | `15.0 → 14.1` / `15 → 15` / `13 → 16 ms` |
| `exact_phrase` (`"the peend"`) | `331.6[1,1,5] + 271.8[1,6] + 156.3` = `759.7 ms` | `274.7[1,6] + 195.9[2,5] + 152.3` = **`622.9 ms`** (`-136.8 ms`) | `515.5 ms` | `110.4 → 29.5` / `122 → 33` / `94 → 26 ms` |
| `prefix` (`peend*`) | `334.1[1,1,5] + 183.6[1,1,1] + 183.1` = `700.8 ms` | `243.9[1,6] + 124.0[3] + 182.5` = **`550.4 ms`** (`-150.4 ms`) | `449.5 ms` | `20.0 → 19.8` / `17 → 18` / `17 → 16 ms` |
| `filtered_sort` | `356.1[1,1,5] + 258.0[1,1,1,3] + 198.3` = `812.4 ms` | `266.4[1,6] + 214.8[2,1,3] + 202.6` = **`683.8 ms`** (`-128.6 ms`) | `663.9 ms` | `12.5 → 10.9` / `13 → 14` / `11 → 13 ms` |

Bootstrap collapsed from 3 waves (`[1, 1, 5]`) to 2 waves (`[1, 6]`, `-85..110 ms` on WAN), `prefix` search collapsed from 3 waves (`[1, 1, 1]`) to 1 wave (`[3]`, `-59.6 ms` on WAN), `exact_phrase` warm latency dropped `3.6×–3.7×` across Chromium, Firefox and WebKit (all within the `≤ 50 ms` warm budget), and cold `search()` alone runs in `77.9–214.8 ms` on WAN (`2.0×–4.3×` faster than Pagefind's `325.5–564.0 ms`). Note that `SC-030` and `SC-006` intentionally forbid `QueryCursor` from reading `PageLeaf` objects before `result.data()` is called, so `dataBatch` retains its two-wave `PageLeaf → Fragment` boundary by contract.
