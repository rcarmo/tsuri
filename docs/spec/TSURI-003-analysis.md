# TSURI-003 and TSURI-004: linguistic analysis

`tsuri-analysis-v0` derives searchable terms from the display tokens of an [extraction](TSURI-002-extraction.md) and analyses queries with the same rules. Excerpts, highlighting and browser parity belong to later slices of TSURI-004 and to `SC-003`/`SC-004`.

Design reference: Pagefind v1.5.2, `pagefind/src/fossick/splitting.rs` and `mod.rs` at commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`. Rules marked *source-derived* follow that source. Expected results come from Tsuri fixtures and Snowball reference data, not from Pagefind output.

## API

```go
func analysis.ProfileFor(language string) analysis.Profile
func analysis.AnalyseDocument(e analysis.Extraction) analysis.Analysis
func analysis.AnalyseQuery(query, language string) []analysis.QueryWord
```

Neither function does I/O. `AnalyserVersion` is `tsuri-analysis-v0`; an index records it, and a change to any rule below changes it.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-003.1 | The profile is chosen by the primary subtag of the language tag, ignoring case: `en` selects `en`, `pt` selects `pt`, anything else selects `unknown`. | Tsuri |
| TSURI-003.2 | `en` and `pt` use the Snowball 3.0.0 `english` and `portuguese` algorithms. `unknown` does not stem. There is no stopword removal. | source-derived |
| TSURI-003.3 | Each display token is converted to NFC. Its *surface* keeps Unicode letters, numbers and marks, each lower-cased with the simple one-rune mapping. | source-derived, changed |
| TSURI-003.4 | The *key* of a surface is its folded form stemmed under the profile. Folding decomposes to NFD, removes nonspacing marks (`Mn`), maps U+03C2 (final sigma) to U+03C3 and recomposes to NFC. | source-derived, extended |
| TSURI-003.5 | A non-empty surface gives a `word` term with the token's weight. | source-derived |
| TSURI-003.6 | A token is split into compound parts at runs of characters that are not letters, numbers or marks, before an upper-case letter that follows a lower-case letter, and before the last upper-case letter of an upper-case run that a lower-case letter follows. Parts are lower-cased. If there is more than one part, or the only part differs from the surface, each part of two or more characters gives a `compound` term. Compound terms share the weight: the token weight divided by the number of such parts, at least 1, or 0 when the token weight is 0. | source-derived, changed |
| TSURI-003.7 | Each grapheme cluster that starts with an `So` character or a regional indicator gives an `emoji` term whose key and surface are the cluster, with the token's weight. | source-derived, changed |
| TSURI-003.8 | Terms are ordered by token position, then word, compound parts in order, emoji in order. | Tsuri |
| TSURI-003.9 | `AnalyseQuery` splits the query on Unicode `White_Space` and analyses each word as a token with weight 0 and no origin. Words with no terms are dropped; the rest are numbered from 0. | source-derived |
| TSURI-004.1 | All terms from one token share its position. `word_count` is the number of display tokens. | source-derived |
| TSURI-004.2 | Token `start` and `end` are UTF-8 byte offsets into display text. A browser client converts them to UTF-16 before use. | Tsuri |

## Language notes

- Folding happens before stemming on both the index and query sides, so a query without accents finds accented text. Snowball's Portuguese rules were written for accented input, and some stems differ after folding: `nação` gives `naca` and `nações` gives `naco`. The fixtures record this.
- The simple lower-case mapping turns `İ` into `i`; the full mapping's `i` + U+0307 folds to the same key. Dotless `ı` stays distinct, because there is no Turkish profile.
- Greek capitals lower-case to `σ`, never `ς`. Folding final sigma makes `ΟΔΟΣ` and `οδος` match.
- Chinese, Japanese and Thai need a segmenter and are not supported.

## Differences from the reference design

- Tokens are NFC-normalised before analysis, so precomposed and decomposed spellings give the same surface and key.
- Folding recomposes to NFC after removing marks, so Hangul and other scripts with canonical compositions keep their composed form in keys.
- Final sigma folds to sigma.
- Compound splitting uses only the case and character rules above. The reference uses a general case-conversion library that also splits some letter and digit boundaries.
- Compound parts must have at least two characters, not two UTF-8 bytes.
- Emoji detection uses character categories and grapheme clusters rather than an emoji list, so symbols such as `©` are also emoji terms.
- Surfaces are recorded for every term, not only when folding changes the spelling.

## Stemmer provenance

The generated stemmers, the Snowball runtime and their digests are listed in [internal/stem/README.md](../../internal/stem/README.md). `analysis.TestSnowballConformance` checks 1,868 words against [Snowball reference data](../../testdata/snowball/README.md).

## Acceptance

| Scenario | Fixture | Expected result |
|---|---|---|
| `SC-024` | [en.html](../../testdata/fixtures/analysis/en.html) | [en.expected.json](../../testdata/fixtures/analysis/en.expected.json) |
| `SC-024` | [pt.html](../../testdata/fixtures/analysis/pt.html) | [pt.expected.json](../../testdata/fixtures/analysis/pt.expected.json) |
| `SC-024` | [unknown.html](../../testdata/fixtures/analysis/unknown.html) | [unknown.expected.json](../../testdata/fixtures/analysis/unknown.expected.json) |

Expected stems were taken from Snowball's reference data, or produced by Snowball 3.0.0's C `stemwords` program where the folded word is not in that data. Spans and other values were written by hand from the rules above.
