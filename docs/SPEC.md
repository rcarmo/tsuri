# Tsuri specification

Tsuri (釣り, “fishing”) is a Go static-search project under development. Its library and CLI will generate segmented indexes for a browser client served from static or blob hosting. Sashimi, an internal project powering taoofmac.com, is an intended consumer. Tsuri builds, tests and releases independently.

**Status:** Indexing, incremental publication, CLI and browser implementations exist with executable acceptance suites. The [Pagefind architecture audit](decisions/pagefind-architecture-audit.md) identifies unmet requirements and repairs in progress. Passing earlier scenarios does not establish completion of those requirements.

Detailed requirements, profiles and wire-format contracts belong in [docs/spec/](spec/) and remain traceable to this specification.

## 1. Decisions and requirements

| Area | Decision |
|---|---|
| Repository | Separate, publicly publishable `tsuri` repository on Gitea and independently versioned Go module. The module path is `gitea.local/rcarmo/tsuri`. Repository content and CI must remain forge-neutral even when hosted and run on Gitea. |
| Workflow | Spec → Gherkin → executable tests → recorded evidence. No completed requirement without traceable, passing tests. |
| Integration | Public Go library, supported standalone CLI and documented JS client. External consumers use tagged releases through their own adapters. |
| Index generation | `CGO_ENABLED=0`; no Rust library, Pagefind executable, Node process or native FFI during ordinary indexing. |
| Input | Generic structured records, HTML and explicit upserts/removals. Standalone site-directory ingestion is supported; consumers may pass records directly without a temporary-site crawl. |
| Browser | A small JavaScript/TypeScript loader and UI adapter, with a Go query core compiled to browser WASM as the preferred implementation. Benchmark before committing to that runtime for release. |
| Hosting | Static files only. No search API, server-side query service, bucket listing or build credentials in the browser. |
| Segmented loading | Load routing metadata, then only query-relevant postings/filter segments, needed document values and requested result fragments. |
| Incremental updates | Reanalyse changed documents and copy-on-write the affected segments; reuse the remaining immutable objects. |
| Deletion | **Deleted/empty segments are not published. No public tombstone or deletion-delta segments.** The new manifest references only the current live index. |
| Publication | Produce a provider-neutral upload plan and complete static output; a hosting adapter maps it to its publisher. Upload dependencies first and switch the search head last. |
| Reference | Pagefind v1.5.2 source informs algorithms. Tsuri owns its index format and browser client; documented improvements are allowed, and feature loss requires explicit review. Pagefind interoperability and reference builds are out of scope. |

Deliver Tsuri independently first, including linguistic processing, browser search and repeatable incremental builds; validate the external profile separately. Maintain one Tsuri format and client. A fresh checkout must pass its core tests and run its example site without external applications, production credentials or private content.

The required features are search ranking, prefixes, quoted phrases, metadata/title matches, filters, sorts, lazy excerpts and anchors. Exact spelling and case/diacritic behaviour must be specified by fixtures. Typo-tolerant fuzzy search, embeddings and semantic search are outside this port.

## 2. Source-informed design

Tsuri uses stable document identities, persisted partitions and a complete live manifest. Pagefind v1.5.2 source informs algorithm design. Compare independently reviewed fixtures for extraction, analysis and search behaviour; deliberate differences are specified in Tsuri's own profiles.

### Architectural boundary

```text
Standalone HTML / JSONL       External consumer records
              └──────────────┬───────────────┘
                 explicit upserts/removals
                            ↓
                  Tsuri Go indexing library
       extract → analyse → reconcile → encode changed segments
                            ↓
             staged assets + complete live manifest
                            ↓
         hosting adapter: verify dependencies → switch head
                            ↓
                     static hosting / CDN
                            ↓
           TS loader + worker ↔ query core → UI
```

Share the analyser, codec model, query expansion and ranking code between native Go and Go/WASM. Browser fetching, worker management and DOM rendering remain JavaScript responsibilities. The private build-state store and HTML parser stay out of the browser build.

## 3. Consumer and private state contracts

### Generic consumer contract

An external consumer integrates through a public tagged release. Its adapter supplies caller-owned stable source keys, canonical published URLs, effective language, published body/title, searchable metadata, typed filters/sorts and anchors. It explicitly submits upserts and removals; Tsuri does not derive identity, URL or publication eligibility from a filesystem path. The adapter defines and tests eligibility (including excluded, draft, empty and no-index records) and extraction policy, and maps each eligible record to searchable content, not site chrome or diagnostics. It translates provider-neutral staged descriptors without exposing private source material. Public fixtures test this contract; the external integration profile is `TSURI-011` (§9).

A search fingerprint covers transformed searchable body, title, URL, effective language, metadata, filters, sorts, anchors and the analysis/schema version. Affected records with identical fingerprints produce no search delta. Changes to dependencies, extraction, eligibility, title or anchor generation invalidate affected records even when the source file did not change; presentation-only changes need not. Resolve the union of before/after affected source keys and explicit removals against the candidate snapshot: becoming ineligible removes a record; becoming eligible inserts one. Sparse input, partial checkout or failed enumeration never implies deletion. Directory reconciliation may infer removal only from a declared complete, successfully enumerated snapshot.

The adapter submits changes relative to the last **successfully published** revision, not merely the latest source diff, and shares publication receipts with Tsuri. After a failed publication, include previously uncommitted edits in the next candidate. The hosting adapter verifies dependencies, conditionally switches the head last and promotes the matching private candidate only after verification (§8). A separate external profile tests these obligations without making a private application a release dependency.

