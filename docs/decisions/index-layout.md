# Index layout

Status: **ratified in P4 (Format Major 3)**.

Requirements: TSURI-005, TSURI-006, TSURI-007, TSURI-008, TSURI-009.

## Decision

Tsuri uses one public content-defined layout (Format Major 3, 10 public object kinds across 6 collection roles), one private dictionary-coded record cache and one local single-writer pipeline (`tree.Build`).

1. **Top-level `head.json` and per-language `ProfileIndex`.** `head.json` (`~620 B`) names `format_major = 3`, the active `Manifest` (`~210 B`), per-profile `HeadProfile` descriptors and the compatible client entry. Querying one language loads only that language's `ProfileIndex` (`54.1 KiB` for 7,062 English pages, `23.4 KiB` for 2,938 Portuguese pages on `R10k`), eliminating cross-language metadata transfer.
2. **Co-located scoring columns and `PageLeaf` fragment directory (`RoleStats` and `RoleValues` retired).** Each `ProfileIndex` embeds flat `DocDeltas`, `URLRanks` (`0..Documents-1` canonical URL tie-break rank) and row-major `FieldWords` columns, while 32-byte `Fragment` SHA-256 descriptors live in `4 KiB` `PageLeaf`s (`RolePages`, `p50 = 3.0 KiB` gzip). Ranking and tie-breaking perform $O(1)$ in-memory lookups with zero `StatsLeaf`, `ValuesLeaf` or `PageLeaf` reads during `Query`; `Data` routes only the `PageLeaf`s holding displayed top-$K$ hits.
3. **Role-tuned chunk bounds and chunked-term score summaries.** `TermLeaf` targets `20 KiB` decoded (`p50 = 6.0 KiB` gzip) with `InlineLimit = 24 KiB` decoded and `TermsRootLimit = 64 KiB`, internal `Node`s target `16 KiB` (`p50 = 12.7 KiB` gzip), and overflow `PostingChunk`/`MemberChunk` collections target `64 KiB`. Chunked terms carry compact `(SummaryDocs, SummaryPrimary, SummaryVariant)` arrays so non-phrase, non-prefix queries score all matching documents without reading overflow `PostingChunk`s and fetch positions via `IDs`-routed `PostingChunk`s only for the returned top-$K$ page.
4. **Compact postings and single-page fragments.** `TermLeaf` hoists `Analyser` and `Profile`, encodes `Field` as `uint8`, front-codes sorted `Term.Key` strings, stores non-key surfaces per inline `Term` or per `PostingChunk` (`0` = `Term.Key`) and omits `Posting.WordCount`. `Fragment.Spans` encodes `[SpanGaps, SpanLens]` varint arrays. Measured on `R1k`/`R10k` scattered top-10 queries, 1-page fragments transfer `89.8 KiB` across `10.0` requests versus `176.8 KiB` (`+97%`) for 2-page bundles and `349.3 KiB` (`+289%`) for 4-page bundles while saving `< 2.6%` total disk; 1-page fragments are retained.
5. **Single writer with zero-copy parent-tree splicing.** Private state stores a dictionary-coded `records.bin` (`13.68 MiB` on `R10k`, `9.0%` of public bytes), `ids.bin`, `root.json` and a 3-state journal (`prepared → objects-written → head-replaced`), with zero private copy of public `Term` or `Fragment` payloads. Incremental updates splice clean `TermLeaf` descriptors directly from the parent `Terms` tree in `--index-dir` in $O(\text{dirty})$ reads. GC walks the last $N$ retained manifests (default 2).

## Consequences

- `tree.Edit`, `index/edit_*`, `publish/transitions.go`, `Intervals`/`Docs`/`Keys` private trees, `ValuesLeaf`, `StatsLeaf`, `terms.bin` and duplicate `.tsuri/objects` copies are removed.
- History independence is preserved: `tsuri check --deep` rebuilds every collection from scratch without clean-leaf reuse and verifies byte-for-byte digest identity.
- Readers reject unsupported format majors (`format_major != 3`) before decoding payloads.
