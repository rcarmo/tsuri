# Hot-term layout repair

Status: proposed integration. The shared partitioner is the first isolated component; publishing/querying wrappers is not implemented.

## Contract

`LeafBytes` remains a soft target. For this new partitioner it measures the complete `PostingsLeaf` canonical payload (`format.PayloadSize(leaf)`), excluding the envelope and gzip bytes; existing cold packing remains unchanged. This is explicit because old packing sums individual term payloads. A complete single-document posting may exceed it, but never the format's stored, decoded or structural hard limits. This preserves existing one-byte test configurations. An unencodable singleton fails with its profile, key and document ID before a candidate head is changed.

A future schema-gated exact-key wrapper will reference a document-ID directory. Inner leaves use the existing `PostingsLeaf` encoding with exactly one key and disjoint ascending document IDs. Each block starts its document delta at the absolute first ID. Local surface dictionaries retain original relative surface order and remap run indices, preserving canonical run order and all occurrence semantics.

Partition by `ID / DocsPerLeaf` using sparse occupied buckets. If a bucket exceeds the target or hard encoding limits, bisect its numeric interval deterministically until leaves fit or contain one document. Do not split by occupied ordinal or shift every later bucket on insertion. Sparse uint32 IDs, including the maximum, require uint64 interval arithmetic, never max-ID arrays. Final `format.Encode` is authoritative for hard bounds.

**TSURI-006.20 / A-SC026-017:** the shared partitioner must preserve every complete document exactly once, exact occurrence data and block-local delta/surface validity; produce deterministic bytes; preserve unrelated bucket bytes across edits; leave input ownership unchanged; reject invalid options/records without partial output. Returning all encoded blocks is build-time materialisation, not bounded build-process memory or bounded incremental CPU.

The partitioner is invoked only after selecting a hot logical term. Cold leaves retain their current packing. Wrapper DF equals the total distinct document count, but readers must traverse every block for exact matching and scoring, then apply Tsuri's existing filters/sorts/facets and lazy display loading. The schema, wrapper codec, staged traversal, state layout fingerprint, complete publication validation and retained-generation GC still need integration and their own tests. Use one current manifest schema and reject unsupported generations explicitly; do not retain a legacy reader fallback. Retaining immutable historical objects for publication safety does not require a dual-format reader and does not authorise deleting them. No wire-kind numbers are allocated by the partitioner.

## Verification

Reviewed fixtures cover sparse IDs, local surface/run remapping, first-delta rebasing, deterministic numeric bisection, bucket reuse, oversized soft-target singletons, invalid input/options and caller mutation. Native/race and repeated allocation measurements precede any production integration. Source audits precede execution twice.

The partitioner passed its focused native and race tests after two implementation audits. The whole-term baseline failed `TestPartitionPostingsSparseLocalRecords` because block 0 crossed logical buckets. Three 1,024-document measurements each allocated 122,624 bytes in 2,104 allocations per operation. Profiles include fixture setup; benchmark operation timing excludes it. Artifacts are under `.artifacts/hot-term/`. These results do not establish publication correctness, bounded total query memory or browser performance.

## Exact-key wrapper codec

The next isolated component allocates `KindPostingsRoot = 9` with payload `[analyser, profile, key, df, blocks]`. `blocks` is exactly `[kind, digest, stored_size, decoded_size]` and must describe a directory. Identity fields are nonempty UTF-8 strings, matching ordinary postings rules. DF is a positive u32 count; closure validation must check its equality to the distinct documents in all blocks, profile ownership and live-count bounds. A profile and a logical term are limited to 4,294,967,295 documents; sparse ID `4294967295` remains valid. Builders must accumulate counts in u64 and check before narrowing during integration.

**TSURI-005.22 / A-SC025-008:** the codec must round-trip the reviewed exact array layout, accept DF 1 and `MaxUint32`, reject zero DF and malformed or overflowing fields, preserve descriptor/canonical/semantic failure precedence and return no record on failure. An analyser/profile mismatch reports `incompatible_analyser`. The nested descriptor has an explicit array type; embedding the JSON descriptor as a CBOR map is forbidden.

The independent payload oracle is `85616162656e6372756e0284027840`, then 64 ASCII `0` bytes, then `186418c8`; it represents `["a", "en", "run", 2, [2, 64 zeroes, 100, 200]]`. The envelope prefix is `85657473757269010009`. Compare decoded envelope bytes, not cross-codec gzip output.

The codec baseline failed all three zero-DF boundaries (`Validate`, `Encode`, `Decode`). After adding the semantic rule, focused codec tests and the full native format suite pass. The complete format race suite also passes after the separately reviewed bounded gzip-output repair. Executable A-SC025-008 and A-SC026-017 bindings pass within SC-025/SC-026 (2 scenarios / 21 steps). Codec decode measures about 400 bytes / 9 allocations after the loading repair; encoding remains 496 bytes / 7 allocations. Exact source hashes, profiles and commands are recorded under `.artifacts/hot-term/`. Local review is not independent certification.

This codec does not admit wrappers into lexical directories or enable their publication. Nested-directory roles, full DF validation, matching, state identity, export and retained-root GC remain integration work.

The design derives chunked postings and lazy loading from Pagefind's approach, not its wire format, ordinal identity model or rebuild policy. It does not claim sublinear common-term queries: complete result identity and exact DF still require all matching documents.