### Private state

Tsuri owns its versioned state schema and migrations. Ship a Cgo-free local state implementation (proposed: SQLite through `modernc.org/sqlite`) for standalone use; isolate it from the analyser/query/WASM packages behind a narrow transactional interface. Default to a dedicated private `tsuri.db`. External consumers persist a consistent candidate snapshot alongside their own state, including WAL handling where applicable, and promote both under a shared receipt. They must not duplicate Tsuri's schema in application-owned code; a shared-database adapter is optional only if it preserves Tsuri's migration and transaction contract.

Update a candidate snapshot; preserve published state until promotion. Record generation relationships across state and receipt. Keep private files separate from public output. Persist document IDs, source keys, search fingerprints, full analysed document records, reverse term/filter memberships, segment membership and descriptors, partition rules, corpus statistics, object inventory, format/analyser versions and the published generation. Staged object bytes may be stored separately as reproducible artefacts, not authored content.

Build the public corpus from complete retained live state plus explicit changes, never from a partial input tree. Missing/corrupt private state requires a verified snapshot restore or explicit full rebuild into a new index lineage; never fabricate a partial index from the available delta.

## 4. Incremental generation without published deletions

Use **immutable copy-on-write segments**. Each manifest describes a complete live snapshot and directly references exactly one current version of each logical segment. There is no query-time base/delta overlay and no public removal log.

### Stable identities and partitioning

- Assign persistent `uint32` document IDs from a registry keyed by index namespace and caller-supplied stable source key. External consumers supply stable keys; the standalone HTML adapter uses documented root-relative identities, and JSONL callers supply keys. Allocate new IDs deterministically within each batch; never reuse an ID for a different page. Fail before overflow. URL changes do not silently change source identity; a source-key rename is remove/add unless explicitly mapped.
- Keep logical segment identity separate from its content hash. Use persisted UTF-8 lexical/radix term ranges, independent of ordinary changes in posting count. Do not recut every shard after each build.
- Split an oversized leaf locally and publish its replacement directory branch. Do not automatically merge on every deletion. Empty leaves are omitted; routing must support gaps. Deliberate rebalance/compaction is a maintenance operation.
- A single frequent term can exceed the target segment size. Support splitting its postings into stable document-ID ranges; route that term to all relevant posting blocks. Exact counts/ranking may require loading all those blocks.
- Partition document records into persisted ID ranges, and filter memberships by language, field/value range and, where necessary, document range. Use sparse sorted ID sets, not arrays allocated to the maximum possible ID.
- Use field names or stable schema-assigned field IDs. Adding a field must not renumber existing metadata postings. Keep language assignment explicit; do not migrate unknown-language pages whenever corpus-majority language changes.

Initial sizing proposal: target roughly 64–256 KiB compressed per ordinary postings leaf, with a configurable upper threshold and a separate large-term split path. These are tuning inputs, not measured limits or a promise that one query needs only one segment. Benchmark representative corpora before choosing defaults.

### Update algorithm

1. Load the old analysed record for each changed/deleted source key. Resolve the final state once if the batch mentions a key several times.
2. Analyse new eligible records; skip search-fingerprint matches. For deletions, retain old memberships long enough to identify every affected segment.
3. Dirty the union of old and new term, metadata, filter, document-value and fragment references. Update per-language live counts and total body lengths by subtracting old contributions and adding new ones.
4. Rebuild each dirty segment from its remaining live records plus replacements. Unchanged documents need not be parsed again, but their cached postings in a dirty segment may need reading/re-encoding.
5. Emit a replacement object only if its bytes changed. Omit empty/deleted segments. Reuse all unaffected objects by hash; do not stage them for upload again.
6. Copy-on-write changed routing-directory branches, then emit a complete immutable manifest and candidate head. The manifest must contain no dangling references to removed segments or fragments.
7. Record obsolete object keys in the **private** publication/GC plan. Publish no tombstone files, empty deletion segments or removal lists for clients to replay.

For a document that loses term A and gains B, rebuild both affected postings leaves even though only B appears in the new document. Metadata/filter-only changes must remove old memberships too. Document-length changes dirty all that document's term records when lengths are stored alongside postings.

A small edit can touch many vocabulary segments, particularly for a long document. The guarantee is reuse outside the affected dependency set, not an arbitrary constant number of writes. Distinguish `documents analysed`, `records read`, `segments re-encoded` and `bytes staged/uploaded` in reports.

### Deletes and old readers

A new snapshot contains only live document postings, filter memberships, values and fragments. A fully removed segment has no entry and no new blob. Browser caches are addressed through the pinned manifest, so cached obsolete objects cannot re-enter the new snapshot.

Previously published objects may remain temporarily for tabs using an older immutable manifest; they are not republished or referenced by the new one. Garbage-collect only objects unreachable from all retained/rollback manifests after a configured retention window longer than the supported client snapshot lifetime and cache grace. Long-lived clients must refresh on expiry before a lazy fetch. Immediate privacy erasure is a separate operation: purge historical blobs/manifests and relevant caches, accepting that already downloaded browser data cannot be recalled.

## 5. Text analysis

Publish a versioned analysis contract shared by index and query paths. Persist its fingerprint with the index and reject incompatible clients. A new algorithm, Unicode table, stemmer, dictionary, inclusion policy or position model triggers the affected-language rebuild; changing analysis midway through a manifest is invalid.

### Extraction

