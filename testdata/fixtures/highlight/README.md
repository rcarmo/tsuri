# Highlight fixture

Original MIT-licensed page for SC-004 ([spec](../../../docs/spec/TSURI-012-browser.md#acceptance)). `highlight.expected.json` was written by hand from TSURI-002.6, TSURI-003.3–003.10 and TSURI-009.12–009.15; offsets were computed from the hand-written token list, not by Tsuri. Do not regenerate it from the implementation.

| File | SHA-256 |
|---|---|
| `highlight.html` | `3851faddbb566ce275b58d286bc029e1487cb42df6668506c99d683535def2e7` |
| `highlight.expected.json` | `50989a8e209a6d5212c189b3db4b877a4748ed0cd5b6450557a8841e9702c6c3` |

Reasoning:

- The page is indexed under source key `highlight` and URL `/highlight.html`. It has 21 display tokens. `Café` in the heading is precomposed (U+00E9); `cafe&#x301;` in the paragraph is decomposed (U+0065 U+0301). The 🐟 tokens are `So` symbols: four UTF-8 bytes and two UTF-16 code units, so byte and UTF-16 offsets differ after them.
- Query `camel case cafe`: `camel` matches position 8 (`camelCase`, through its compound part); `case` matches position 8 (compound part) and position 18; `cafe` matches positions 0 and 5 (both fold to key `cafe`). Position 8 holds two query words and is marked once.
- Fewer than 30 tokens: the excerpt is the whole display text without ellipses, with four marks.
- Heading sections: `intro` covers positions 0–9 and `markup` positions 10–20. Each section is shown whole, so neither excerpt has an ellipsis (TSURI-009.13 applies within the section).
- The `<img … onerror=…>` text is escaped in the source; rendering must keep it as text, so `window.__tsuriInjected` stays undefined.
