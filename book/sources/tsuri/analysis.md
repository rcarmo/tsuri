# TSURI-003 and TSURI-004: linguistic analysis, Snowball stemmers and CJK segmentation

`tsuri-analysis-v1` derives searchable terms from extracted display tokens and analyses queries with identical rules across native Go and `core.wasm`.

## Language profiles (`analysis.ProfileFor`)

`ProfileFor(language)` selects a profile by the lower-cased primary BCP 47 subtag:

| Subtag(s) | Profile | Stemming and tokenisation |
|---|---|---|
| `en` | `en` | Fold (`NFD` → strip `Mn` → `NFC`), then Snowball v3.0.0 `english`. |
| `pt` | `pt` | Restore unaccented `-cao`/`-coes`/`-oes`/`-aes`/`-ao`, normalise `-ões`/`-ães`/`-ãos` → `-ão`, stem with Snowball `portuguese`, fold key, and emit folded-surface stem as a `variant` key when distinct. |
| `de`, `es`, `fr`, `it`, `nl`, `sv`, `no` (`nb`/`nn`), `da`, `fi` | `de`, `es`, `fr`, `it`, `nl`, `sv`, `no`, `da`, `fi` | Stem lower-cased NFC surface with the corresponding Snowball v3.0.0 stemmer (`stemFirst: true`), fold the stem, and emit the folded-surface stem as a `variant` key when distinct (`Bücher` ↔ `bucher`, `pêcheurs` ↔ `pecheur`). |
| `zh`, `ja`, `ko` | `zh`, `ja`, `ko` | Dedicated per-language `ProfileIndex`; unstemmed NFC + folding with per-character CJK tokenisation. |
| Any other / empty | `unknown` | Unstemmed NFC + case folding + NFD mark removal + Greek final-sigma (`ς` → `σ`) folding. |

## CJK, compound and emoji rules

- Zero-dictionary CJK segmentation (`analysis.IsCJKRune`, `analysis.IsCJKDelimiter`): Han ideographs (`unicode.Han`), Hiragana (`unicode.Hiragana`), Katakana (`unicode.Katakana`, plus `ー` / `々`) and trailing combining marks are emitted as individual positioned `Token`s in both document extraction and `AnalyseQuery`, while CJK and fullwidth punctuation (`。`, `、`, `「`, `」`, `（`, `）`, etc.) acts as a token delimiter. Contiguous CJK runs in queries form adjacent position phrases (`p, p+1, …`), matching mid-sentence Chinese, Japanese and mixed-script runs with exact UTF-16 `<mark>` highlights.
- Compound splitting: tokens split on non-word punctuation and `camelCase` / `HTTPServer` case transitions into `compound` sub-terms sharing the token's display position and dividing its weight.
- Emoji clustering: UAX #29 extended grapheme clusters (`internal/grapheme`) starting with `unicode.So` or regional-indicator flags emit `emoji` terms at the token's position.
- Span coordinates: token `Start` and `End` record UTF-8 byte offsets into `DisplayText`; `search` converts highlight spans to UTF-16 code-unit offsets for JavaScript.