Use `golang.org/x/net/html` and established selector parsing if CSS selectors are required. Represent extraction as structured text/weight/anchor events; avoid inserting private sentinel strings into user text. Test HTML entities, malformed nesting, adjacent inline elements, image alt text, headings, ignored subtrees and script/style exclusion.

External consumers can feed body HTML in memory plus explicit metadata. Support the relevant `data-pagefind-body`, ignore, metadata/filter/sort, weight and anchor inputs in the standalone HTML adapter, with documented Tsuri semantics and migration fixtures; do not silently drop them. For corpus-wide custom-body policy, use full classification or an explicit fixed consumer policy, not inference from whichever pages happen to change.

Define title extraction and boost once in the Tsuri profile; fixtures must catch accidental double counting.

### Tokenisation and normalisation

A document analyser returns display text, display-token spans, indexed term occurrences, metadata occurrences, weights, anchors, word count and language. Display tokens and searchable terms are different: one visible token may generate several terms at the same position.

Use the pinned source to inform and fixture-test a specified Tsuri sequence: coarse segmentation; allowed characters; case handling; NFD diacritic folding; language stemming; compound/camel-case expansion; emoji/grapheme handling; original diacritic variants. Preserve the original display text and variant spelling separately from the folded retrieval key. Pagefind retains Unicode connector characters such as underscore by default and can include configured punctuation.

Test the specified semantics before choosing tokenisation primitives. Rust whitespace, Go Unicode tables, JS regular expressions and locale-sensitive casing differ. Pin whitespace and Unicode rules; cover FEFF, NBSP, zero-width spaces, combining marks, Turkish dotted/dotless I, Greek case and multi-codepoint lowercasing. Do not introduce stopword removal without an explicit profile decision and expected fixtures: it changes positions, phrases and recall.

Implement separate `AnalyseDocument` and `AnalyseQuery` entry points using shared primitives, and test both against independently reviewed expected outcomes. In Tsuri mode the Go/WASM core performs query normalisation; do not let browser `Intl.Segmenter` versions silently define index compatibility.

### Stemming and segmentation

Pagefind's checked-in English stemmer identifies Snowball 3.0.0 as its generator. Snowball supports Go code generation. Prefer generated pure-Go stemmers from the same proven algorithm sources over a generic Porter implementation with similar naming. Pin `.sbl` inputs, compiler/runtime versions and licences; test expected stem outputs for each supported language using independently reviewed fixtures. Label source-derived examples as such. Generator version alone does not identify the exact algorithm revision.

Commit generated Go source and its provenance. Ordinary indexing builds require only Go; regenerating Snowball code may use its C-based generator in a separate maintainer workflow. Run the same stemmers in native Go and the browser core. The `unknown` profile explicitly disables stemming; it is a test/fallback profile, not full language parity.

Chinese, Japanese and Thai need a dedicated work item. Pagefind's extended indexer uses Charabia while its browser uses `Intl.Segmenter`; basic Unicode boundary splitting is not equivalent to dictionary segmentation. Select or implement a pure-Go segmenter, pin dictionaries, validate vocabulary fixtures, and load only the required browser language assets. English and Portuguese are required first acceptance profiles: specify each profile explicitly, including Unicode/whitespace boundaries, case/diacritic folding, stemming inputs and outputs, compound handling, position/phrase rules and query normalisation, with independently reviewed expected fixtures for both native and browser runs. The final language matrix must identify supported, unsupported and deliberately different languages. Do not silently claim broader multilingual coverage.

### Positions and weights

- Body positions count display-token slots. Compound parts, a folded term and its variants may share a slot; they must not create extra visible words. Repeated words retain separate occurrences.
- Metadata has separate positions for each field. Phrases may not cross metadata fields. Define whether a body phrase can cross element/section boundaries; document and fixture the chosen Tsuri semantics, including deliberate improvements over the source design.
- Store display spans as UTF-8 byte boundaries in canonical unescaped text. JavaScript string offsets are UTF-16: convert explicitly or return token strings/ranges from WASM. Never slice a JS string with Go byte offsets.
- Anchors refer to the same positional system, with stable IDs and section bounds. A title/anchor-only edit updates its fragment and relevant metadata postings without shifting unrelated documents.
- Use source-derived body weight 24 as an initial normal-text proposal. Specify heading/custom and split-compound weights, bounds and ranking impact in the Tsuri profile; test explicit weight runs and occurrence origins against independently reviewed expected outcomes. Do not inherit implicit decoder marker state.
- Define integer widths, bounds, rounding/clamping, duplicate-occurrence handling and empty-document behaviour. Corpus lengths used for ranking must match the chosen display-token count.

### Excerpts and sub-results

Store escaped-at-render-time display text and a token/span table with each result fragment. Explicit spans eliminate dependence on a second browser tokenisation pass and distinguish literal zero-width characters from segmentation markers. Specify and fixture Tsuri fragment boundaries and intentional differences from source-derived examples.

Specify and implement weighted-window excerpt selection, edge clipping, ellipses, repeated-hit handling and heading/anchor-bounded sub-results, using pinned source as an algorithm reference. Return plain excerpts plus structured highlight ranges; the JS adapter may supply escaped `<mark>` HTML for existing UI consumers. All content and metadata is untrusted: use text nodes or escaping, validate link schemes, and never concatenate raw source HTML into highlights.

Fetch fragments only for results whose `data()` is requested. Retain original URLs, anchor IDs, titles and optional descriptions. Excerpts must agree with matching positions even for emoji, decomposed accents, compounds and non-space-delimited languages.

## 6. Format design and decoder contract

