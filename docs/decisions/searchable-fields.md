# Searchable fields

Status: **agreed design**; boost values pending independent ranking vectors. Requirements: TSURI-003, TSURI-005, TSURI-006, TSURI-009.

## Field identity

A field owns its text, token positions, byte spans and display-token length.

**Field names.** Body, the resolved title and each explicitly selected metadata field are distinct fields, named `body`, `title` and `meta:<name>`.

**Matching across fields.** A plain word may match in any field of a document. A phrase must fit inside one field: a body position never joins a title or metadata position.

**Where identity is kept.** Field identity is preserved through postings, matching, ranking, result references and lazy data. Fields are never concatenated with position gaps, and field identity is never encoded in retrieval keys.

**Trees.** Each field has its own term tree, and each document's field lengths are one row of the statistics tree (TSURI-006).

**Coverage.** Body and title cover every document, including empty ones. A metadata field covers only documents that have a value for it.

## Field selection and title

Metadata becomes searchable only when it is selected (`--metadata`, TSURI-007.2). Stored metadata, filters and sorts are not searchable merely because they exist.

The title is resolved once, in this order:

1. the `title` metadata value
2. the caller-supplied title
3. the first `title` element outside the body
4. the first `h1`
5. the URL

The name `meta:title` is reserved.

## Analysis

`analysis.AnalyseText(text, language, weight)` analyses plain text without HTML interpretation, under extraction profile `tsuri-text-v1`. It returns canonical display text, field-local byte spans, positions and terms under the language profile.

- Unicode white space collapses to one space, and invisible characters are removed as in HTML extraction.
- Punctuation-only runs are display text without a token.
- NFC, stemming, compound and emoji rules are shared with body analysis.
- Positions start at zero in every field.

Weights: body 24, title 48, selected metadata 24.

## Ranking

The document score is the sum, over query words and the fields they match, of BM25 using that field's statistics (TSURI-006 ranking). Field lengths never normalise another field's score.

## Open

- Independent ranking vectors must confirm the title and metadata weights before the ranking profile is frozen.

## Required regressions

| Assertion | Check |
|---|---|
| A-SC029-001 | Handwritten text, spans, positions and terms for two fields, each starting at position zero |
| A-SC029-002 | Portuguese, emoji, punctuation-only, empty text and invalid UTF-8 (invalid UTF-8 fails with no partial output) |
| A-SC029-003 | Separate body, title and metadata positions and lengths; same key and position in two fields never merged; deterministic order; no caller aliasing |
| A-SC029-004 | Duplicate identities, incompatible analyser or profile, and malformed occurrences are rejected |

Retrieval tests cover:

- title-only and metadata-only matches
- cross-field phrase rejection
- termless body documents
- chunked large terms in non-body fields
- incremental field edits and removals
- browser parity
