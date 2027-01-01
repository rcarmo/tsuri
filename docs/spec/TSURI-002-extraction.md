# TSURI-002 HTML extraction

`tsuri-extraction-v0` converts one UTF-8 HTML document into display text, weighted display tokens and anchors. [TSURI-003/004](TSURI-003-analysis.md) derives searchable terms from the tokens. The rules below also define metadata, filters and sorts.

Rules marked *source-derived* follow Pagefind v1.5.2 (`pagefind/src/fossick/parser.rs` and `mod.rs` at commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`) as a design reference. No Pagefind build or output was used.

## API

```go
func analysis.ExtractHTML(sourceKey string, document []byte) (analysis.Extraction, error)
func analysis.ExtractHTMLWithTitle(sourceKey string, document []byte) (analysis.Extraction, string, error)
```

The caller supplies `sourceKey`. `ExtractHTML` does not derive identity, URL or eligibility from a filesystem path, and performs no I/O. `ExtractHTMLWithTitle` also returns the first non-empty HTML title before the body, with collapsed white space. Both results use one parse.

Each `data-tsuri-<name>` attribute below has a `data-pagefind-<name>` alias. When both are present, `data-tsuri-<name>` applies.

## Requirements

| ID | Requirement | Origin |
|---|---|---|
| TSURI-002.1 | Content roots are elements with `data-tsuri-body`. A marked element inside another marked element is part of the outer root. Root discovery skips excluded elements and their descendants; an excluded mark cannot suppress eligible content. Without an eligible marked element, use an eligible `<body>` or the document node, still applying exclusions. | source-derived |
| TSURI-002.2 | `head`, `style`, `script`, `noscript`, `label`, `form`, `svg`, `footer`, `nav`, `iframe` and `template`, and elements with `data-tsuri-ignore`, contribute no display text, token or anchor. Every `ignore` value excludes text, including unrecognised values. | source-derived |
| TSURI-002.3 | Character references are decoded. Every sequence of Unicode `White_Space` characters, including U+00A0, becomes one U+0020 in display text. U+200B, U+2060 and U+FEFF are removed without splitting tokens; U+200C and U+200D are kept. Display text has no leading or trailing space. | source-derived, extended |
| TSURI-002.4 | Adjacent inline elements join: `in<span>line</span>` is one token. HTML block elements (including `p`, `div`, `li`, headings, table cells and sectioning elements), `br` and `img` insert a boundary. | Tsuri |
| TSURI-002.5 | `data-tsuri-index-attrs` lists comma-separated attribute names. Their values precede the element's content, use the enclosing weight and have origin `attribute`. Other attributes, including `img` `alt`, are not indexed. | source-derived |
| TSURI-002.6 | A display token is a maximal run of display text without U+0020 that contains at least one Unicode letter, number, mark or other symbol (`So`). Runs of punctuation alone stay in display text without a token. Each token takes the next position, starting at 0. `start` and `end` are UTF-8 byte offsets into display text; `end` is exclusive. A token's weight and origin are those of its first letter, number, mark or symbol. | source-derived, changed |
| TSURI-002.7 | Body text has weight 24 and origin `body`. Text inside `h1` to `h6` has origin `heading` and weight 168, 144, 120, 96, 72 or 48 respectively, unless an explicit weight encloses it. | source-derived |
| TSURI-002.8 | `data-tsuri-weight` sets a multiple of body weight for its subtree. The value is clamped to 0–10 and multiplied by 24. A positive value has weight at least 1; zero or negative values have weight 0; an unparseable value has weight 24. | source-derived |
| TSURI-002.9 | An eligible element with a non-empty `id` inside a content root is an anchor, with white space removed from the id. Ignore parsed ids containing U+0000. For duplicate normalised ids, keep the first occurrence in document order. `text` is the element's display text. `start_position` is the position of the first token that starts inside it; `end_position` is that of the first token starting after it. An element without tokens has equal start and end. | source-derived, extended |
| TSURI-002.10 | `language` is the lower-cased `lang` attribute of `<html>`, or `unknown` when it is absent or empty. | source-derived |
| TSURI-002.11 | Input larger than 8 MiB returns `ErrDocumentTooLarge` before parsing. | Tsuri |
| TSURI-002.12 | `data-tsuri-meta`, `data-tsuri-filter` and `data-tsuri-sort` give `Extraction.Fields` metadata, filters and sorts. They are read on every element in the document, inside or outside a content root and inside ignored elements. The value is `name` or `name:value`, split at the first colon, with both parts trimmed of Unicode `White_Space`. Without a colon the value is the element's text: its descendant text with TSURI-002.3 white-space rules and TSURI-002.4 boundaries, excluding the TSURI-002.2 element list but not `data-tsuri-ignore` elements. | source-derived, extended |
| TSURI-002.13 | An empty name or value, or one containing U+0000, makes the attribute contribute nothing. Filter values for one field accumulate as a set. For metadata and sorts the first element in document order with a non-empty value wins. | Tsuri |
| TSURI-002.14 | A sort value is a number when it matches `-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?` and is finite as a double; it is then stored in canonical number text (TSURI-009.17). Otherwise it is a string. | Tsuri |
| TSURI-002.15 | Without a `title` metadata value, `Fields.Meta["title"]` is not set; the consumer's title applies. | Tsuri |

## Differences from the reference design

- Display text contains no sentinel strings for anchors or weights. Weights, origins and anchors are structured fields.
- Tsuri does not append a full stop to block text. Block boundaries are separate tokens; excerpt and section boundaries belong to TSURI-004.
- The block list includes table headers, rows, `pre`, `blockquote`, `main`, `header` and other HTML block elements. In the reference, `<th>A</th><th>B</th>` produces one word.
- Anchors have an exclusive end position and an element name.
- Tokens of punctuation alone, such as `&`, take no position, so a phrase can span them. The reference counts them as words.
- U+2060 and U+FEFF are removed as well as U+200B.
- One field per `meta`, `filter` or `sort` attribute; the reference's comma-separated lists and `[attribute]` forms are not supported. Sort types are inferred per value and must agree across live documents (TSURI-009.17); the reference sorts a field numerically only when every value parses as a number.

The numeric sort grammar is recognised by an ASCII scanner without runtime regular expressions. Syntax and finite-double canonicalisation follow TSURI-002.14, including rejection of a leading plus, whitespace, incomplete decimals or exponents and non-ASCII digits. The browser core dependency gate rejects linked `regexp` and `regexp/syntax` packages; test-only grammar comparisons stay outside the production graph.

Extraction retains at most four bytes of temporary style data per display rune, including unused capacity and a fixed 1024-byte allowance. Token and anchor coordinates and weights follow the rules above across inline style changes.

## Acceptance

| Scenario | Fixture | Expected result |
|---|---|---|
| `SC-027` | [filters/*.html](../../testdata/fixtures/filters/) | [filters/expected.json](../../testdata/fixtures/filters/expected.json) (`fields`) |
| `SC-023` | [inline-ignore.html](../../testdata/fixtures/extraction/inline-ignore.html) | [inline-ignore.expected.json](../../testdata/fixtures/extraction/inline-ignore.expected.json) |

The expected vector was written by hand from the rules above. Unit tests in `analysis/extract_test.go` cover the rules the fixture omits.
