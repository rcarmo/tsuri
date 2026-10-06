# Compact query results and lazy page data

Status: implementation contract. Engine pagination is a separate planned extension.

## Pagefind comparison

The inspected Pagefind source returns all ranked matches with compact page references, scores and matching locations. Its JavaScript result wrapper loads the page fragment through `data()`. The default UI displays five results and calls `data()` for rendered entries; load-more extends that visible list. The core does not cap results to five or automatically sort by publication date.

Source: `/workspace/tmp/pf/src/pagefind_web/src/{search.rs,lib.rs}`, `pagefind_web_js/lib/coupled_search.ts`, `pagefind_ui/default/{ui-core.js,svelte/ui.svelte}`. This is source-derived behaviour, not a measured Pagefind benchmark.

## Current replacement contract

- Query returns complete matching document IDs, scores and owned counted positions/effective weights. URLs, titles, excerpts, fragment descriptors and display metadata are absent from initial results.
- Equal relevance scores use ascending stable document ID. Equal explicit sort values and missing values also use ascending document ID; missing values remain last in either direction. This replaces URL tie-breaking and intentionally changes tied order.
- Matching validates postings identity, DF, word-count agreement and dependency digests. Query does not fetch query-values/display/reference columns merely to resolve every match. Explicit sort may fetch only its required sort column; filters/facets retain their defined memberships and full-match counts.
- Lazy references carry document ID, profile, generation and counted locations/weights. They are self-contained; no result-handle registry, saved query or accumulating result history exists in the engine/worker. Word-count validation may retain a compact scalar when available from postings; filter-only references resolve their bounds from the document at retrieval.
- `data()` validates generation and document membership, resolves authoritative URL/profile/word count, validates location bounds/weights, then loads only that document's reference and fragment. It returns URL/title/excerpt/highlights/sub-results. References do not authenticate query membership.
- Repeated calls retain the existing caller-local successful data Promise; failed retrieval can be retried. Engine operation ownership, cancellation, request-atomic cache admission, stale-supply rejection and snapshot checks remain required.
- Browser results expose `{id, score, data()}`. Initial URL is removed. Preview displays five results and resolves details only for displayed entries. Load-more adds five; a new search replaces the visible generation and ignores stale asynchronous completions.

Native and browser APIs use the same match semantics. Native callers requesting page data use lazy reference resolution rather than depending on URL-bearing search results. Do not keep a legacy browser fallback or duplicate query engine.

## Beyond Pagefind

A later request can specify an offset/limit (proposed default20). The engine selects the requested candidates before occurrence/detail materialisation; slicing an already-built complete response is insufficient. Total/facet counts retain full-match meaning. Publication-date descending is an explicit typed sort on a configured source field, never document-ID or indexing-time inference. Limit/profile defaults must be recorded in that slice's contract and acceptance fixtures before implementation.

## Required regressions

- Equal-score documents whose URL and ID orders disagree return ascending IDs without loading query-values, fragment-reference or fragment records.
- Exact/prefix/phrase match sets, scores and counted weights remain handwritten golden values; no URL field in the initial browser result/reference.
- Explicit sort and filter/facet queries retain typed values, missing-last ordering, complete counts and ID ties without resolving unrelated display information.
- `data()` resolves one requested page, rejects stale generation, forged profile/ID, out-of-range or unordered positions, invalid weights and corrupted/missing dependencies without partial output or cache promotion.
- Cold and repeated query loading checks count object kinds. Repeat query/data ownership remains isolated; no saved query registry.
- The 10k measurement records query-only and query-plus-first-data costs separately, complete result counts and source-bound assets. Native allocation measurements precede browser performance runs.

Existing URL-bearing fixtures and SC006/028 loading expectations must be updated explicitly. Previous acceptance evidence belongs to the former contract; do not silently relabel it.
