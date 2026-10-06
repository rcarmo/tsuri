# Searchable fields

Status: proposed public integration. The current public postings contain body-token positions only. This decision defines the next layout repair; isolated text analysis does not enable title or metadata retrieval.

## Field identity and analysis

A field owns its text, token positions, byte spans and display-token length. Body, resolved title and each explicitly selected metadata field are distinct identities. Plain-word clauses may match across fields in one document. Every phrase must fit inside one field; a body position cannot join a title or metadata position. Field identity must survive hot partitioning, matching, ranking, result references and lazy data loading.

Do not concatenate fields with position gaps or encode field identity in retrieval keys. Both hide the invariant from validation and leave phrases and length normalisation ambiguous. Use explicit field identity in the next current public record version, with checked field-local lengths. Sparse document IDs and block-local dictionaries retain their existing meanings.

The first isolated component is `analysis.AnalyseText(text, language, weight) (Extraction, Analysis, error)`. It analyses plain text without HTML interpretation. It returns canonical display text, field-local byte spans, positions and terms under the existing language profile. Unicode white space collapses to a space; the extraction profile's invisible-character removal applies. Punctuation-only runs remain display text without a token. NFC, stemming, compound and emoji rules are shared with body analysis. Weight is supplied explicitly as an unsigned byte. Tokens retain the body origin until a caller assigns their explicit field identity; this component does not choose a title boost or select fields. It uses `tsuri-text-v1` as its extraction profile, distinct from HTML extraction.

`A-SC029-001` uses handwritten text, spans, positions and terms for two independent fields to establish that each starts at position zero. `A-SC029-002` checks Portuguese, emoji, punctuation-only text, empty text and malformed UTF-8. Invalid UTF-8 fails with no partial extraction or analysis. Returned field records must remain independent of subsequent calls and caller slice mutation.

## Isolated field-postings contract

`index.PostingsByField([]FieldDocument) ([]FieldPostings, error)` groups explicit field analyses without public encoding. Each document has a stable uint32 ID and distinct named fields; names are `body`, `title` or `meta:<nonempty name>`. All field analyses share an analyser version and profile. Duplicate documents/fields, invalid identities, empty keys/surfaces or out-of-range positions fail with no output. Sparse IDs through `MaxUint32` allocate only occupied rows.

Each returned field holds independently sorted ordinary term postings and a sorted `(document ID, field-local word count)` table, including empty fields. Postings run positions and word counts belong to that field. Different fields with the same key and position are never merged. Field records are ordered by field name; document order does not change output. Existing run/surface/variant and complete-occurrence rules apply through the shared postings builder. Caller input and output own their slices independently.

`A-SC029-003` checks separate body/title/meta positions, local lengths, sparse IDs, deterministic order and no caller aliases. `A-SC029-004` rejects duplicate identities, incompatible analyser/profile and malformed field occurrences. This component does not publish records, choose boosts, match phrases or establish field-aware reader support.

## Integration decisions still required

- Resolve title precedence consistently between library builds and the CLI. The CLI currently uses explicit title, metadata title, HTML title, h1, then URL; the library receives its title from the caller.
- Select metadata for search explicitly. Existing metadata, filters and sorts must not become searchable merely because they are stored.
- Specify title and metadata boost defaults and field-local length normalisation with independent ranking vectors. Preserve exact DF/counts and surface preferences.
- Specify lazy title/metadata excerpts and result positions without treating non-body positions as fragment body spans.
- Change the current public/private identity once for field-aware postings, lengths and fragments. Rebuild the necessary objects before publication; retain historical immutable objects and matching clients for safety.

Before public emission, tests must cover title-only and metadata-only retrieval, fields sharing a key and position, cross-field phrase rejection, termless body documents, hot-field blocks, incremental field edits/deletions, exact inventory, export, retained-generation GC and browser parity. Re-measure the 10k workload after integration. The existing proposed profile and budget status do not change.