Design `tsuri-format-v1` for Tsuri's own client. The envelope, concrete CBOR arrays, compression choice, sizes and layout below are proposals to ratify with independent fixtures and measurements, not frozen wire requirements. The format must preserve the declared search contract. Version the public schema, analyser and ranking policy separately from the application release. Unsupported major versions fail before partial decoding. Keep golden encoded and decoded fixtures in the repository.

Proposed storage layout:

```text
static/tsuri/head.json                        mutable pointer, publish last
static/tsuri/manifests/<sha256>.json           complete immutable generation
static/tsuri/objects/<sha256>.<encoding>        typed segments/directories (encoding to decide)
static/tsuri/fragments/<sha256>.<encoding>      display text, spans, metadata, anchors
static/tsuri/client/<build-id>/tsuri.js        bootstrap / API adapter
static/tsuri/client/<build-id>/worker.js
static/tsuri/client/<build-id>/core.wasm       only when WASM is selected
static/tsuri/client/<build-id>/wasm_exec.js     only for standard Go WASM
```

Define a small independently versioned bootstrap contract: the head names the immutable manifest URL/digest, its format major, and a trusted immutable client-entry URL/digest. A page's bootstrap understands only this bounded head schema and dispatches to the appropriate client before that client decodes the manifest. Client entries and manifest declarations must agree. Reject unsupported bootstrap versions clearly; retain compatible entry assets for rollback and never import arbitrary URLs outside the configured trusted asset origin/prefix.

The manifest includes index lineage, a search-content revision, format/analyser/ranking versions, language roots/statistics, client asset references, and the roots of postings, document and facet directories. Keep unrelated Git/build revisions in the private receipt: they must not cause a head rewrite when searchable content is unchanged. Nested directories keep the top-level manifest small. Each descriptor records object kind, digest, stored/decoded size limits, logical key/range and compression; exact names belong in the schema files.

Use full fixed-width SHA-256 of the exact stored bytes for object keys and upload hashes; verify with independent fixtures. If gzip is selected, fix its timestamp/header/compression settings deterministically and pin codec/toolchain versions; do not include local paths, wall-clock build time or map iteration order. The object envelope includes a Tsuri magic/version/type and therefore separates object domains. Immutable manifests contain no self-referential digest. No-op builds retain the same generation/head.

Proposed logical records (CBOR arrays are one candidate encoding; ratify schema and compression before implementation):

| Object | Logical fields |
|---|---|
| Envelope | `[magic, format_major, format_minor, kind, payload]` |
| Postings leaf | Language/range, sorted retrieval keys (folded then stemmed under the profile), surface-spelling/variant dictionary and sorted document postings. |
| Document posting | Document-ID delta, body length, weighted position runs with surface/variant and occurrence-origin references, plus per-field metadata position lists. |
| Document-values leaf | Sorted live IDs, language, URL/fragment reference, body length and typed sort values; no deleted rows. |
| Filter leaf | Field, sorted values, sparse sorted live document memberships and exact counts for that leaf. |
| Fragment | Canonical text, display spans, title/meta, filters, anchors and section bounds. |
| Directory node | Disjoint child ranges or exact-term posting-block references, descriptors and aggregates needed for routing. |

If CBOR arrays are selected, specify definite-length arrays and shortest permitted integer encodings. In all encodings, define deterministic ordering of dictionaries/sets and explicit absent-versus-empty rules. Use `uint32` IDs/positions, bounded weights and field-local lists; do not let Go's `int` width define the wire schema. Reject overflow, invalid UTF-8/spans, duplicate IDs/keys, overlapping invalid ranges, excessive nesting, trailing bytes and decompression bombs. Limit both declared and actual decoded size. Evaluate a mature Go CBOR library such as `fxamacker/cbor/v2` if CBOR is chosen; keep a narrow typed codec so browser size and decoding safety can be assessed.

Freeze the relationship between raw query candidates, folded surfaces and stemmed retrieval keys. Terms such as a literal word and a different word's identical stem share a retrieval key without losing their distinct surfaces or occurrence origins (whole token, compound component, emoji). Define phrase/exact-search eligibility in the ranking profile and fixtures, including whether stemming applies; do not infer exactness from the encoded key or assume quoted search means byte-identical spelling. Test raw/stem collisions, folded accents, shared positions and prefix routing to the correct retrieval range. Tsuri's fields must preserve all data required by the selected semantics.

Propose explicit weight runs (`weight`, first position, subsequent deltas), per-field position lists and occurrence origins rather than implicit state. Ratify their precise encoding with round trips and independent decoder fixtures.

Sort types are declared per field (for example numeric date/weight or UTF-8 lexical string), with documented missing-value ordering and a deterministic semantic tie key `(canonical URL, stable source key)`. Apply the same tie rule to equal search scores so independent document-ID registries can produce the same public ordering. Reject mixed-type updates or require an explicit schema migration. Fixture mixed-type updates and stable sort behaviour.

## 7. Browser client and segmented requests

Preferred design: adapt MIT-licensed TypeScript orchestration and UI conventions, implement Tsuri format/routing, and run shared Go analysis/query code in a worker. Specify `init`, `search`, `preload`, `filters`, `destroy`, cancellation/debouncing and lazy result `data()` behaviour in the adapter contract.

The native and WASM query core must be independent of DOM, filesystem and network operations. A query plan identifies missing object descriptors; the host fetches and supplies verified bytes, then the core resumes. Batch requests/results over the worker boundary. Avoid a syscall/js call per token or posting and transfer buffers where ownership allows.

A query proceeds as follows:

