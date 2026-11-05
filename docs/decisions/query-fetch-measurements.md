# Complete-query object fetches

A cold `duckment` query on the existing 5,000-page synthetic index fetched **32 chunks plus head and manifest**, totalling 192,175 bytes, to rank matches and display ten results with snippets. Searching without resolving result data fetched five chunks after opening the index.

Measured 5 November 2026 using the existing native CLI and published index from `fe05cea314220c21c384eca9b8ff66824c4f969c`. The CLI drives the same search/data cursors as the client. This is a fetch-count measurement, not a browser or network-latency measurement.

## Cold requests

Each row starts a fresh engine with the default object cache and asks for at most ten English-profile results. Querying searches body and title. `Data` is then called for each returned result to resolve its URL/title and render an excerpt. Reads shared between results are counted once when served from the engine cache.

| Query | Matches | Results displayed | Open | Match/rank | Result data | Total requests | Compressed bytes |
|---|---:|---:|---:|---:|---:|---:|---:|
| `ithumable` | 603 | 10 | 2 | 5 | 24 | 31 | 165,450 |
| `duckment` | 214 | 10 | 2 | 5 | 27 | 34 | 192,175 |
| `the` | 3,537 | 10 | 2 | 25 | 22 | 49 | 525,044 |
| `the duckment` | 214 | 10 | 2 | 29 | 27 | 58 | 420,539 |
| `"duckment plaifonds"` | 1 | 1 | 2 | 8 | 3 | 13 | 87,138 |
| `duckm*` | 214 | 10 | 2 | 7 | 27 | 36 | 194,501 |
| `zxqnonexistentword` | 0 | 0 | 2 | 0 | 0 | 2 | 10,680 |

The synthetic corpus uses generated vocabulary; `duckment` is an example term with 214 matching pages. The absent word lies outside the routed key ranges, allowing rejection without a leaf read. Other absent words may still require tree reads.

## Breakdown for `duckment`

| Phase | Objects | Bytes |
|---|---|---:|
| Open | `head.json` + manifest | 10,680 |
| Match and rank | 2 routing nodes, 2 term leaves, 1 posting chunk | 37,277 |
| Display ten results | 7 statistics leaves, 10 values leaves, 10 fragments | 144,218 |

The 34 fetched paths are all distinct. Bootstrap is two requests per cold open, not per query while the snapshot is still fresh. Result data is lazy: a client that has not called `data()` has not fetched those 27 chunks. JavaScript, worker and WASM assets, HTTP headers and transport compression are excluded.

For `the`, matching reads 21 posting chunks plus two routing nodes and two term leaves. Its ten selected results share more statistics/values leaves, so result-data reads drop to 22 despite the larger match count. The two-word query reads both lists before intersection; a small result count does not bound its posting reads.

## Limits and planning

The existing index uses 8 KiB collection-leaf targets and 16 KiB posting/internal-node targets. These counts do not measure the proposed 16 KiB baseline or larger configurations, and the corpus is not the representative 10,000-page × roughly 2,000-word workload.

P0/P2 should repeat these traces on that workload for leaf/posting/node targets 16/16/16, 16/32/32 and 32/64/32 KiB. Report opening, matching/ranking and result data separately, including bytes and cache reuse. Larger postings primarily help frequent terms; ordinary-query traffic in this sample is dominated by statistics, values and full fragments for displayed results.

Command template:

```sh
GOMAXPROCS=2 GOMEMLIMIT=512MiB \
  prlimit --as=6442450944 -- timeout 60 \
  /tmp/tb/tsuri search --out /tmp/tb/pub --profile en --trace --limit 10 'duckment'
```

Runs joined the existing isolated study cgroup before executing; it recorded zero OOM events. Trace JSON and the runner are saved at `/work/notes/tsuri-query-traces/`. The command's `fetch_phases` partitions all reads into `open`, `query` and per-result `data` arrays. No index rebuild or production source change was needed.
