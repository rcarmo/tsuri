# Index layout

Status: **agreed architecture; Major 3 byte ceilings ratified in P4**.

Requirements: TSURI-005, TSURI-006, TSURI-007, TSURI-008, TSURI-009.

## Decision

Tsuri uses one public content-defined layout (Format Major 3), one private record cache and one local single-writer pipeline (`tree.Build`).

1. **Top-level `head.json` and per-language `ProfileIndex`.** `head.json` names the format major, compatible client entry and a compact top-level manifest mapping each active language code (`en`, `pt`) to its content-addressed `ProfileIndex` object. Querying one language loads only that language's `ProfileIndex`, keeping cold bootstrap to 2 requests (`head.json` + `ProfileIndex`, prefetched in parallel with `core.wasm`).
2. **Co-located document columns (`RoleStats` and `RoleValues` retired).** Each `ProfileIndex` embeds sorted `docID`s, fragment digests and sizes, dense `uint16`/varint per-field word-count columns and a canonical-URL tie-break rank. Ranking and tie-breaking perform $O(1)$ in-memory lookups with zero `StatsLeaf`, `ValuesLeaf` or fragment fetches before top-$K$ selection.
3. **Level-1 unified terms directory and role-tuned chunk bounds.** Each `ProfileIndex` embeds the complete level-1 routing table of its unified `(key, field)` terms tree using single boundary keys per contiguous leaf, avoiding the `Level = 2` overflow observed at `R5k` when storing both `Low` and `High` keys. `TermLeaf` targets 16–24 KiB decoded with a bounded `InlineLimit` (16–32 KiB decoded), while overflow `PostingChunk` and `MemberChunk` trees target 64 KiB (16 KiB min, 256 KiB max). Rare and medium terms resolve in 1 small `TermLeaf` fetch; Zipfian stopwords spill into 64 KiB `PostingChunk`s instead of inflating neighbouring terms' leaves.
4. **Compact postings and fragments.** `TermLeaf` hoists `Analyser` and `Profile`, encodes `Field` as `uint8`, front-codes sorted `Term.Key` strings, hoists `Surfaces` to `Term.Surfaces` (`0` = `Term.Key`) and omits `Posting.WordCount` (read from `ProfileIndex` instead, preventing 1-word edits from dirtying every unchanged term leaf of that page). `Fragment.Spans` encodes `(gapDelta, tokenLength)` varints instead of absolute `uint32` offset pairs.
5. **Single writer with clean-leaf reuse.** Private state stores a compact record cache (`sourceKey → docID, canonical URL, profile, search fingerprint, fragment descriptor, pre-sorted per-field contributions`), a binary ID registry outside `root.json`, `root.json` and a 3-state journal (`prepared → objects-written → head-replaced`). Public objects live once in `--index-dir`. Every update streams cached contributions through `tree.Build`, reusing parent `Entry` descriptors for clean leaves overlapping zero `dirtyKeys`. GC retains objects reachable from the last $N$ generations (default 2).

## Consequences

- `tree.Edit`, `index/edit_*`, `publish/transitions.go`, `Intervals` trees, `ValuesLeaf`, `StatsLeaf` and duplicate `.tsuri/objects` copies are removed.
- History independence is preserved: `tsuri check --deep` runs an uncached full rebuild and verifies byte-for-byte digest identity.
- Readers reject unsupported format majors before decoding payloads.
