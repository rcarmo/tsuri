# Chunk size and public update bytes

A **16 KiB target for collection leaves, posting/member chunks and internal nodes**, with a 4 KiB minimum and 64 KiB maximum, is the comparison baseline. A later [controlled 64 KiB study](chunks-64k-measurements.md) favoured all-64 for the user's priority of minimal requests; it is now the leading configuration for representative-workload testing. The production workload is 10,000 pages averaging roughly 2,000 words: about 20 million source words. Inline-posting and embedded-root limits stay at 4 KiB.

The smaller-leaf alternative below uses 4/16/8 KiB leaf/posting/node targets. On the measured 1,000-page and 2,500-page corpora, it reduced the three-word edit delta by 23–25% for a 2–2.4% increase in total compressed bytes, compared with the current 8/16/16 KiB targets. It remains comparative evidence, not the selected starting configuration.

Status: earlier smaller-chunk comparison, 5 November 2026; superseded as a recommendation by the request-prioritised 64 KiB study. Production parameters are unchanged. The representative 10,000-page × 2,000-word workload has not been measured. Recheck at that workload and after the P5 format changes. In the tables below, 'candidate' refers to the measured smaller-leaf alternative.

## Bounds

These are targets for the chunker's row-size accounting, before gzip. They are not compressed object sizes. Record framing, repeated context and delta-ID encoding also affect the final size.

| Role | Current min / target / max | Candidate min / target / max |
|---|---|---|
| Terms, filters, stats, values, sorts | 2 / 8 / 32 KiB | 1 / 4 / 16 KiB |
| Postings, members | 4 / 16 / 64 KiB | 4 / 16 / 64 KiB |
| Internal nodes | 4 / 16 / 64 KiB | 2 / 8 / 32 KiB |

Keep the 4 KiB inline-posting and embedded-root limits for this comparison. Keep these bounds fixed within a format version: changing them rechunks otherwise unchanged data and creates a one-off sync cost.

## Method

- Source: `fe05cea314220c21c384eca9b8ff66824c4f969c`; Go 1.27.3, Linux arm64, `GOMAXPROCS=2`.
- Generate the first 1,000 or 2,500 pages of `internal/refcorpus`, seed 1. The generator's existing `R65k()` function supplies vocabulary and language settings only; no 65,536-page run was made. Source HTML totals 7,955,736 and 19,944,032 bytes respectively.
- Use HTML titles, source keys and URLs from the corpus. IDs are the zero-based source order and stay fixed across rebuilds. Body and title are searchable; no extra searchable metadata fields are selected. Generated filters and sorts remain present.
- Call `index.BuildGeneration` for the whole corpus before and after each independent change. Change only `tree.Parameters` through a temporary bounds override. Compare the sets of content digests. Sum the actual gzip file lengths of new objects and the changed manifest. Count the manifest once.
- The comparison holds lineage and revision constant to test content identity, including a zero-delta no-op assertion. Actual publication also changes the manifest revision and `head.json`. Head, client assets, transport headers, filesystem blocks and sync protocol overhead are excluded from the byte figures.
- These are full public-builder measurements, without private state, filesystem publication or network transfer. They establish the reusable object sets, not end-to-end update latency or transfer time.
- Run each configuration sequentially inside a separate cgroup with `memory.max=1400M`, no swap and `memory.oom.group=0`; use `GOMEMLIMIT=1000MiB`, a 6 GiB virtual-address limit and a 600-second timeout. The study cgroup recorded zero OOM events.
- Early exploratory runs used different title handling and diagnostic posting changes. The tables below use only the final runs with unchanged posting semantics. The temporary source changes and executable were removed after the study.

One run per configuration and operation. The one-page changes target page 500 or page 1,250; results vary with page vocabulary, length and chunk boundaries. Ten-page edits use ten distinct pages selected by a seed-1 permutation. These are synthetic data, not Sashimi measurements.

MB means 1,000,000 bytes; KiB means 1,024 bytes. Earlier disk-space figures used `du`; allocated disk space is larger than the gzip byte sum used here.

## 1,000 pages

The three-word edit inserts `heron kingfisher egret` at the start of the first paragraph. The typo replaces one ` the ` with ` teh ` without changing the word count.

| Targets: leaf / posting / node (KiB) | Total MB | Objects | Three-word edit MB | New objects | Typo kB | Ten-page edit MB |
|---|---:|---:|---:|---:|---:|---:|
| 2 / 4 / 8 | 14.859 | 8,203 | 0.928 | 636 | 28.7 | 4.346 |
| 4 / 8 / 8 | 14.243 | 4,882 | 1.184 | 573 | 41.7 | 4.897 |
| **4 / 16 / 8** | **14.206** | **4,709** | **1.300** | **573** | **45.2** | **4.927** |
| 8 / 16 / 16 (current) | 13.869 | 3,168 | 1.724 | 497 | 39.2 | 5.184 |
| 16 / 16 / 16 | 13.647 | 2,346 | 2.270 | 419 | 56.5 | 5.245 |

