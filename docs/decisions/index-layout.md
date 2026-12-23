# Index layout

Status: ratified (Format Major 3).

Requirements: TSURI-005, TSURI-006, TSURI-007, TSURI-008, TSURI-009.

## Decision

Tsuri uses one public content-defined layout (Format Major 3, 10 public object kinds across 6 collection roles), one private dictionary-coded record cache and one local single-writer pipeline (`tree.BuildStream` / `tree.BuildSplicedStream`).

1. Top-level `head.json` and per-language `ProfileIndex`: `head.json` (`~620 B`) names `format_major = 3`, the active `Manifest` (`~210 B`), per-profile `HeadProfile` descriptors and the compatible client entry. Querying one language loads only that language's `ProfileIndex` (`54.1 KiB` for 7,062 English pages, `23.4 KiB` for 2,938 Portuguese pages on `R10k`), avoiding cross-language metadata transfer.
2. Co-located scoring columns and `PageLeaf` fragment directory: each `ProfileIndex` embeds flat `DocDeltas`, `URLRanks` (`0..Documents-1` canonical URL tie-break rank) and row-major `FieldWords` columns. Full 32-byte `Fragment` SHA-256 descriptors live in `4 KiB` `PageLeaf`s (`RolePages`, `p50 = 3.0 KiB` gzip). Ranking and tie-breaking use $O(1)$ in-memory lookups with zero `PageLeaf` reads during `Query`; `Data` routes only the `PageLeaf`s holding displayed top-$K$ hits.
3. Role-tuned chunk bounds and chunked-term score summaries: `TermLeaf` targets `20 KiB` decoded (`p50 = 6.0 KiB` gzip) with `InlineLimit = 24 KiB` decoded and `TermsRootLimit = 64 KiB`, internal `Node`s target `16 KiB` (`p50 = 12.7 KiB` gzip), and overflow `PostingChunk` / `MemberChunk` collections target `64 KiB`. Chunked terms carry `(SummaryDocs, SummaryPrimary, SummaryVariant)` arrays so non-phrase, non-prefix paged queries score all matching documents from `TermLeaf` alone and fetch positions via `IDs`-routed `PostingChunk`s only for the returned top-$K$ page.
4. Compact postings and single-page fragments: `TermLeaf` hoists `Analyser` and `Profile`, encodes `Field` as `uint8`, front-codes sorted `Term.Key` strings on UTF-8 rune boundaries, stores non-key surfaces per inline `Term` or per `PostingChunk` (`0` = `Term.Key`) and omits per-posting word counts. `Fragment.Spans` encodes `[SpanGaps, SpanLens]` varint arrays. On `R1k` and `R10k` scattered top-10 queries, 1-page fragments transfer `89.8 KiB` across `10` requests compared with `176.8 KiB` (`+97%`) for 2-page bundles and `349.3 KiB` (`+289%`) for 4-page bundles while saving `< 2.6%` total disk; 1-page fragments are kept.
5. Single writer with parent-tree leaf splicing: private state stores deflate-compressed `records.bin` (`13.68 MiB` on `R10k`, `9.0%` of public bytes), `ids.bin`, `root.json` and a 3-state journal (`prepared` → `objects-written` → `head-replaced`), with zero private copy of public `Term` or `Fragment` payloads. Incremental updates splice clean `TermLeaf` descriptors directly from the parent `Terms` tree in `--index-dir` in $O(\text{dirty})$ reads. `GC` walks the newest $N$ retained manifests (default 2).

## Consequences

- `tsuri check --deep` rebuilds every collection from scratch without clean-leaf reuse and verifies byte-for-byte digest identity.
- Readers reject unsupported format majors (`format_major != 3`) before decoding payloads.
