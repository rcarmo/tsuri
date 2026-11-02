# Implementation plan

This is a complete rewrite of the index, state, publication, query and client code to the [index layout](decisions/index-layout.md). There is no migration, no compatibility reader and no adapter: a phase replaces old code outright and deletes what it replaces. Existing published outputs and private stores are rebuilt from source.

Replacement packages are developed under `internal/rewrite/` with their final package names and contracts. They do not import the pipeline they replace. M8 moves them to their public package paths and switches all callers in one integration change; it leaves no duplicate implementation. This keeps each replacement testable without adding adapters or publishing a partially connected pipeline.

Every phase follows spec → Gherkin → failing tests → implementation → verification, as in [AGENTS.md](../AGENTS.md). A phase is complete only when:

- its tests pass under `make test` and the race detector
- `make spec-check` passes
- the plan sidebar records the outcome

Nothing is deployed without explicit approval.

## Package map

| Package | Action | Requirements |
|---|---|---|
| `analysis`, `internal/stem` | Kept. Layout-independent; no change unless a phase needs a new entry point. | TSURI-002, 003, 004 |
| `format` | Rewritten: envelope, kinds 1–10 and 64–66, descriptors, limits, failure codes | TSURI-005 |
| `tree` | Chunker, node codec, build, edit, diff, iterate, aggregates | TSURI-006 |
| `index` | Rewritten: collection assembly, manifest, local `Output` | TSURI-006 |
| `state` | Rewritten: pointer files, object store, private trees, IDs, journal, lock | TSURI-007, 008 |
| `build` | Rewritten: change sets, Prepare, counters, deep audit | TSURI-007 |
| `publish` | Rewritten on the new store: CheckPlan, protocol, recover, rollback, commit, GC | TSURI-007, 008 |
| `search` | Rewritten: routing, matching, ranking, filters, sorts, facets, staged loading, lazy data, Verify | TSURI-006, 009 |
| `internal/browsercore`, `client` | Rewritten against the new engine; same runtime | TSURI-012 |
| `cmd/tsuri`, `examples/embed`, `web` | Rewritten CLI surface; `web` kept with path changes | TSURI-001 |
| `query` | Deleted (stub) | — |
| `specs/features`, `tests`, `tests/evidence` | Rewritten from the new spec; stale scenarios, drivers and evidence deleted | TSURI-014 |

## Phases

| Phase | Deliverable | Exit evidence |
|---|---|---|
| M0 | `internal/refcorpus` and `cmd/refcorpus` (TSURI-006.17–.20): deterministic R65k generator (EN/PT, Zipf vocabulary, metadata, filters, sorts) and a metrics harness that reports objects, bytes, requests and timings per operation | SC-076–078 (maintainer scenarios); generator digest and independent Bun oracle agree; the harness runs on a 1k slice |
| M1 | `format` rewrite and independent Bun goldens (`tools/format-golden`) | SC-025 assertions A-SC025-001–010 |
| M2 | `tree` package: chunking rule, node codec, build, edit with resynchronisation, diff, aggregates | SC-070 property tests (incremental = rebuild, byte-identical); SC-071 shape and locality tests |
| M3 | `state` rewrite: object store, pointer and candidate files, journal, lock, `docs`/`keys`/`intervals` trees, ID allocation with quarantine | SC-075; crash-safety unit tests for every rename |
| M4 | `index` and `build` rewrite: every collection on `tree`, fragments, manifest, Prepare with counters, `Output.Write` | SC-007, SC-008, SC-009, SC-026, SC-027, SC-073 (prepare side) |
| M5 | `publish` rewrite: delta verification, protocol, recover, rollback, commit, interval GC | SC-010, SC-012, SC-013, SC-018, SC-073 (verification side), SC-074 |
| M6 | `search` rewrite: routing, exact/prefix/phrase, fields, BM25, filters, sorts, facets, pages, staged loader, lazy data, Verify; allocation bounds from TSURI-009 | SC-005, SC-021, SC-027, SC-029; ranking oracle vectors |
| M7 | Browser core and client on the new engine; bootstrap and assets | SC-003, SC-004, SC-006, SC-022, SC-028 in Chromium, Firefox and WebKit |
| M8 | CLI (`prepare`, `publish`, `update`, `recover`, `rollback`, `check [--deep]`, `search`, `export`, `gc`, `serve`, `version`), `examples/embed`, README files. Deletes every replaced package, command and test. | SC-001, SC-014, SC-019, SC-020 |
| M9 | Gherkin, traceability seed, release assertions and drivers rewritten from the spec. Stale scenarios, assertion drivers, the evidence exception and old evidence files deleted. | `make spec-check`; every scenario runs red before its implementation phase is accepted |
| M10 | R65k measurement; parameters and budgets ratified; index layout decision accepted; full acceptance gates and independent review | SC-016, SC-072; release report |

M1–M3 are independent of each other once M0 exists. M4 depends on M1–M3. M5 and M6 depend on M4. M7 depends on M6. M8 depends on M5–M7.

## Scenario map

| Scenario | Subject | Phase |
|---|---|---|
| SC-001 | Standalone checkout, source-built client | M8 |
| SC-076, SC-077, SC-078 | Reproducible corpus, mutation stream and CLI metrics (`specs/tooling/`) | M0 |
| SC-002, SC-023, SC-024 | Extraction and analysis vectors (unchanged code, rebound drivers) | M9 |
| SC-017 | Release verification rejects unimplemented claims | M9 |
| SC-003, SC-004, SC-006, SC-022, SC-028 | Browser parity, excerpts, loading, bootstrap, chunked terms | M7 |
| SC-005 | Defective objects fail without caching | M6 |
| SC-007, SC-008, SC-009, SC-011 | Edit, no-op, removal, incremental equals full build | M4 |
| SC-010 | Old readers, snapshot expiry, interval GC | M5 |
| SC-012, SC-013, SC-018 | Upload failure, uncertain head, post-switch failure | M5 |
| SC-014, SC-019, SC-020 | Incomplete scan, export, embedding | M8 |
| SC-016 | Browser benchmark against budgets | M10 |
| SC-021, SC-027, SC-029, SC-030 | Linguistic matching, filters and sorts, fields, compact results | M6 |
| SC-025 | Codec goldens | M1 |
| SC-026 | Deterministic build, routed loading, reviewed scores | M4 |
| SC-070, SC-071 | History independence, chunk shape and locality | M2 |
| SC-072 | R65k budgets | M10 |
| SC-073 | Bounded update work and delta verification | M4, M5 |
| SC-074 | Fault injection across Prepare, Publish and Commit | M5 |
| SC-075 | ID quarantine | M3 |

SC-040 to SC-060 are deleted. New scenario IDs start at SC-070.

## Open decisions

- Chunk parameters and posting-position split (decided at M10 from R65k measurements).
- Browser budgets for R65k ([browser runtime](decisions/browser-runtime.md)).
- Title and metadata weights (independent ranking vectors, [searchable fields](decisions/searchable-fields.md)).
- Supported-language matrix beyond English and Portuguese.
