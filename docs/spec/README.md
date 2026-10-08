# Detailed requirements

[../SPEC.md](../SPEC.md) is the requirements entry point. Refine each TSURI-* group into independently testable requirements here before implementing its slice. Preserve stable scenario IDs and record concrete success/failure examples, schema limits, API/CLI signatures and evidence obligations.

The initial format records and performance figures are proposals. Ratify them against Tsuri's client, incremental workflow and independent fixtures.

## Refined requirements

- [TSURI-001 standalone CLI, directory scanning and export](TSURI-001-cli.md)
- [TSURI-002 HTML extraction](TSURI-002-extraction.md)
- [TSURI-003 and TSURI-004 linguistic analysis](TSURI-003-analysis.md)
- [TSURI-005 public object format](TSURI-005-format.md)
- [TSURI-006 native index build and query](TSURI-006-index.md)
- [TSURI-007 incremental builds, private state and publication](TSURI-007-incremental.md)
- [TSURI-008 live-only deletion, retention and garbage collection](TSURI-008-deletion.md)
- [TSURI-009 query syntax, phrases, prefixes, excerpts, filters and sorts](TSURI-009-query.md)
- [TSURI-012 browser client and measurements](TSURI-012-browser.md)
- [TSURI-014 release evidence and rejection checks](TSURI-014-release-evidence.md)

## Implemented paths

[Record-store operations](../RECORD-STORE.md) describes the opt-in `record-update`
workflow. TSURI-007.22–.36 and SC-040–059 cover its record foundation, automatic
v5 generation, publication/recovery, registry refresh, audit controls and browser bundles. SC-057 also covers staged CLI field selection.
[Implementation status](../IMPLEMENTATION.md) separates focused test results
from current-revision release evidence. Legacy snapshot preparation and the
body-only LAN prototype remain separate.
