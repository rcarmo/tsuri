# TSURI-006 index generation, loading and ranking

This document refines [SPEC.md §4, §6 and §7](../SPEC.md) for a complete (non-incremental) build, the manifest and head, segmented loading by a native reader, and the first ranking profile. Incremental builds, private state, filters, sorts, prefixes, phrases, excerpts, the browser client and publication are specified separately.

Package `index` writes a generation. Package `search` reads one through a `Fetcher`.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-006.1 | `index.Build` takes documents with caller-assigned `uint32` IDs, canonical URLs, titles and extractions. IDs and URLs must be unique and URLs non-empty. A build with no documents fails. | Tsuri |
| TSURI-006.2 | Each document is analysed with `analysis.AnalyseDocument`. Postings are built per analysis profile with `index.Postings`. Every live profile has a language root, including termless profiles; its postings descriptor is zero when no terms exist, while filter-only queries and facets remain available. | Tsuri |
| TSURI-006.3 | A generation is a set of files under one root: `head.json`, `manifests/<sha256>.json`, `objects/<sha256>.cbor.gz` and `fragments/<sha256>.cbor.gz` (TSURI-005). Building the same documents with the same options gives identical bytes. | Tsuri |
| TSURI-006.4 | Postings terms are cut into leaves in key order. A leaf takes terms while its encoded payload stays within `LeafBytes` (default 128 KiB); a single larger term forms its own leaf. Query values and fragment references use fixed logical buckets `docID / DocsPerLeaf` (default 256), separately by profile; sort values also partition by field. Sparse gaps allocate no rows. Each document has one fragment. | Tsuri, proposal |
| TSURI-006.5 | A directory lists at most `Fanout` entries (default 256). Postings directory ranges are the first and last key of each leaf; document-value ranges are the first and last ID written as ten decimal digits. When there are more children than `Fanout`, directories are grouped into a parent level until one root remains. | Tsuri, proposal |
| TSURI-006.6 | The manifest is the JSON object below, written compactly with a final newline. It contains no digest of itself and no build time or path. | Tsuri |
| TSURI-006.7 | `head.json` is `{"schema":"tsuri-head-v1","format_major":1,"manifest":{"path","digest","size"}}`. The manifest path is `manifests/<digest>.json`. The client entry is added with the browser client (SC-022). | Tsuri |
| TSURI-006.8 | `Output.Write` writes objects, fragments and the manifest that differ from the files present, then `head.json` last through a uniquely named temporary file and rename. When `head.json` already holds the same bytes, it is not written at all. `Output.Write` is a local, single-writer exporter: it has no parent precondition, journal or receipt, and is not a publication implementation (TSURI-007). | Tsuri |
| TSURI-006.9 | A `Fetcher` receives a byte limit with each request and must fail with `size_limit` rather than return or read more than one byte beyond it: 4 KiB for the head, 1 MiB for the manifest and the descriptor's stored size for objects. `search.Open` verifies the manifest's size and SHA-256 against the head, rejects unknown fields and unsupported schema or format versions, and requires the manifest's analyser and ranking versions to equal its own (`incompatible_analyser`, `incompatible_ranking`). | Tsuri |
| TSURI-006.10 | A query loads only the objects it needs: for each query key, the directory path to the leaf whose range contains it; then the query-value leaves of surviving documents after filtering. Unsorted queries load no fragment-reference or sort leaves. Explicit sorting loads only the requested field. A result's data request loads its reference path and fragment. | Tsuri |
| TSURI-006.11 | Each object is decoded with `format.DecodeRecord` and then checked in the context that referenced it (TSURI-006.13). Objects first loaded by a request are cached, under their full descriptor (kind, digest, stored and decoded size), only when the whole request succeeds; after any failure they are discarded and fetched again by a later request. A reference whose descriptor differs from a cached object with the same digest fails with `descriptor` and is never served from the cache. Cached objects are checked again in each new context. Resident and pending objects share a byte-accounted LRU bound: 32 MiB by default, configurable with `Options.CacheBytes` (zero selects default; negative disables caching). Oversized records remain uncached. Evicted records are fetched and verified again. The bound covers retained cache ownership, not query-held references or verifier working maps. | Tsuri |
| TSURI-006.12 | Any fetch, decoding or consistency failure ends the request with a `search.Error` naming the path and code, and no results or fragment. A missing directory range, key or language is not a failure: it matches nothing. | Tsuri |
| TSURI-006.13 | Each object is checked in context when loaded. A directory in the postings tree holds only directories and postings leaves, and one in the document tree only directories and document-value leaves. A child directory's first `low` and last `high` equal its parent entry's range. A postings leaf's first and last keys equal its entry's range, and it names the manifest's analyser and its language root's profile. A document-value leaf's first and last IDs, written as ten digits, equal its entry's range; document-tree ranges must be ten decimal digits. A fragment's document and URL equal its document values. A document value's profile and word count must equal those in the postings that matched it. Failures are `inconsistent`, `incompatible_analyser` or `descriptor`. A filter leaf's first and last filter keys equal its entry's range. | Tsuri |
| TSURI-006.14 | `search.Verify` loads the whole generation with the checks of TSURI-006.13, and also requires each language root's document count and total words to equal its document values, every postings word count to equal the document's value, and every postings document to have values in that profile. A filter tree holds only directories and filter leaves; each membership's documents have values in that profile, and the fragment of each document lists exactly the filter values whose memberships hold it. Every document's sort fields have the manifest's types, and every manifest sort field is used by a document. | Tsuri |

