# Implementation sequence

Status: the native Go library implements extraction, analysis, the public format, index build and query, incremental builds with private state and head-last publication, live-only deletion with retention and garbage collection, and filters and sorts ([docs/spec](spec/README.md): TSURI-002, 003, 005, 006, 007, 008, 009). Scenarios with red/green evidence are listed in `tests/evidence`. The CLI, directory scanning, browser client and bootstrap are implemented with scenario evidence. The [Pagefind architecture audit](decisions/pagefind-architecture-audit.md) is the current repair sequence; compact query metadata, hot-key blocks, searchable fields, bounded loading and incremental routing remain incomplete. Full release verification (TSURI-014) and the external consumer profile (TSURI-011) remain separate gates. The sizing and performance values in [SPEC.md](SPEC.md) remain proposals.

## First slice

1. Read the spec and use small synthetic fixtures.
2. Refine the first independently testable extraction/analysis requirement (`TSURI-002`, then `TSURI-003`/`004`). Add focused scenarios alongside the broad existing `SC-002`/`003`; preserve existing IDs.
3. Bind the scenarios to a real Go Gherkin runner such as Godog. Establish the active traceability/evidence schema separately from the planning seed. Keep external scenarios excluded from standalone acceptance.
4. Commit independently reviewed expected text, terms, weights and positions for a tiny fixture. Use the pinned Pagefind source to derive rules; label source-derived expectations distinctly from observed upstream outputs.
5. Run a meaningful behavioural assertion red, then implement the smallest pure-Go extraction/analysis slice. Run it green and record the exact revision, fixture hashes, environment and assertion results.
6. Extend to EN/PT Snowball provenance, Unicode/spans, codec goldens, a minimal full writer, browser query/loading and then incremental state. Keep the milestone gates in SPEC.md; a no-stemming one-shard smoke test does not complete the full writer milestone.

API/schema details must precede implementation. Test failure paths as part of each slice, not as an end-stage task. The release gate stays red until all required suites genuinely pass; scaffold/unit CI can be green independently.

## Fixtures and resource use

Use Pagefind v1.5.2 source at `bf17396721be637cc67c8ed7ead1dc7b8ac43d96` as an algorithm reference. Ratify Tsuri's own format and client against its invariants, independent fixtures and measurements.

Label source-derived expectations separately from measured Tsuri results. Browser tests exercise Tsuri's client; native/browser and full/incremental differential tests are required. Large-corpus tests and extra tooling must identify their resource needs and affected gate.

Use the Go version declared in `go.mod`. Pin browser tooling and record runtime versions. Keep fixtures small and bound retained reports and generated index snapshots.

## Open decisions

- Concrete API/CLI signatures, command flags and machine-readable errors.
- Active traceability/evidence schema and BDD/browser drivers.
- Versioned format, occurrence semantics and compression/codec settings.
- Private transactional state backend; Cgo-free SQLite is a proposal, not a chosen dependency.
- Exact Snowball `.sbl` algorithm provenance and supported-language matrix.
- Browser runtime: build the WASM client with TinyGo (Rui, 4 October 2026), measured against the TSURI-012 budgets for SC-016; targets in the spec remain proposed until ratified.
- Verified tagged module retrieval from the forge, including TLS/discovery; no external `replace` paths.

External integration uses a standalone tagged release. Consumers own adapter tests and integration evidence.
