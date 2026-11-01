# Compact query results and lazy page data

Status: **agreed contract**. Requirements: TSURI-006.10, TSURI-009.

## Contract

- **Query results.** A query returns complete matching document IDs, scores and owned per-field positions and effective weights. Initial results contain no URLs, titles, excerpts, fragment descriptors or display metadata.
- **Tie order.** Equal relevance scores use ascending document ID. Equal explicit sort values also use ascending document ID. Missing sort values come last in either direction.
- **What a query loads.** Matching validates postings context, DF and word-count agreement. A query never loads the values tree or fragments to resolve matches. An explicit sort loads only that field's sort tree. Filters and facets use their memberships and full-match counts.
- **Lazy references.** A reference carries the document ID, profile, generation and per-field locations and weights. It is self-contained: the engine and worker keep no result-handle registry, saved query or result history.
- **`data()`.**
  - Validates the generation and the document's membership.
  - Resolves the URL from the values tree and lengths from the statistics tree, and validates location bounds and weights.
  - Loads that document's fragment.
  - Returns the URL, title, excerpt, highlights and sub-results.
  - A reference does not authenticate query membership.
  - Repeated calls reuse the caller-local successful Promise; a failed retrieval can be retried.
- **Browser API.** Browser results expose `{id, score, data()}`. The preview displays five results and resolves details only for displayed entries. Load-more adds five; a new search replaces the visible set and ignores stale asynchronous completions.
- **Paging.** An optional page (offset and limit, default limit 20) selects candidates before materialising locations or details. Totals and facet counts always count the full match set.
- **Publication-date order.** Descending publication date is an explicit typed sort on a configured field, never inferred from document IDs or indexing time.

Native and browser APIs share one engine and one set of match semantics.

## Pagefind comparison

Pagefind (`bf17396721be637cc67c8ed7ead1dc7b8ac43d96`) also returns all ranked matches with compact page references, scores and locations, and loads the page fragment through `data()`. Its default UI shows five results and calls `data()` only for rendered entries. Tsuri keeps that shape and adds:

- typed sorts
- explicit pages
- per-field locations
- generation-bound references

## Required regressions

- Equal-score documents whose URL and ID orders disagree return ascending IDs without loading values or fragments.
- Exact, prefix and phrase match sets, scores and weights equal handwritten golden values. No URL appears in initial results or references.
- Sorted, filtered and faceted queries keep typed values, missing-last order, complete counts and ID ties without loading display data.
- `data()` resolves one page. It rejects a stale generation, a forged profile or ID, out-of-range or unordered positions, invalid weights and corrupt or missing dependencies, with no partial output and no cache admission.
- Cold and repeated loading tests count objects by role.
