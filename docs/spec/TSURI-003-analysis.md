# TSURI-003 and TSURI-004: linguistic analysis

`tsuri-analysis-v1` derives searchable terms from the display tokens of an [extraction](TSURI-002-extraction.md) and analyses queries with the same rules. Excerpts, highlighting and browser parity belong to later slices of TSURI-004 and to `SC-003`/`SC-004`.

Design reference: Pagefind v1.5.2, `pagefind/src/fossick/splitting.rs` and `mod.rs` at commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`. Rules marked *source-derived* follow that source. Expected results come from Tsuri fixtures and Snowball reference data, not from Pagefind output.

## API

```go
func analysis.ProfileFor(language string) analysis.Profile
func analysis.ExtractText(value, language string, weight uint8) (analysis.Extraction, error)
func analysis.AnalyseDocument(e analysis.Extraction) analysis.Analysis
func analysis.AnalyseQuery(query, language string) []analysis.QueryWord
```

Neither function does I/O. `AnalyserVersion` is `tsuri-analysis-v1`. An index records it; any change to the rules below or to the generated stemmers changes it.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-003.1 | The profile is chosen by the primary subtag of the language tag, ignoring case: `en` selects `en`, `pt` selects `pt`, anything else selects `unknown`. | Tsuri |
| TSURI-003.2 | `en` and `pt` use the Snowball 3.0.0 `english` and `portuguese` algorithms. `unknown` does not stem. There is no stopword removal. | source-derived |
| TSURI-003.3 | Each display token is converted to NFC. Its *surface* keeps Unicode letters, numbers and marks, each lower-cased with the simple one-rune mapping. | source-derived, changed |
| TSURI-003.4 | *Folding* decomposes to NFD, removes nonspacing marks (`Mn`), maps U+03C2 (final sigma) to U+03C3 and recomposes to NFC. Under `en` and `unknown`, the *key* of a surface is its folded form, stemmed under `en`. | source-derived, extended |
| TSURI-003.4a | Under `pt`, the surface is *prepared*, stemmed, and the stem is folded. Preparation applies only to surfaces consisting entirely of letters and marks. In such a surface of at least three characters, it replaces the first matching ending of `coes`, `cao`, `oes`, `aes`, `ao` with `ções`, `ção`, `ões`, `ães`, `ão`. It then replaces the first matching ending of `ões`, `ães`, `ãos` with `ão` if at least one character precedes it. When the folded surface gives a different key, that key is a *variant* key. | Tsuri, provisional |
| TSURI-003.5 | A non-empty surface gives a `word` term with the token's weight. A variant key gives a second term, with `variant` true, immediately after it. A surface or part whose key is empty, such as a lone combining mark, gives no term; its token keeps its position. | source-derived, extended |
| TSURI-003.6 | A token is split into compound parts at runs of characters that are not letters, numbers or marks, before an upper-case letter that follows a lower-case letter, and before the last upper-case letter of an upper-case run that a lower-case letter follows. Parts are lower-cased. If there is more than one part, or the only part differs from the surface, each part of two or more characters gives a `compound` term. Compound terms share the weight: the token weight divided by the number of such parts, at least 1, or 0 when the token weight is 0. Compound parts have variants on the same terms as words. | source-derived, changed |
| TSURI-003.7 | Each grapheme cluster that starts with an `So` character or a regional indicator gives an `emoji` term whose key and surface are the cluster, with the token's weight. | source-derived, changed |
| TSURI-003.8 | Terms are ordered by token position, then word, compound parts in order, emoji in order. | Tsuri |
| TSURI-003.9 | `AnalyseQuery` splits the query on Unicode `White_Space` and analyses each word as a token with weight 0 and no origin. Words with no terms are dropped; the rest are numbered from 0. | source-derived |
| TSURI-003.10 | A query word matches a document position when one of its `word` or `emoji` keys, primary or variant, equals the key of any document term at that position. Query compound parts do not take part in matching; ranking and phrase rules belong to TSURI-009. | Tsuri |
| TSURI-004.1 | All terms from one token share its position. `word_count` is the number of display tokens. | source-derived |
| TSURI-004.2 | Token `start` and `end` are UTF-8 byte offsets into display text. A browser client converts them to UTF-16 before use. | Tsuri |

## Portuguese keys

Snowball's Portuguese algorithm expects accented input. Its suffix rules match `ção`, `ões` and similar endings, so folding first loses conflations such as `informação`/`informações` → `inform`. Snowball also leaves the `-ão` plurals unmerged: `nação` → `naçã`, `nações` → `naçõ`. Tsuri therefore stems before folding, restores common endings typed without accents, merges the `-ões`, `-ães` and `-ãos` plurals into `-ão`, and indexes the folded spelling's key as a variant so that any exact form is found with or without accents.

`go run ./cmd/analysis-eval -pt <voc.txt>` compares the rules on snowball-data `portuguese/voc.txt` (commit `a0ec0d0`, 32,016 words). Snowball's stems of the listed words define 16,702 reference classes. These classes are a morphological proxy, not relevance judgements, so the figures measure recall of Snowball's own conflations and new key sharing, not precision.

| Rule | Exact form found with and without accents | Class pairs found, document/query accented | accented/unaccented | unaccented/unaccented | `-ão` plural pairs found in all four combinations | Class pairs sharing a key that share none under stem then fold |
|---|---|---|---|---|---|---|
| Fold, then stem | 32,016/32,016 | 113,508/123,382 | 113,508/123,382 | 113,508/123,382 | 10/328 | 269 |
| Stem, then fold | 30,678/32,016 | 123,382/123,382 | 118,025/123,382 | 113,508/123,382 | 10/328 | 0 |
| + variant | 32,016/32,016 | 123,382/123,382 | 118,235/123,382 | 113,508/123,382 | 10/328 | 269 |
| + restoration | 31,263/32,016 | 123,382/123,382 | 121,770/123,382 | 120,652/123,382 | 120/328 | 8 |
| + plural | 30,433/32,016 | 123,382/123,382 | 118,025/123,382 | 113,508/123,382 | 10/328 | 209 |
| + restoration + plural | 31,263/32,016 | 123,382/123,382 | 121,770/123,382 | 120,652/123,382 | 326/328 | 217 |
| **Adopted:** + restoration + plural + variant | 32,016/32,016 | 123,382/123,382 | 121,980/123,382 | 120,652/123,382 | 326/328 | 483 |

The unaccented-document, accented-query column equals the accented/unaccented column in every row. The command lists the newly connected class pairs with example words:

- Variant keys connect words that differ only in accents, such as `alemã` and `além`, or `ali` and `aliás`. Folding before stemming connects the same 269 pairs.
- Restoration connects unaccented words to accented ones with the same folded stem, such as `mao` with `má` and `mãe`, and `paes` with `pão` and `pá`.
- The plural rule connects `-ão` singulars with their plurals, such as `ação`/`ações` and `adesão`/`adesões`. It also connects `anões` (`anão`) with the name `Ana`.

## Known limitations

These cases are recorded in the Portuguese fixture:

| Document | Query | Result | Cause |
|---|---|---|---|
| `mão` | `maos` | no match | `-aos` is not restored, because `caos` and similar words would change; `maos` keeps its own key |
| `maos` | `mão` | no match | as above |
| `mãos` | `maos` | match | variant key of `mãos` |
| `má` | `mão`, `mãos` | match | `mão` and `má` stem to `mã` and `má`, which fold to the same key |
| `Moraes` | `morão` | match | Snowball stems `moraes` to `mora`, as `morão` folds to; restoration does not change this |
| `vulnerável` | `vulneraveis` | no match | inflection and accents both differ |
| `1ao` | `1ao` | match | not prepared: the surface contains a digit |

## Language notes

- `en` folds before stemming. Snowball's English rules apply only to ASCII letters, so `résumé` is left unstemmed unless folded first, and the English reference vocabulary has no accented words.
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
- Portuguese stems before folding, prepares endings and adds variant keys. The reference folds before stemming in every language.

Plain-text extraction is available separately as `ExtractText`, with identical field-local display text, tokens and coordinates to `AnalyseText` but without term generation or stemming. `AnalyseText` composes extraction and document analysis. Lazy field displays use extraction only; a 300-token title display has at most 500 allocations. Invalid UTF-8 produces no partial extraction.

## Analysis storage

Document analysis reserves term storage for the display-token count before appending occurrences. Compound, variant and emoji terms may grow beyond that reservation. Ordering, positions, weights and owned output remain unchanged, including a non-nil empty term array. A focused 300-token plain-word fixture permits at most 96 KiB allocated per analysis; this is an engineering regression bound, not a corpus or browser budget.

## Searchable-field derivation

`SC-029` specifies field analysis and public collection assembly. `index.AnalyseDocument` derives a `DocumentAnalysis` from an assigned `index.Document`, its analysis profile and an ordered metadata selection (TSURI-006 profile assembly).

- `body` uses the existing extraction and weights without rewriting its positions.
- `title` uses non-empty `Extraction.Fields.Meta["title"]` before the supplied document title. It is analysed as plain text with weight 48. An empty title remains an empty field.
- Selected metadata uses `meta:<name>`, plain-text analysis and weight 24. Absent selected values create no field; unselected metadata cannot retrieve a document. `title` is reserved and cannot also be selected as metadata.
- Fields use the body's language profile and appear in manifest index order: body, title, then present selected metadata names in byte order. Their display coordinates and lengths are independent; no separator positions join fields.
- Empty, duplicate, malformed UTF-8 or NUL-bearing metadata names fail without partial output. Malformed UTF-8 in selected values or the effective title also fails without partial output.

`index.BuildProfileTerms` assembles fields into one profile-wide terms tree; `index.BuildTerms` is its single-field wrapper. Each term row identifies its field. Repeated document IDs, invalid field contexts and out-of-range positions return a typed error and no partial tree. The same retrieval key in body and title keeps its independent positions, weights and posting-local word count. Statistics rows hold sparse field-index/word-count pairs without URLs; values rows hold URLs and fragment descriptors (TSURI-006).

## Stemmer provenance

The generated stemmers, the Snowball runtime and their digests are listed in [internal/stem/README.md](../../internal/stem/README.md). `analysis.TestSnowballConformance` checks 1,868 words against [Snowball reference data](../../testdata/snowball/README.md).

## Acceptance

| Scenario | Fixture | Expected result |
|---|---|---|
| `SC-024` | [en.html](../../testdata/fixtures/analysis/en.html) | [en.expected.json](../../testdata/fixtures/analysis/en.expected.json) |
| `SC-024` | [pt.html](../../testdata/fixtures/analysis/pt.html) | [pt.expected.json](../../testdata/fixtures/analysis/pt.expected.json) |
| `SC-024` | [unknown.html](../../testdata/fixtures/analysis/unknown.html) | [unknown.expected.json](../../testdata/fixtures/analysis/unknown.expected.json) |

Expected stems were taken from Snowball's reference data, or produced by Snowball 3.0.0's C `stemwords` program where the folded word is not in that data. Spans and other values were written by hand from the rules above.