1. Fetch/revalidate the head and pin one immutable manifest for the query/session. Resolve only the selected language and required client/language assets.
2. Analyse the query using the manifest's profile. Traverse cached directory nodes for raw/stemmed terms and all relevant prefix ranges; fetch matching postings blocks and requested filter leaves in parallel under a concurrency limit.
3. Decode and combine complete current posting lists. Apply exact/phrase/diacritic rules and filters; obtain document values needed for sorting or filter-only searches. No historic generations participate.
4. Rank using current live corpus statistics and exact distinct document frequencies from the resolved posting sets. Retrieve visible result fragments only on demand.
5. Cache immutable objects by digest and decoded data by manifest/profile. Deduplicate concurrent fetches, bound decoded memory, evict failed promises, support cancellation and reject stale worker responses by query ID.

Ordinary queries must not download every document, fragment or postings leaf. A broad prefix, common term, exact global facets, or filter-only all-documents query can legitimately touch many segments; report that cost and provide explicit limits/pagination. Never silently truncate while presenting results/counts as complete. HTTP byte-range support must not be required.

Prefix routing must find all matching lexical ranges, including boundary-crossing prefixes and oversized exact-term blocks. Specify raw/stemmed lookup and any inverse-prefix fallback in Tsuri fixtures; source-inspired behaviour may be improved, but supported prefixes must not silently disappear. Fetching the correct leaf for an exact word is insufficient evidence that prefix search works.

Specify BM25-like weighting, term-length similarity, diacritic preference, title/metadata boost and phrase semantics in a versioned Tsuri ranking profile, informed by pinned source but free to improve on it. Reject silent loss of declared features. Native Go and the selected browser implementation must agree on expected results, scores (within stated numeric tolerance), excerpts and ordering from independently reviewed fixtures. Define float precision/rounding and tie order. Derive global live `N` and average length from the incrementally maintained totals at publication, and derive query DF from the union of live document IDs, not by adding variant/segment counts. Filters, negation, facet totals and filters-only queries use the current live universe.

### WASM decision gate

Build the shared query core first with standard Go (`GOOS=js GOARCH=wasm`) and run it inside a Web Worker. Bundle the matching `wasm_exec.js`; browser WASM is not the `wasip1` target. Keep the Go runtime alive for callbacks and make teardown/cancellation explicit. The loader still performs browser I/O and the UI still uses JavaScript/DOM.

Measure compressed JS+WASM+language assets, cold compile/start time, JS/WASM transfer costs, query latency and peak memory. Standard Go's runtime may dominate the download budget. Trial TinyGo only after the core passes correctness tests; validate its standard-library, reflection/CBOR, GC and scheduler support rather than assuming it is interchangeable.

If neither Go target meets the agreed browser budget, use a TypeScript query implementation of the same Tsuri protocol, governed by identical native-Go golden vectors. That is a fallback with a duplicated semantics maintenance cost. The selected browser implementation consumes the Tsuri protocol.

English/Portuguese first, additional language packs lazy-loaded. A missing required analyser asset fails explicitly; no silent switch to the browser's locale-dependent analyser. Accessibility, keyboard navigation, safe highlights and mobile responsiveness remain UI acceptance requirements.

## 8. Preparing and publishing blobs

`Prepare` performs no remote I/O. It writes staged objects and returns descriptors plus a private plan containing parent/candidate manifests, upload entries, candidate private state, obsolete keys and work counters. A hosting adapter maps these descriptors to provider file operations, preserving path, source, size, SHA-256, content type and cache policy. It validates stored bytes, streams/retries uploads as needed, verifies dependencies at the origin and records reports and receipts. It must implement conditional head-last publication and recovery, not rely on queue ordering.

Ratify encoding, compression and hosting together. If precompressed objects are selected, serve them as `application/octet-stream` without HTTP `Content-Encoding` and decompress exactly once in the client; if transparent HTTP compression is selected, define digests over stored bytes and prevent double decompression. Use long-lived immutable cache headers for hashed objects/client assets and `Cache-Control: no-cache, must-revalidate` for the mutable head; test that CDN rules preserve head revalidation. Use JSON for manifests/head, `application/wasm` for WASM and normal JavaScript MIME types. Test stored-byte digest and decompression behaviour for the selected hosting mode. Cross-origin blob hosting requires CORS and worker/CSP configuration; same-origin is the default.

Publication has explicit dependency phases. When site pages and search are coordinated, the hosting adapter determines the safe order of page changes/removals under its validated policy; the search head remains last among search dependencies.

1. Stage and validate the site/page and search plans. Reject file/delete overlaps and paths outside the intended output prefix. Dry-run reports every phase without promotion.
2. Upload required page changes and new immutable search objects/client assets. Reuse verified unchanged references. Verify dependencies at the direct origin before announcing the snapshot.
3. Upload and verify the immutable manifest and its complete referential closure against new objects and the trusted parent inventory.
4. Switch `head.json` last, conditional on the expected parent ETag/generation. On an uncertain response, read back the head: candidate means reconcile success, parent means retry, any other generation means stop/rebase.
5. Verify coordinated page changes/removals and run origin/edge search smoke. Promote the matching consumer and Tsuri private states only after verification; retain a receipt for verification-only recovery. Acknowledge short page/search skew: a search-head switch is atomic for search, not a multi-object transaction for site pages.
6. Schedule obsolete search-object cleanup separately after retention/reachability checks, never as immediate public deletion entries in the same run.