## Manifest

New builds emit `tsuri-manifest-v2` with per-profile column roots, as defined in [query metadata layout](../decisions/query-metadata-layout.md). Its global `documents` descriptor is zero; `query_values` and `fragment_refs` are required per profile, and `sort_values` maps fields to optional roots. Numeric routing groups fixed logical buckets by fanout and allows at most 32 directory levels. Whole-generation verification checks exact query/reference membership and every reachable directory, including reused subtrees, against candidate inventory before publication.

Readers retain this v1 representation for older generations:

```json
{"schema":"tsuri-manifest-v1","format":{"major":1,"minor":0},"analyser":"tsuri-analysis-v1","ranking":"tsuri-ranking-v1","lineage":"…","revision":1,"languages":[{"profile":"en","documents":4,"total_words":10,"postings":{"kind":2,"digest":"…","stored_size":…,"decoded_size":…},"filters":{"kind":2,…}}],"documents":{"kind":2,…},"sorts":{"date":"string","rank":"number"}}
```

| Field | Meaning |
|---|---|
| `lineage` | Caller-supplied index lineage name |
| `revision` | Caller-supplied search-content revision |
| `languages` | One entry per analysis profile, in profile order: live document count, total display tokens, postings directory root and, when any of its documents has a filter, filter directory root (TSURI-009.20) |
| `sorts` | Each live sort field and its type (TSURI-009.17); omitted when there are none |
| `documents` | Document-values directory root |

## Ranking: `tsuri-ranking-v1`

A query is analysed with `analysis.AnalyseQuery` under the requested profile. A query word matches an occurrence when any of its keys equals the occurrence's key; compound-part query terms do not match. A document matches when every query word matches at least one occurrence in it. For query word *w* and document *d*:

- the occurrences of *w* in *d* are the distinct `(document, position)` occurrences of all of *w*'s keys (TSURI-005.9);
- tf(*w*, *d*) is the sum of their weights divided by 24, the body weight;
- *n*(*w*) is the number of documents of the profile in which *w* matches;
- *N* is the profile's live document count, and avgdl its total display tokens divided by *N*;
- |*d*| is the document's display-token count.

$$
\mathrm{score}(d) = \sum_{w} \ln\!\left(1 + \frac{N - n(w) + 0.5}{n(w) + 0.5}\right) \cdot \frac{\mathrm{tf}(w,d)\,(k_1 + 1)}{\mathrm{tf}(w,d) + k_1\left(1 - b + b\,\frac{|d|}{\mathrm{avgdl}}\right)}
$$

with *k*₁ = 1.2 and *b* = 0.75. Results are ordered by descending score, then ascending URL. Each result lists its matched positions in ascending order.

Prefixes, phrases, filters, sorts, excerpts and sub-results are specified in TSURI-009. Searchable title and metadata fields are the next architecture repair.

## Acceptance

| Scenario | Check |
|---|---|
| SC-005 | A query whose next required object is defective fails with that object's code, returns no results or fragment, and does not cache the object. The defective objects are the TSURI-005 goldens. |
| SC-026 | A fixture corpus builds identically twice; every reference from the head resolves to a file with the declared digest; reviewed queries return reviewed URLs and scores; a query fetches only its routed objects and no fragment until data is requested. |

SC-026 scores come from `tools/ranking-oracle/oracle.ts`, which applies the formula to hand-counted term frequencies and lengths in `testdata/fixtures/index/expected.json`, without Tsuri's analyser or index.