The candidate saves 24.6% of the three-word edit bytes and adds 2.4% to the total index bytes. It creates 49% more files in the full index. The single typo is 15% more expensive on the sampled page: smaller targets do not improve every individual edit.

The 2 KiB leaves reduce the edit bytes further, but create 2.6 times as many files as the current defaults. Doubling leaves to 16 KiB saves only 1.6% of total bytes while increasing the edit delta by 32%.

## 2,500 pages

| Measure | Current 8 / 16 / 16 | Candidate 4 / 16 / 8 | Smaller postings 4 / 8 / 8 |
|---|---:|---:|---:|
| Total compressed MB | 33.496 | 34.177 | 34.308 |
| Total objects | 7,352 | 10,789 | 11,366 |
| No-op new objects / bytes | 0 / 0 | 0 / 0 | 0 / 0 |
| Typo, kB | 53.0 | 60.2 | 59.5 |
| Three-word edit, MB | 2.241 | 1.730 | 1.413 |
| Three-word edit, new objects | 554 | 613 | 612 |
| Three-word edit / baseline bytes | 6.7% | 5.1% | 4.1% |
| Add one page, MB | 1.991 | 1.478 | 1.438 |
| Remove one page, MB | 2.263 | 1.744 | 1.426 |
| Ten-page edit, MB | 10.074 | 8.757 | 8.328 |

The candidate saves 22.8% of the three-word edit bytes, 25.8% on addition and 22.9% on removal. It adds 2.0% to total bytes and 46.7% to the file count. New objects for the three-word edit increase by 10.6%, so a sync that pays a high per-file cost may gain less than the byte saving suggests.

Keeping both the baseline and the three-word edited generation requires 35.736 MB with the current bounds or 35.908 MB with the candidate (union of immutable objects and manifests; heads excluded). For this edit, retaining the previous generation almost cancels the candidate's larger live index.

The added page is a copy of the selected page with one extra word, a fresh URL and a fresh ID. It is not a random new page. Ten-page edits insert short phrases near the start of each page; batching shares rewritten leaves, but it can still change a large fraction of the index.

A full library rebuild, including extraction and analysis, took 7.7–7.9 seconds at 1,000 pages and 19.2–19.4 seconds at 2,500 pages for the current/candidate settings. These are single-run timings without publication. They do not establish the P2 latency or memory budgets.

## Posting lookup costs

Each sample locates a body term and reads its entire posting list in the English profile. Take 40 seed-1 samples per document-frequency band. The rare band is the lower half of terms by frequency; the top band is the highest 0.1%. This excludes head/manifest, ranking statistics, result values and fragments; it is not a complete search benchmark.

| Corpus / band | Current fetches / KiB | Candidate fetches / KiB | 4 / 8 / 8 fetches / KiB |
|---|---:|---:|---:|
| 1,000 / rare | 2.0 / 15.3 | 2.0 / 9.8 | 2.0 / 9.8 |
| 1,000 / top | 4.8 / 23.3 | 4.8 / 20.4 | 6.0 / 20.7 |
| 2,500 / rare | 2.0 / 13.7 | 2.0 / 12.6 | 2.0 / 12.8 |
| 2,500 / top | 5.9 / 31.7 | 5.9 / 28.7 | 8.3 / 29.5 |

At 2,500 pages, 8 KiB posting chunks reduce the edit from 1.730 MB to 1.413 MB, but increase sampled top-term fetches from 5.9 to 8.3. Keep 16 KiB posting chunks for a balance between sync bytes and query requests. If sync bytes dominate and query requests are cheap, 4 / 8 / 8 remains an option to measure on the actual site.

## Posting-level amplification

Adding the same words at the end of the page still changes almost the same bytes as inserting them at the start. In the 2,500-page run, the current layout writes 2,240,668 bytes for the insertion and 2,240,695 for the append. Both rewrite 354 term leaves and 181 posting chunks.

`format.Posting.WordCount` repeats the field's word count in every term posting, while the statistics tree also stores field word counts. Any word-count change therefore rewrites all postings for that field/document, even when existing term occurrences do not move. Insertion near the start also changes later positions. See `index/terms.go` and `format/types.go`.

P5 should measure retrieving word counts from the statistics tree, and evaluate a positional layout that limits edit amplification. Preserve phrase matching, occurrence deduplication, surface strings and scoring. Moving positions or word counts can add query reads; accept it only with reviewed semantic vectors and measured query costs. Omitting positions or replacing word counts with constants is not a valid format proposal.

## Evidence and remaining work

The workspace study kit is at `/work/notes/tsuri-chunk-study/`: bounds patch, source harness, replay instructions and eight final run logs. It changes no production code. The chunker regression vectors pass after restoring the source.

- Measure the selected 16/16/16 KiB targets on a representative R10k corpus averaging roughly 2,000 words per page and on the real Sashimi corpus. Use matching R1k and R5k checkpoints under the same isolated limits. R20k remains a later stress target.
- Add multiple edited pages and repeated timings; report median and p95 deltas and query costs.
- Include complete queries, browser caching and sync filesystem overhead when those integrations are available.
- Re-run after the P5 codec changes. Bounds selected for the present positional postings may not remain the best choice.