Persist a private publication journal before remote mutation: `prepared → objects-verified → head-visible-unverified → verified → promoted`. After a head switch followed by smoke/deletion failure, record the candidate's actual remote visibility and **block subsequent publication**. Preserve its staged state and receipts durably, outside public blobs and independently of an ephemeral runner. Verification-only recovery must either finish checks and promote that candidate, or conditionally restore the retained parent head if still safe; a search-head rollback does not restore changed site pages. Never resume building from the old published checkpoint while treating a visible candidate as absent. If candidate state is lost, reconcile remote head/receipt and explicitly recover/rebuild before accepting another update. A failed rollback or newer writer keeps the workflow blocked for reconciliation.

Hosting adapters must preserve dependency barriers, validation, aggregate reporting, conditional mutation and receipt semantics across site and search plans. Static-only deployments must not overwrite the active search head or deploy an incompatible client independently of its manifest. Cache/purge correctness must not depend on purging immutable objects or a large full-zone purge caused by hashed uploads. Ordinary search deletion is visible on head refresh; sensitive removal follows the erasure procedure in §4.

Only browser-facing search assets are public. Do not upload the private state database, source paths, private fingerprints, upload plans, receipts or GC worklists. Hashes detect corruption but are not authenticity guarantees if the head/origin is compromised; use HTTPS and the configured trusted base URL.

## 9. Library contract and layout

API responsibilities (concrete signatures belong to their package documentation):

- `AnalyseDocument` / `AnalyseQuery`: versioned linguistic contract and token/position data.
- `Prepare(ctx, state, changeSet, objectSink)`: apply explicit upserts/removals to a candidate snapshot and produce changed files plus a publication plan; no remote I/O or published-state promotion.
- `CheckPlan`: validate schema, object hashes, complete live references, parent identity and path/deletion safety.
- `CommitPublished(receipt)`: advance the private published checkpoint only for the generation verified by the hosting publisher (including external consumers); validate parent/candidate identity and evidence requirements, and reject dry-run receipts.
- `PlanGC(retainedManifests, cutoff)`: private reachability plan; the hosting publisher owns execution and authorisation.

Keep source adapters, text analysis, postings/ranking, typed codecs, incremental state, output planning and the JS host separate. Suggested package areas are `analysis`, `index`, `query`, `format`, `build`, `state` and `web`; the query dependency graph excludes SQLite and consumer-specific code. Use module path `gitea.local/rcarmo/tsuri`; changing it requires a documented migration. Consumer adapters own their configuration, URL rules and deployment commands, and import a pinned tagged Tsuri version without non-portable `replace` directives.

### Standalone repository and user contract

Proposed layout:

```text
tsuri/
  go.mod, go.sum, Makefile, README.md, LICENSE, NOTICE, CONTRIBUTING.md
  docs/SPEC.md              requirements entry point (this document)
  docs/spec/               future numbered requirements, profiles and format contract
  docs/adr/                decisions including WASM, partitioning and publication
  specs/features/         standalone Gherkin seeds; bind during implementation
  specs/external/         external profile scenarios, excluded from standalone gates
  specs/tsuri-traceability-seed.json  planned requirement → scenario mappings
  schemas/                ratified manifest, plan and format definitions/golden vectors
  cmd/tsuri/              supported CLI
  analysis/, index/, query/, format/, build/, state/
  web/                    loader, worker, runtime build and small accessible UI
  testdata/               small licensed/synthetic corpora and independently reviewed expected outputs
  tests/                  Go BDD, browser, cross-runtime and fault-injection harnesses
  examples/               static HTML site and Go embedding example
  .gitea/workflows/        forge integration; portable checks run through Make
```

The supported CLI must build a complete site-directory or JSONL index, apply explicit record upserts/removals, inspect/check plans and objects, preview with an ordinary local HTTP server, explain queries and plan GC. Freeze actual commands/flags in the CLI spec before implementation; require strict flag validation, machine-readable errors and dry-run planning. Provide a local-filesystem publisher/example plus provider-neutral upload instructions with the same head-last barriers and receipt contract; no provider account is required for standalone use.

Incremental record input uses explicit removals. Directory reconciliation may infer deletions only in a caller-declared **complete snapshot** of the configured root. An incomplete scan, permission error or partial checkout fails safely; it cannot silently delete absent pages. Output/source/state overlap and unsafe traversal/symlinks must be rejected. A full export must materialise and verify the entire live object closure, including the compatible client, and work when copied to a fresh empty destination with no parent objects. An incremental upload bundle contains only new objects plus a plan with explicit verified-parent prerequisites; it is not a standalone full export.

Documentation must let a new user install a tagged CLI or `go install` the module, index the example site, serve it with no application backend, search in the browser, change/delete a page, verify the new snapshot and upload with their own hosting tool. Ship release JS/WASM assets with provenance/checksums so normal CLI use and `go install` do not run Node/Rust. Separate maintainers' frontend/code-generation toolchains from users' Go-only build path.

Use semantic releases with a separate format-compatibility matrix, cross-platform CLI archives, checksums, dependency/licence inventory and documented state migration/rollback. A public release includes all non-private fixtures and working test commands; no workspace paths, internal hosts, credentials, symlinked private packages or private consumer content required. Use the repository-wide MIT licence specified in §13 while retaining all required notices for adapted MIT/BSD code.

### Spec → Gherkin → verifiable tests

Implement vertical slices in this order:

