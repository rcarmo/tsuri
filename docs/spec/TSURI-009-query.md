# TSURI-009 query syntax, phrases, prefixes and excerpts

This document refines [SPEC.md §5, §6 and §7](../SPEC.md) for the native query engine (package `search`): query syntax, quoted phrases, prefix queries, their ranking under `tsuri-ranking-v1`, and plain excerpts with highlight ranges and heading sub-results (TSURI-004). Metadata fields, filters and sorts are specified separately. It extends [TSURI-006](TSURI-006-index.md), whose exact-word rules are unchanged. `tsuri-ranking-v1` is pre-release; it is frozen at the first tagged release.

## Query syntax

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.1 | A query is split on Unicode `White_Space`. A double quote (U+0022) toggles phrase mode and also separates words; an unterminated phrase ends with the query. Words inside one pair of quotes form a *phrase*; other words are *plain*. | Tsuri |
| TSURI-009.2 | A plain word ending in one or more `*` is a *prefix word*; the asterisks are removed. Inside a phrase, `*` is removed and has no effect. | Tsuri |
| TSURI-009.3 | Each word is analysed by `AnalyseQuery` rules (TSURI-003.9). Words with no terms are dropped. A phrase with one remaining word is an exact plain word; a phrase with none is dropped. A query with no remaining words returns no results. | Tsuri |
| TSURI-009.4 | Results must match every plain word, prefix word and phrase (AND). | Tsuri |

## Prefix words

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.5 | The *prefix* of a prefix word is the fold (TSURI-003.4) of its first surface. A prefix word matches a document position that holds a term whose key starts with the prefix, or whose key is a proper prefix of the prefix and whose folded surface starts with the prefix. It also matches what the same word matches as an exact plain word. A prefix word whose prefix is empty is an exact plain word. | Tsuri |
| TSURI-009.6 | The reader loads every postings leaf whose range intersects the keys that start with the prefix, plus the leaves holding each proper prefix of the prefix that is at least one character long (inverse-prefix lookup). It loads no other postings leaf. | Tsuri |
| TSURI-009.7 | An occurrence that the exact word matches has factor 1. Any other matched occurrence has factor `p / s`, where `p` is the rune length of the prefix and `s` the rune length of the occurrence's folded surface when it starts with the prefix, or of its key otherwise. | Tsuri |

## Phrases

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.8 | A phrase of words `w0 … wn` matches a document at position `p` when each `wi` matches position `p + i` as an exact word (TSURI-003.10). Positions are display-token slots, so compound parts of one token never satisfy two phrase words, and a phrase may cross element boundaries within the body. Stemmed keys and diacritic variants match as for exact words. | Tsuri |
| TSURI-009.9 | A phrase word's occurrences count for ranking and highlighting only at positions that belong to a phrase match. | Tsuri |

## Ranking

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.10 | Each plain word, prefix word and phrase word is scored with the BM25 formula of TSURI-006 (k1 = 1.2, b = 0.75). Its document frequency counts the distinct documents it matches. At each matched position one occurrence counts: a non-variant one before a variant one, then the greatest weight × factor. An occurrence matched only through a variant key (TSURI-003.4a), whether the query term or the document term is the variant, has its factor halved; this prefers the spelling the user typed. Term frequency is the sum of weight × factor / 24 over counted occurrences. Every postings entry for a document must give the same word count; otherwise the query fails with `inconsistent`. | Tsuri |
| TSURI-009.11 | Equal scores are ordered by URL, as in TSURI-006. `Result.Positions` lists every counted position in ascending order. | Tsuri |

## Excerpts and sub-results

| ID | Requirement | Owner |
|---|---|---|
| TSURI-009.12 | `search.MakeExcerpt(fragment, positions, window)` selects `window` consecutive display tokens (default 30). With no positions inside the fragment it starts at token 0. Otherwise it starts where the window holds the most distinct positions, earliest on a tie, and never past `n − window`. A fragment of at most `window` tokens is used whole. A fragment that fails validation (TSURI-005) gives an empty excerpt and no sub-results. | Tsuri |
| TSURI-009.13 | The excerpt text is the fragment text from the first selected span's start to the last selected span's end, with `…` (U+2026) before it when tokens precede the window and after it when tokens follow. Each position in the window is highlighted once, as a range over its span without leading and trailing characters that are not letters, numbers or marks; when none remain, the whole span. | Tsuri |
| TSURI-009.14 | Highlights are returned twice: as UTF-8 byte offsets and as UTF-16 code-unit offsets into the excerpt text. Clients slice JavaScript strings only with the UTF-16 ranges. Text is plain: callers render it as text or escape it. | Tsuri |
| TSURI-009.15 | A heading anchor is an anchor whose element is `h1`–`h6`. Its section runs from its start position to the next heading anchor's start, or to the end. `search.SubResults(fragment, positions, window)` returns one sub-result per section holding a position, in document order: anchor ID, heading text, URL with `#` and the anchor ID, and an excerpt chosen as in TSURI-009.12 within the section. Positions before the first heading anchor produce no sub-result. | Tsuri |

## Acceptance

| Scenario | Check |
|---|---|
| SC-021 | A reviewed corpus of surface/stem collisions, diacritic variants and compound parts gives the reviewed documents for exact, prefix and quoted queries, the reviewed phrase eligibility, exact matches ranked above prefix-only matches, and highlights on the reviewed surfaces. |

Excerpt and sub-result selection, ellipses and UTF-16 offsets are also covered by unit tests with reviewed expectations; browser rendering is SC-004.
