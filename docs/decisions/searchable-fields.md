# Searchable fields

Status: **ratified**. Requirements: TSURI-003, TSURI-005, TSURI-006, TSURI-009.

- **Field identity**: `body` (index `0`, weight `24`), `title` (index `1`, weight `48`) and each `--metadata` field (`meta:<name>`, indices `2..N`, weight `24`) keep independent token positions (`0..W-1`) and word counts in `ProfileIndex.FieldWords`.
- **Shared profile tree**: all fields of a language profile share one `Terms` B-tree keyed by `TermKey(retrievalKey, fieldIndex)` so exact and prefix lookups across fields execute in one parallel wave while keeping field positions disjoint (phrases never cross field boundaries).
- **Title precedence**: `data-tsuri-meta="title:..."` > explicit record title > `<title>` element > first `<h1>` > document URL (`meta:title` is reserved).