1. Write the normative spec with `TSURI-*` requirement IDs, invariants, failure behaviour, wire/API examples and measurable acceptance criteria. Resolve contradictory requirements before coding.
2. Write tagged Gherkin scenarios from those requirements, including failure cases and concrete fixtures. Review observable outcomes, not merely proposed implementation calls.
3. Connect the scenarios to real executable drivers (Go CLI/library and browser HTTP/WASM). Run them red before implementation; record why they fail. Undefined, pending and skipped steps cannot satisfy an acceptance gate.
4. Implement the slice, supported by unit/property/fuzz tests. Re-run the same scenarios against native Go and the selected browser runtime where the contract is shared.
5. Record green evidence for the exact source revision and update traceability. Scenario prose, step registration and successful compilation are not passing behaviour tests.

Use a Go Gherkin runner such as Godog, with browser steps driving a real browser test harness; tool selection must preserve one scenario ID across reports rather than duplicating independent prose. Pin independently reviewed expected fixtures; label examples transcribed from pinned source as source-derived. Cross-runtime agreement alone is insufficient: require concrete expected outcomes or independently reviewed golden outputs so two implementations cannot legitimise the same bug.

Traceability records requirement ID, spec section, feature/scenario ID, fixture digest, test/driver, runtime, assertion IDs and status. CI evidence records commit, command, OS/architecture, Go/browser/client versions, input hashes, pass/fail/skip counts and relevant decoded results/request traces. Golden outputs are never regenerated automatically to make a failing test pass. Separate platform execution coverage from cross-compilation coverage.

Planned requirement groups: `TSURI-001` standalone/pure-Go; `002` extraction/eligibility; `003` tokenisation/stemming; `004` positions/excerpts; `005` codec/versioning; `006` segmented loading; `007` incremental updates; `008` live-only deletion; `009` ranking/filters/sorts; `010` publication/recovery; `011` external consumer integration; `012` runtime/budget choice; `013` safety/privacy; `014` traceability/releases. Expand each group into independently testable requirements before implementation. `specs/features/tsuri-acceptance.feature` provides scenario seeds, not passing coverage. Add assertion-focused scenarios while preserving existing IDs. `TSURI-011` is a separate external consumer profile: its scenarios live under `specs/external/`, and executable adapter evidence belongs in the consumer's repository and report, not Tsuri's standalone release gate. Tsuri tests the generic consumer contract with public fixtures.

Required Make targets should expose spec/traceability lint, unit tests, BDD scenarios, native/browser parity tests, codec fuzz smoke, cross-build checks, reproducible assets and release validation. All Tsuri release-required suites run in its own CI without private consumers or services; CI commands and evidence formats remain forge-neutral, and browser suites install pinned tooling independently. Each external consumer maintains adapter scenarios against tagged releases in its own CI, linking evidence rather than blocking Tsuri's independent release. `make verify` aggregates the release-required gates and fails on undefined steps, unexpected skips, unlinked requirements or missing runtime evidence. Longer fuzz/performance jobs may run separately but must report their revision and be required for the release profile that claims them.

Definition of done for a feature: approved spec → reviewed Gherkin → failing executable case → passing implementation → traceable evidence, plus relevant negative/property tests and documented compatibility limits. The traceability seed at `specs/tsuri-traceability-seed.json` does not count as passing evidence.

## 10. Delivery plan

| Milestone | Deliverable and exit gate |
|---|---|
| 0 — Independent spec and fixtures | Establish standalone repository layout and `TSURI-*` requirements; Gherkin/traceability and failing executable scenarios. Pin Pagefind v1.5.2 source as design reference, plus public synthetic/example records, queries and independently reviewed linguistic outcomes; add public synthetic external-adapter fixtures separately, without private content. |
| 1 — Own format and browser integration | Pure-Go structured/HTML full writer, linguistic IR, ratified Tsuri format and independent fixtures, and Tsuri browser client loading/search over static hosting. A no-stemming one-shard prototype is only a smoke test; EN/PT, positions, weights and excerpts are required to exit. |
| 2 — Tsuri v1 full search | Extend the ratified live-only schema as needed under versioning; Go query core and TS worker loader; lazy remote routing, filters/sorts and safe excerpts. Evaluate standard Go/TinyGo/TS runtime against budgets. |
| 3 — Incremental state | Stable IDs/fields, persisted partitions, reverse memberships and copy-on-write updates/deletions. Incremental and full logical rebuilds agree; no tombstones or deleted segments published. |
| 4 — Standalone release and external profile | Prove CLI/Go embedding, complete export, repeat updates and browser use without private consumers. Separately validate a tagged-release consumer adapter: changed records, fingerprints, staged publication phases, head switch, recovery and smoke tests. No temporary-site crawl. |
| 5 — Language and release hardening | Complete supported-language matrix, CJK decision and fixtures, adversarial decoding, browser/platform/performance tests, licences, documentation and operator recovery. Staging shadow deployment precedes cutover. |

Milestones overlap where fixtures expose format needs; ratify the milestone 1 format and browser contract with incremental semantics in view before freezing either. Validate the selected Tsuri profile in staging against independently reviewed fixtures and release gates.

## 11. Acceptance tests and budgets

