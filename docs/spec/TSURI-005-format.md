# TSURI-005 object format

This document refines [SPEC.md §6](../SPEC.md) for the encoding of every stored Tsuri object: the manifest, tree nodes and leaves, posting and membership chunks, fragments and private state records. Tree shape and chunking are in [TSURI-006](TSURI-006-index.md). Private state and updates are in [TSURI-007](TSURI-007-incremental.md). The rationale is in the [index layout decision](../decisions/index-layout.md).

Package `format` implements the shared typed codec. Maintainer tooling generates fixed-array readers/writers from `format/types.go`; ordinary builds do not run the generator. See the [allocation-first codec decision](../decisions/typed-record-codec.md).

## Requirements

| ID | Requirement |
|---|---|
| TSURI-005.1 | The format is `tsuri-format-2`. A stored object is one gzip member containing one CBOR data item, the envelope `["tsuri", 2, minor, kind, payload]`. Minor is 0. |
| TSURI-005.2 | CBOR uses only unsigned integers, text strings, byte strings and definite-length arrays, in RFC 8949 §4.2.1 core deterministic encoding. Byte strings appear only where a record specifies a digest, and are exactly 32 bytes long. Records are arrays whose elements follow the order under [Records](#records). |
| TSURI-005.3 | A *descriptor* is `[kind u8, digest bytes32, stored_size u32, decoded_size u32]`. `digest` is the SHA-256 of the stored (gzip) bytes and `decoded_size` the CBOR length. The manifest is stored at `manifests/<hex>.cbor.gz` and every other public object at `objects/<hex>.cbor.gz`, where `<hex>` is the lower-case hex digest. Private kinds are never stored under a public root. |
| TSURI-005.4 | A reader decodes in this order and stops at the first failure: descriptor check; size limits; stored length; SHA-256; gunzip of exactly `decoded_size` bytes with CRC check and no trailing data; envelope; magic; major; kind equals descriptor kind; payload; canonical encoding; record validation; context validation (TSURI-006.12). |
| TSURI-005.5 | Limits: stored size at most 8 MiB and decoded size at most 16 MiB, except as TSURI-006.4 bounds tree chunks more tightly. Nesting depth at most 10; at most 2²⁰ elements per array. Decompression stops after `decoded_size` + 1 bytes. |
| TSURI-005.6 | A reader rejects every major other than 2 and every unknown kind before decoding the payload. Before decoding, it rejects every other CBOR major type and simple value, indefinite lengths, tags, maps, negative integers, floats, invalid UTF-8 and data after the item. |
| TSURI-005.7 | Every failure has one code under [Failure codes](#failure-codes). A failed decode returns no record. |
| TSURI-005.8 | Term leaves, posting chunks and the manifest name the analyser version; term leaves name the profile; posting chunks also name the field. A reader rejects a mismatch with its own analyser (`incompatible_analyser`). |
| TSURI-005.9 | Postings keep each occurrence's surface, weight, origin, kind, variant flag, document and position. Ranking counts distinct `(document, position)` occurrences. |
| TSURI-005.10 | `Encode` validates a record and writes the canonical envelope. Empty slices are empty arrays. Encoding a decoded record gives the same CBOR bytes. Gzip output is deterministic for one pinned toolchain: no timestamp, name or OS byte, fixed compression level. The digest covers the stored bytes actually written. Returned stored bytes are independently owned and their backing allocation equals their length. |
| TSURI-005.11 | Private kinds (64 and above) are only valid in a private store. A publication plan, export or public reader that meets a private kind fails with `descriptor`. |

Result URLs in value rows, fragments and private records are non-empty HTTP(S) URLs with a host and no credentials, or relative paths with no authority or scheme. Whitespace, control characters, backslashes and network-path references (`//host/path`) are rejected, on encode and decode. Anchor links replace an existing fragment and percent-encode the anchor identifier.

Field names, metadata keys and values, filter values and sort values are non-empty and contain no U+0000 (TSURI-009.16).

Gzip reader and writer reuse keeps at most one idle reader and one idle compressor. Reuse preserves failure precedence, CRC and single-member checks, detaches caller input and output, and never overwrites previously returned output. Failed or panicking operations do not return a codec to the idle cache. Each encode resets the compressor once to start a canonical member. Gzip decoding grows output only as bytes are produced, limits each allocation to the declared size, and reads at most one extra decompressed byte to detect an undersized descriptor. It returns an exact-size output buffer on success. Canonical posting and membership body parsing validates the entire CBOR value without copying its payload; decoded records remain independently owned.

## Kinds

| Kind | Name | Payload | Public |
|---:|---|---|---|
| 1 | Manifest | `[lineage, revision u64, analyser, ranking, [asset…], [profile…]]` | yes |
| 2 | Node | `[role u8, level u8, [entry…]]` | yes |
| 3 | TermLeaf | `[analyser, profile, [term…]]` | yes |
| 4 | PostingChunk | `[analyser, profile, field, key, [posting…]]` | yes |
| 5 | FilterLeaf | `[profile, [membership…]]` | yes |
| 6 | MemberChunk | `[profile, field, value, [doc_delta…]]` | yes |
| 7 | StatsLeaf | `[profile, [stat_row…]]` | yes |
| 8 | ValuesLeaf | `[profile, [value_row…]]` | yes |
| 9 | SortLeaf | `[profile, field, type u8, [sort_row…]]` | yes |
| 10 | Fragment | `[doc_id u32, url, title, text, [span…], [anchor…], [meta…], [filter…]]` | yes |
| 64 | DocLeaf | `[[doc_record…]]` | private |
| 65 | KeyLeaf | `[[key_row…]]` | private |
| 66 | IntervalLeaf | `[[interval_row…]]` | private |

## Records

Strings are UTF-8 text. Integers are unsigned and must fit the stated width (`overflow`). A *doc_delta* list starts with an absolute document ID; later values are positive differences whose running sum fits in 32 bits.

### Tree roles and nodes

`role` identifies the collection a tree stores and fixes its key type and leaf kind:

| Role | Key | Leaf kind | Entry aggregate |
|---:|---|---|---|
| 1 terms | text `retrieval_key U+0000 field` | 3 | none |
| 2 postings | `u32` document ID | 4 | none |
| 3 filters | text `field U+0000 value` | 5 | none |
| 4 members | `u32` document ID | 6 | none |
| 5 stats | `u32` document ID | 7 | `[docs, words]` per profile field, in manifest field order |
| 6 values | `u32` document ID | 8 | none |
| 7 sorts | `u32` document ID | 9 | none |
| 64 docs | `u32` document ID | 64 | none |
| 65 keys | text source key | 65 | none |
| 66 intervals | 32-byte digest | 66 | none |

A *node entry* is `[low, high, child descriptor, count u32, [aggregate u64…]]`:

- `low` and `high` are the first and last keys below the child, of the role's key type.
- `count` is the number of leaf rows below it.
- Entries are in ascending key order with non-overlapping ranges.
- At level 1 children are leaves of the role's kind; at level *n* > 1 they are nodes of the same role at level *n* − 1.
- A node has at least one entry. Non-empty nodes and embedded roots have levels 1–7; level 1 points to leaves. Level 0 is used only for an empty embedded root.

A *root* is `[role u8, level u8, [entry…]]`, the same shape as a node payload, embedded in its parent record rather than stored. An empty tree is the root `[role, 0, []]`.

### Terms and postings

- `term` is `[key, field, df u32, body]`. Key and field are non-empty and contain no U+0000; `(key, field)` pairs are unique and ascending by UTF-8 bytes; `df` is the number of distinct documents.
- `body` is either `[0, [posting…]]` (inline) or `[1, root]`, where `root` has role 2 and describes the term's posting chunks. The inline/chunked choice follows TSURI-006.5.
- `posting` is `[doc_delta u32, word_count u32, [surface…], [run…]]`, and `run` is `[weight u8, flags u8, surface u32, [position…]]`, where `surface` indexes this posting's dictionary. Dictionary strings are non-empty, unique and in ascending UTF-8 byte order; every entry is referenced by a run. The dictionary contains only this document's surfaces for this retrieval key, so changing another document cannot renumber its runs. A posting has at least one run and a run at least one position. Runs are ordered by weight, flags and surface, with no two equal. The first position is absolute and later ones are positive differences; every position is below `word_count`, the document's length in this field. Different runs may share a position, but no complete occurrence appears twice.
- `flags` bits 0–1 are the origin (0 body, 1 heading, 2 attribute), bits 2–3 the kind (0 word, 1 compound, 2 emoji) and bit 4 the variant flag. Other bits are zero.
- A PostingChunk holds the postings of one term for a contiguous document-ID range. Its key, profile, field and analyser equal the referencing term's, and its first `doc_delta` is absolute. Each posting's surface indices are checked against its own dictionary, without a parent dictionary or dictionary-size context.

### Filters

- `membership` is `[field, value, count u32, body]`, ordered by `field U+0000 value` and unique.
- `body` is `[0, [doc_delta…]]` or `[1, root]`, where `root` has role 4.
- A MemberChunk holds a contiguous run of one membership's document IDs.

### Document collections

| Row | Shape | Notes |
|---|---|---|
| `stat_row` | `[doc_delta, [[field_index u8, words u32]…]]` | Field indices are ascending and index the profile's field list. Body and title appear for every document; a metadata field appears only when the document has a value for it. |
| `value_row` | `[doc_delta, url, fragment descriptor]` | |
| `sort_row` | `[doc_delta, value]` | `type` 0 is a number in the canonical text of TSURI-009.17; 1 is a string. |

Rows are in ascending document-ID order, unique.

### Fragment

- `title` and `text` may be empty.
- `span` is `[start u32, end u32]`, a display token's UTF-8 byte range in `text` (end exclusive): non-empty, ascending, non-overlapping, within `text` and on character boundaries.
- `meta` is `[key, value]`, with unique ascending keys.
- `filter` is `[field, [value…]]`, with unique ascending fields and at least one value; values are unique and ascending.
- `anchor` is `[id, element, text, start u32, end u32]`, an element with an `id` covering display-token positions `start` to `end` (exclusive). IDs are non-empty and unique; `end` is at most the number of spans.

### Manifest

- `asset` is `[path, digest bytes32, size u32]` for each browser client file (TSURI-012.3).
- `profile` is `[name, documents u32, [field…], terms_root, stats_root, values_root, filters_root, [sort…], [page…]]`.
- `field` is `[name, documents u32, total_words u64]`. Field names are unique and follow this order: `body`, `title`, then `meta:<name>` ordered by metadata name. Body and title are always present.
- `page` is `[doc_id u32, digest bytes32, stored_size u32, decoded_size u32]`, ordered by unique ascending absolute document ID. It describes a kind-10 fragment. The page table and values rows must have identical IDs and fragment descriptors; its length equals profile documents.
- `sort` is `[field, type u8, root]`.
- Profiles are sorted by name.
- Roots are embedded (`[role, level, [entry…]]`). Their roles must match their position in the record.
- The manifest holds no build time, path or digest of itself.

### Private records

- `doc_record` is `[doc_id u32, source_key, fingerprint bytes32, profile, url, [field_keys…], [filter…], [doc_sort…], fragment descriptor]`.
- `field_keys` is `[field, [key…]]`, the sorted retrieval keys the document contributes to that field. It is what an update needs to remove the document's old postings.
- `doc_sort` is `[field, type u8, value]`, ordered by unique field name; its type and value follow `sort_row`.
- `key_row` is `[lookup_key, doc_id u32]`. Separate private keys-role roots map source keys and live URLs to document IDs (TSURI-007). The pointer identifies the root's purpose; both use this encoding and the same tree code.
- `interval_row` is `[digest bytes32, [[added u64, released u64]…]]`, where `released` is 0 while the object is current (TSURI-008.4).

## Failure codes

| Code | Meaning |
|---|---|
| `descriptor` | Unknown or private kind in a public context, invalid digest, or a record kind that does not match its descriptor |
| `size_limit` | A size exceeds a limit, the stored length differs, or decompression exceeds `decoded_size` |
| `digest_mismatch` | SHA-256 of the stored bytes differs |
| `truncated` | Gzip or CBOR ends early, CRC fails or decompression is short |
| `malformed` | Trailing data, a forbidden CBOR type, wrong magic, a byte string that is not a 32-byte digest, or a record shape mismatch |
| `unsupported_schema` | Head schema is not `tsuri-head-v1` |
| `unsupported_major` | Envelope or head major is not 2 |
| `kind_mismatch` | Envelope kind differs from the descriptor kind |
| `non_canonical` | Valid CBOR not in core deterministic encoding |
| `overflow` | An integer or running document ID exceeds its width |
| `invalid_span` | A span, anchor or position lies outside its text or token count, or splits a character |
| `duplicate` | Repeated key, surface, document ID, run, position, membership or anchor ID |
| `order` | Keys, IDs, runs, entries or ranges out of order |
| `invalid` | Any other record rule, including an empty leaf, node or chunk |
| `incompatible_analyser` | Analyser, profile or field differs from the reader's context |

## Acceptance

SC-025 uses goldens written by an independent Bun encoder, `tools/format-golden/gen.ts`, for all 13 kinds, plus hand-authored invalid byte sequences. Its shared root and focused driver reads all 95 reviewed cases in `testdata/fixtures/format/cases.json`, applies each case's context and requires every valid kind to be represented. Reviewed record objects may list a subset of fields; every listed field and array must match exactly. The independent CBOR digests remain the byte oracle.

The driver also checks explicit posting provenance, analyser/profile/field mismatches, encoder rejection, sequential failure recovery and concurrent caller ownership. Other-major, private-public and digest-width cases have separate assertions. All ten IDs in the acceptance table are required by the release catalogue; source bindings and focused runs do not constitute complete release acceptance.

| Assertion | Check |
|---|---|
| A-SC025-001 | Each valid golden decodes to the reviewed record |
| A-SC025-002 | Re-encoding a decoded golden gives identical CBOR bytes |
| A-SC025-003 | Postings keep surface, weight, origin, kind, variant, document and position |
| A-SC025-004 | An analyser, profile or field mismatch fails with `incompatible_analyser` |
| A-SC025-005 | Each defective golden fails with its reviewed code, following TSURI-005.4 precedence, and returns no record |
| A-SC025-006 | Encoding invalid UTF-8, or a value the reader would reject, fails |
| A-SC025-007 | Gzip reader and writer reuse keeps outputs independent and failure precedence intact, including under the race detector |
| A-SC025-008 | Any other envelope major fails with `unsupported_major` |
| A-SC025-009 | Private kinds fail with `descriptor` in a public context |
| A-SC025-010 | A digest byte string of any length other than 32 fails with `malformed` |
