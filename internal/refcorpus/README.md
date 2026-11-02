# Reference corpus

`cmd/refcorpus` generates synthetic EN/PT pages and measures a `tsuri` executable through its CLI. The profile and report contract are in [TSURI-006.17–.20](../../docs/spec/TSURI-006-index.md#reference-corpus-and-metrics).

```sh
make refcorpus-tools
export TSURI_TMP_ROOT="$(sh tools/workpaths.sh "$PWD")"
export TSURI_BUILD_DIR="$TSURI_TMP_ROOT/build"
"$TSURI_BUILD_DIR/refcorpus" digest --pages 1000
"$TSURI_BUILD_DIR/refcorpus" records --pages 1000 --out "$TSURI_TMP_ROOT/runs/corpus.jsonl"
"$TSURI_BUILD_DIR/refcorpus" site --pages 1000 --out "$TSURI_TMP_ROOT/runs/site"
make refcorpus-measure PAGES=1000
```

The Make target selects the project temporary root, builds the tools, creates an empty run directory and writes `runs/refcorpus-report.json`. Direct invocations must use the same environment. `records` refuses to overwrite a file; `site` and `measure` require empty destinations. The measurement report must be inside `TSURI_TMP_ROOT`, outside its work directory, and have a `.json` extension.

## Reproducibility

SplitMix64 streams are separated by seed, page index and purpose. Integer cumulative tables implement Zipf rank selection and the body-length histogram. Vocabulary generation, source-key order and HTML fields have no dependency on map order, wall-clock time or floating-point arithmetic.

The canonical SHA-256 for the first 1,000 pages of `r65k`, seed 1, is:

```text
7bab60f2023aaf25536b93be0b462ff880c1847b403b53ef1d3d004640dc8960
```

`tools/refcorpus-digest.ts` independently hashes a JSONL export. `TestCorpusDigestAndPrefix` pins the value; changing it requires reviewing the generator and oracle together.

## Measurement

The default sequence is initial complete site scan, body edits of 1, 10 and 100 operations, metadata edit, tag edit, addition, removal and a no-op. Repeated selections in a batch are coalesced into each page's final revision. An unchanged prepare plan skips publication.

Each operation records child-command wall, user and system time, peak RSS when available, physical output additions and removals, private-state and output size, and whether the head changed. Command timing excludes corpus generation and directory inventories. Output objects retained on disk are not reported as removed merely because the live generation stopped referencing them.

Queries cover common EN/PT terms, a middle-rank term, a rare term, a prefix, a phrase and a positive filter-only query. Request counts and transferred bytes are null unless tracing is explicitly requested:

```sh
make refcorpus-measure PAGES=1000 REFCORPUS_FLAGS='--trace --metadata description,summary'
```

A binary that rejects a requested flag or omits a requested trace fails the measurement. The harness does not substitute commands or suppress failures. Reports identify the exact binary by SHA-256 and its `version` response.

`specs/tooling/refcorpus.feature` binds SC-076–078 through `TestReferenceCorpusFeature`. These maintainer scenarios run with the package tests and are separate from the standalone release inventory.
