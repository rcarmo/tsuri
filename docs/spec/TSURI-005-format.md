# TSURI-005 public object format

This document refines [SPEC.md §6](../SPEC.md) for the encoding of public index objects: postings leaves, directories, document values and fragments. Manifests, `head.json`, object partitioning, the writer and the browser client are specified separately.

Package `format` implements the codec. `go test ./format` and SC-025 run the goldens in `testdata/fixtures/format`.

## Requirements

| ID | Requirement | Basis |
|---|---|---|
| TSURI-005.1 | The format is `tsuri-format-v1`. A stored object is one gzip member containing one CBOR data item: the envelope `["tsuri", major, minor, kind, payload]`, with major 1 and minor 0. | Tsuri |
| TSURI-005.2 | All CBOR uses only unsigned integers, text strings and definite-length arrays, encoded as in RFC 8949 §4.2.1 (core deterministic encoding): integers and lengths use the shortest form. Records are arrays whose elements follow the order given under [Records](#records). | Tsuri |
| TSURI-005.3 | An object is named by a descriptor `{kind, digest, stored_size, decoded_size}`. `digest` is the lower-case hex SHA-256 of the stored (compressed) bytes; `decoded_size` is the byte length of the CBOR envelope. Postings, directories and document values are stored at `objects/<digest>.cbor.gz`, fragments at `fragments/<digest>.cbor.gz`. | Tsuri |
| TSURI-005.4 | A reader decodes an object in this order and stops at the first failure: descriptor check; size limits; stored length equals `stored_size`; SHA-256 equals `digest`; gunzip of exactly `decoded_size` bytes, with gzip checksum verification and no bytes after the member; envelope decoding; magic; major; kind equals the descriptor kind; payload decoding; canonical encoding check of envelope and payload; record validation. A typed reader may check shortest integer and length forms directly without re-encoding; it must preserve this failure order. | Tsuri |
| TSURI-005.5 | Limits: stored size at most 8 MiB, decoded size at most 16 MiB, nesting depth at most 10, at most 2²⁰ elements per array. Decompression stops after `decoded_size` + 1 bytes. | Tsuri |
| TSURI-005.6 | A reader rejects a major other than 1. Minor revisions may add object kinds; a reader rejects a kind it does not know. Before decoding, the reader walks the CBOR and rejects every other major type and simple value, including null, undefined, booleans, tags, maps, negative integers, floating-point values and byte strings, as well as indefinite lengths and data after the item. Invalid UTF-8 is rejected. | Tsuri |
| TSURI-005.7 | Every failure has one of the codes under [Failure codes](#failure-codes). `DecodeRecord` returns no record with any failure, so a partly decoded object is never used. | Tsuri |
| TSURI-005.8 | A postings leaf names the analyser version and language profile that produced it, such as `tsuri-analysis-v1` and `pt`. `RequireAnalyser` fails with `incompatible_analyser` unless both equal the reader's. A reader does not apply its own analysis to postings from another version or profile. | Tsuri |
| TSURI-005.9 | Postings keep each occurrence's surface spelling, weight, origin, kind, variant flag, document and position. Occurrences of one key that differ in surface, weight or flags may share a position, as the compound parts `runs` and `running` of `runsRunning` share key `run` at position 0. A key and its variant key may also list the same position. Ranking counts distinct `(document, position)` occurrences, not keys or occurrences. `index.Postings` keeps every analysed occurrence and merges only those equal in key, document, position, weight, flags and surface. | Tsuri |
| TSURI-005.10 | `Encode` validates a record and writes the canonical envelope. An empty or nil Go slice is written as an empty array, never null. Encoding enforces the reader's structural limits and valid UTF-8; a successful write must be readable. Encoding a decoded record gives the same CBOR bytes. Gzip bytes are not specified; the digest covers whatever stored bytes a writer produces. | Tsuri |

Result URLs in document values and fragments must be nonempty HTTP(S) URLs with a host and no credentials, or relative paths with no authority or scheme. Whitespace, control characters, backslashes and network-path references (`//host/path`) are rejected. The same validation applies during encoding and decoding, before links reach a renderer. Anchor links replace an existing fragment and percent-encode the new anchor identifier. Preview rendering independently restricts resolved links to HTTP(S).

Gzip reader reuse may retain one idle reader's work buffers. Concurrent decoders own separate readers; this is an idle-cache limit, not a process-memory bound. Reuse must preserve failure precedence, CRC and single-member checks, detach caller input and header metadata, and never overwrite previously returned output. Failed or panicking decodes do not return readers to the idle cache. SC-025 includes reuse/error-recovery allocation and race regressions (A-SC025-007). The 1,408-byte public synthetic fixture must allocate at most four objects per warmed decode, including under race instrumentation; use one bounded output allocation rather than geometrically growing buffers. Output remains independent and CRC, decoded-length and single-member error precedence is unchanged.

Gzip writer reuse retains at most one idle compressor. A forwarding destination detaches caller output on success, failure or panic without resetting compression state a second time. Each new encode resets once to begin a canonical gzip member. Same-toolchain bytes, owned outputs, concurrent safety and failure recovery remain unchanged; an idle compressor must hold no caller destination. A-SC025-009 checks detached writer state.

## Records

Each record is a CBOR array. Strings are UTF-8 text; integers are unsigned and fit in the stated width, otherwise decoding fails with `overflow`.

| Kind | Code | Payload |
|---|---|---|
| Postings leaf | 1 | `[analyser, profile, [term…]]` |
| Directory | 2 | `[[entry…]]` |
| Document values | 3 | `[[document…]]` |
| Fragment | 4 | `[doc_id, url, title, text, [span…], [anchor…], [meta…], [filter…]]` |
| Filter leaf | 5 | `[[membership…]]` |

Postings:

- A leaf has at least one term. `term` is `[key, [surface…], [posting…]]`, with at least one surface and one posting. Keys are non-empty, unique and in ascending byte order. Surfaces are non-empty and unique within the term.
- `posting` is `[doc_delta u32, word_count u32, [run…]]`. The first `doc_delta` is the document ID; later ones are the positive difference from the previous ID, and the sum fits in 32 bits.
- `run` is `[weight u8, flags u8, surface u32, [position…]]`. `surface` indexes the term's surfaces. A posting has at least one run and a run at least one position. Runs are ordered by weight, flags and surface, with no two equal. The first position is absolute, later ones are positive differences. Every position is below `word_count`. Different runs may contain the same position; because runs differ and positions within a run increase, no complete occurrence can appear twice.
- `flags` bits 0–1 are the origin (0 body, 1 heading, 2 attribute), bits 2–3 the kind (0 word, 1 compound, 2 emoji) and bit 4 the variant flag. Other bits are zero.

A filter leaf has at least one membership. `membership` is `[field, value, [doc_delta…]]`, with at least one document; the first delta is a document ID, later ones positive differences whose sum fits in 32 bits. Memberships are unique and in ascending order of their filter keys.

Field names, metadata keys and values, filter values and sort values are non-empty and contain no U+0000 (TSURI-009.16).

A directory has at least one entry. Directory `entry` is `[low, high, kind, digest, stored_size u32, decoded_size u32]`. It covers the inclusive range from `low` to `high`; ranges are ascending and do not overlap. `kind` is 1, 2, 3 or 5. Postings ranges use keys; filter ranges use filter keys `field U+0000 value`; document-value ranges use document IDs written as ten decimal digits.

Document values hold at least one document. `document` is `[doc_id u32, language, url, word_count u32, fragment_digest, fragment_stored_size u32, fragment_decoded_size u32, [sort…]]`, in ascending, unique `doc_id` order. `sort` is `[field, type u8, value]` with type 0 for a number, written as canonical number text (TSURI-009.17), or 1 for a string; fields are unique and in ascending byte order.

Fragment:

- `title` and `text` may be empty, and `spans` and `anchors` may be empty arrays.
- `span` is `[start u32, end u32]`, a display token's UTF-8 byte range in `text` with `end` exclusive. Spans are non-empty, in order, do not overlap, lie within `text` and start and end on character boundaries.
- `meta` is `[key, value]`, with unique keys in ascending byte order. `filter` is `[field, [value…]]`, with unique fields in ascending byte order and at least one value; values are unique and in ascending byte order.
- `anchor` is `[id, element, text, start u32, end u32]`, an element with an `id` covering display-token positions from `start` to `end` (exclusive). IDs are non-empty and unique; `end` is at most the number of spans.

## Exact-key postings wrapper

**TSURI-005.22:** kind 9 is an isolated `PostingsRoot` codec, not yet enabled for published lexical trees. Its payload is `[analyser, profile, key, df, blocks]`, where `blocks` is `[kind, digest, stored_size, decoded_size]` and describes a directory. Identity strings are nonempty; DF is a positive u32 distinct-document count. Counts must be accumulated and checked before narrowing; live profile and logical-term counts cannot exceed `MaxUint32`, independently of sparse IDs through `MaxUint32`. Complete closure verification must establish exact DF, disjoint block document ranges and profile ownership before publication or query acceptance. Unsupported manifest schemas are rejected rather than routed to legacy readers.

**A-SC025-008:** compare a codec round-trip with the hand-reviewed canonical envelope bytes in `docs/decisions/hot-term-layout.md`; exercise DF boundaries, field/descriptor/canonical failure precedence and analyser mismatch. Defective input returns no decoded record. These isolated codec tests do not verify tree or publication integration.

## Failure codes

| Code | Meaning |
|---|---|
| `descriptor` | Unknown kind, invalid digest syntax or a record type that does not match the descriptor |
| `size_limit` | A size exceeds a limit, the stored length differs from the descriptor, or decompression gives more than `decoded_size` bytes |
| `digest_mismatch` | SHA-256 of the stored bytes differs from the descriptor |
| `truncated` | Gzip or CBOR data ends early, a gzip checksum fails, or decompression gives fewer than `decoded_size` bytes |
| `malformed` | Bytes after the gzip member or the CBOR item, a CBOR type other than unsigned integer, text or definite array, wrong magic, or CBOR that does not match the record layout |
| `unsupported_major` | Envelope major is not 1 |
| `kind_mismatch` | Envelope kind differs from the descriptor kind |
| `non_canonical` | CBOR is valid but not in core deterministic encoding |
| `overflow` | An integer does not fit its field, or document IDs overflow 32 bits |
| `invalid_span` | A span, anchor or position lies outside its text or token count, or splits a character |
| `duplicate` | A repeated key, surface, document ID, run, position within a run or anchor ID |
| `order` | Keys, document IDs, runs or directory ranges are out of order |
| `invalid` | Any other record rule is broken, including an empty leaf, directory or document-values record |
| `incompatible_analyser` | Postings from a different analyser version or profile |

## Pagefind differences

Pagefind's index files are gzip-compressed CBOR. Tsuri adds a versioned envelope, a SHA-256 of the stored bytes, a declared decoded size, a canonical-encoding check on read and typed validation of each record. Pagefind word postings list pages and locations; Tsuri postings also keep each occurrence's surface, origin, kind and variant flag.

## Query-only column record (codec implemented; routing integration proposed)

Kind 10 (`QueryStats`) is a canonical CBOR array `[profile, document_deltas, word_counts]`. It uses the column ID rules of kinds 6–8: the first ID is absolute, subsequent deltas are positive, IDs and counts fit uint32, and aligned arrays are nonempty. It contains no URLs, fragment descriptors or display fields. The typed decoder fills numeric slices directly. Empty profiles, repeated/overflowing IDs, misaligned arrays and malformed/noncanonical values fail without a partial record. Kinds 6 and 7 retain their existing layouts; this is not a reinterpretation of old data. `tsuri-manifest-v4` declares a required `query_stats` directory root per profile in addition to the unchanged lazy `query_values` and `fragment_refs` roots. V1–v3 reject `query_stats` roots. V4 permits the same hot postings as v3. Filter-only matching reads IDs and lengths from `query_stats`; lazy data validates URLs and lengths through `query_values`. New state persists QueryStats leaves; an unchanged older state migrates once, then becomes a no-op. Complete reachability includes the new roots in validation, publication, export and retained-generation GC. Codec, v4 emission, one-time migration, filter-only routing, private reconstruction, public verification and publication reachability are implemented. Native/race suites and SC-030's stats-only loading assertion pass. The full release gate and benchmark budgets remain separate.

## Acceptance

SC-025 (`specs/features/format.feature`) decodes the goldens. `tools/format-golden/gen.ts` writes them with its own CBOR encoder and Bun's gzip, without Tsuri's Go code. Five cases are hand-authored byte sequences: a valid fragment with empty title, text, spans and anchors; nulls in place of document values, fragment anchors and term surfaces; and an empty document-values record.

```sh
bun tools/format-golden/gen.ts testdata/fixtures/format
```

| Assertion | Check |
|---|---|
| A-SC025-001 | Each valid golden decodes to its reviewed record. |
| A-SC025-002 | Re-encoding a decoded golden gives its reviewed CBOR bytes, and the result decodes again. |
| A-SC025-003 | Postings occurrences keep surface, weight, origin, kind, variant flag and position; distinct occurrences are counted once across keys. Analysing `runsRunning` as English, converting it with `index.Postings` and encoding it keeps both compound occurrences of `run` at position 0, which count as one distinct occurrence. |
| A-SC025-004 | Postings from another analyser version are rejected with `incompatible_analyser`. |
| A-SC025-005 | Each defective golden fails with its code and returns no record. |
| A-SC025-006 | Encoding rejects invalid UTF-8 in free-text fields with `malformed`, before emitting an object. |

The postings golden uses `tsuri-analysis-v1` keys from the Portuguese analysis fixture to exercise provenance. It does not accept that analysis as a relevance policy.

SC-005 also requires that a query fails with a typed error and no partial results when a required object is defective. That depends on manifests and the query engine, and remains open.