| Test family | Required evidence |
|---|---|
| Standalone/pure Go | Public fresh checkout runs CLI/library/example without private dependencies. Build with `CGO_ENABLED=0` for Linux/macOS/Windows amd64/arm64; verify no external executable/native library used. Test the browser target separately. |
| Analysis | Native Go and the selected browser implementation agree on tokens, stems, variants, positions and spans; require native/WASM parity when a WASM runtime is selected. Independently reviewed expected outcomes for HTML, diacritics, Unicode case/whitespace, emoji, compounds, weights, anchors and every declared language; source-derived cases are labelled as such. |
| Codec | Independent golden vectors, round trips for the ratified single Tsuri schema, fuzzed invalid/truncated/oversized encoded and compressed inputs as applicable, integer boundaries and deterministic encoding/compression. |
| Ranking/excerpts | Exact/prefix/phrase, title-only matches, repeated terms, long/short pages, tie order, filters/negation, typed sorts, safe HTML and anchor sub-results. Independently reviewed expected outcomes; documented intentional improvements are allowed, but no silent feature loss. |
| Incremental correctness | Add/edit/delete/rename/language change/eligibility change, lost and gained terms, new fields, sort-only edits and filter removal. Compare results, counts, scores and excerpts with a clean full logical rebuild. |
| Incremental work | One-page change analyses only changed search records; unchanged segments retain keys and are absent from uploads. Report all dirty-range rewrites. Fully removed segments produce no staged files or public deletion records. |
| Determinism | Randomise input and worker order using the same initial registry/partition state; identical semantic input yields identical objects/manifests. A fresh independent registry must be logically equivalent, not necessarily byte-identical to a long-lived one. |
| Segmented loads | Record cold/warm HTTP requests on remote-like hosting; exact/prefix boundary queries fetch only relevant leaves and requested fragments. Handle broad queries explicitly; no hidden complete-index download. |
| Publication | Fault injection before/after every barrier, failed upload, stale parent, concurrent writer, uncertain head response, head success followed by smoke failure, retry and state-loss recovery. Never announce missing objects or promote a dry run. |
| Deletion/cache | Old/new tabs, stale CDN head, snapshot expiry, rollback and delayed GC. New manifests cannot return deleted documents via any query/filter/sort or fetch old fragments. Prior-snapshot retention is explicit. |
| External profile (TSURI-011) | Sparse input is not deletion; dependency changes invalidate search; presentation-only renders do not. Failed previous edits are retried from last publication; no debug/private artefact reaches the upload plan. |
| Spec/workflow | Every release-required requirement maps to reviewed scenarios and passing assertions/evidence at the release commit; undefined/pending/skipped steps and missing runtime coverage fail the relevant gate. |

Suggested performance targets for a design spike, all unratified until measured on a representative approximately 10,000-page corpus and agreed query/device/network set: client bootstrap transfer ≤300 KiB excluding language dictionaries (compression choice to ratify); first-query total transfer within an independent Tsuri byte budget to be ratified from measured routing, client and language-asset costs; warm query p95 ≤100 ms and cold first result p95 ≤1 second. Record JS/WASM startup, transferred/decoded bytes and worker memory independently. These are proposed targets, not measured claims.

Report update amplification (bytes regenerated/uploaded versus changed searchable content), segment fan-out, private-state size and full/incremental build time. Do not claim O(changes) when reading entire dirty segments or rebuilding routing metadata. Large hot terms, filter-only searches and broad prefixes receive separate worst-case tests. No-op builds must produce zero new search blobs and no head write.

## 12. Source references

Reference source is Pagefind v1.5.2, commit `bf17396721be637cc67c8ed7ead1dc7b8ac43d96`. Source-derived fixtures use that pinned version.

- [Pagefind extraction and tokenisation](https://github.com/Pagefind/pagefind/tree/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind/src/fossick)
- [Index generator and CBOR schemas](https://github.com/Pagefind/pagefind/tree/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind/src/index)
- [Output and embedded browser assets](https://github.com/Pagefind/pagefind/blob/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind/src/output/mod.rs)
- [Search, decoding and filtering](https://github.com/Pagefind/pagefind/tree/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind_web/src)
- [JS query preparation and remote loading](https://github.com/Pagefind/pagefind/blob/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind_web_js/lib/coupled_search.ts)
- [Excerpt algorithm](https://github.com/Pagefind/pagefind/blob/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind_web_js/lib/excerpt.ts) and [anchor sub-results](https://github.com/Pagefind/pagefind/blob/bf17396721be637cc67c8ed7ead1dc7b8ac43d96/pagefind_web_js/lib/sub_results.ts)
- [Snowball 3.0.0, including Go generation](https://github.com/snowballstem/snowball/tree/v3.0.0). Pin the actual stemmer inputs and generator provenance separately.
- [Go browser WebAssembly](https://go.dev/wiki/WebAssembly), [TinyGo WebAssembly](https://tinygo.org/docs/guides/webassembly/), [Go CBOR library](https://github.com/fxamacker/cbor)

See [standalone scenario seeds](../specs/features/tsuri-acceptance.feature), the [external profile](../specs/external/consumer-integration.feature), and [planned mappings](../specs/tsuri-traceability-seed.json). Seeds and mappings are planning records, not executable evidence.

Retain applicable Pagefind and Snowball notices when adapting source. Record licence and dictionary provenance for every analyser and client dependency.

## 13. Licence and authorship

MIT License — Copyright (c) 2026 Rui Carmo. See [LICENSE](../LICENSE) and [NOTICE](../NOTICE).

## Implementation paths and acceptance

The legacy snapshot pipeline and opt-in immutable record pipeline coexist.
`record-update` reaches v5 publication/recovery and field-aware CLI search; see
[record-store operations](RECORD-STORE.md). The full incremental requirements
still require empty-corpus support, ID-preserving migration, bounded preparation
and validation, and independent relevance review. Full startup/public closure
scans and affected-filter membership scans still occur. The performance profile
and budgets have not been agreed. Focused SC-040–059 checks are distinct from
revision-linked acceptance and release receipts; see [implementation status](IMPLEMENTATION.md).
