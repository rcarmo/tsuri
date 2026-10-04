# TSURI-002 HTML extraction

`tsuri-extraction-v0` converts one UTF-8 HTML document into display text, searchable term occurrences, weights and anchors. Its tokenisation is provisional; [TSURI-003](../SPEC.md#5-text-analysis) replaces it with the language profiles. Metadata, filters, sorts and title extraction belong to later requirements.

Rules marked *source-derived* follow Pagefind v1.5.2 (`pagefind/src/fossick/parser.rs` and `mod.rs` at commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`) as a design reference. No Pagefind build or output was used.

## API

```go
func analysis.ExtractHTML(sourceKey string, document []byte) (analysis.Extraction, error)
```

The caller supplies `sourceKey`. `ExtractHTML` does not derive identity, URL or eligibility from a filesystem path, and performs no I/O.

Each `data-tsuri-<name>` attribute below has a `data-pagefind-<name>` alias. When both are present, `data-tsuri-<name>` applies.

## Requirements

| ID | Requirement | Origin |
|---|---|---|
| TSURI-002.1 | Content roots are elements with `data-tsuri-body`. A marked element inside another marked element is part of the outer root. Without a marked element, the root is `<body>`. | source-derived |
| TSURI-002.2 | `head`, `style`, `script`, `noscript`, `label`, `form`, `svg`, `footer`, `nav`, `iframe` and `template`, and elements with `data-tsuri-ignore`, contribute no display text, occurrence or anchor. Every `ignore` value excludes text, including unrecognised values. | source-derived |
| TSURI-002.3 | Character references are decoded. Every Unicode white-space sequence, including U+00A0, becomes one space in display text. Display text has no leading or trailing space. | source-derived |
| TSURI-002.4 | Adjacent inline elements join: `in<span>line</span>` is one token. HTML block elements (including `p`, `div`, `li`, headings, table cells and sectioning elements), `br` and `img` insert a boundary. | Tsuri |
| TSURI-002.5 | `data-tsuri-index-attrs` lists comma-separated attribute names. Their values precede the element's content, use the enclosing weight and have origin `attribute`. Other attributes, including `img` `alt`, are not indexed. | source-derived |
| TSURI-002.6 | A term is a maximal run of Unicode letters, marks and decimal digits, converted with Unicode lower-case mapping. Each term occupies the next display-token position, starting at 0. | provisional |
| TSURI-002.7 | Body text has weight 24 and origin `body`. Text inside `h1` to `h6` has origin `heading` and weight 168, 144, 120, 96, 72 or 48 respectively, unless an explicit weight encloses it. | source-derived |
| TSURI-002.8 | `data-tsuri-weight` sets a multiple of body weight for its subtree. The value is clamped to 0–10 and multiplied by 24. A positive value has weight at least 1; zero or negative values have weight 0; an unparseable value has weight 24. | source-derived |
| TSURI-002.9 | Every element with a non-empty `id` inside a content root is an anchor, with white space removed from the id. `text` is the element's display text. `start_position` is its first term position; `end_position` is one past its last. An element without terms has equal start and end at the next term position. | source-derived, extended |
| TSURI-002.10 | `language` is the lower-cased `lang` attribute of `<html>`, or `unknown` when it is absent or empty. | source-derived |
| TSURI-002.11 | Input larger than 8 MiB returns `ErrDocumentTooLarge` before parsing. | Tsuri |

## Differences from the reference design

- Display text contains no sentinel strings for anchors or weights. Weights, origins and anchors are structured fields.
- Tsuri does not append a full stop to block text. Block boundaries are separate tokens; excerpt and section boundaries belong to TSURI-004.
- The block list includes table headers, rows, `pre`, `blockquote`, `main`, `header` and other HTML block elements. In the reference, `<th>A</th><th>B</th>` produces one word.
- Anchors have an exclusive end position and an element name.

## Acceptance

| Scenario | Fixture | Expected result |
|---|---|---|
| `SC-023` | [inline-ignore.html](../../testdata/fixtures/extraction/inline-ignore.html) | [inline-ignore.expected.json](../../testdata/fixtures/extraction/inline-ignore.expected.json) |

The expected vector was written by hand from the rules above. Unit tests in `analysis/extract_test.go` cover the rules the fixture omits.
