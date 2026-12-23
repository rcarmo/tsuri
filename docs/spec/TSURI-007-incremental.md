# TSURI-007 private `.tsuri` store, incremental preparation and local publication

Packages `state`, `build` and `publish` implement the single-writer local indexing and publication pipeline.

## Private `.tsuri` directory

`--state` must be disjoint from `--index-dir` and `--site` after symlink resolution and is serialised by `internal/dirlock` (`flock`) and confined by `os.Root`:

| File | Schema / Format | Purpose |
|---|---|---|
| `root.json` | `tsuri-state-3` | Committed lineage, revision, analyser, metadata config, live `Manifest` descriptor, `head_tag` and retained manifest list. |
| `ids.bin` | Binary registry | `Next` `uint32` counter and quarantined `(DocID, SourceKey, ReleasedRevision)` entries. |
| `records.bin` | `TSRC\x03\x01` (deflate) | Front-coded term dictionary + per-document `(SourceKey, DocID, URL, Profile, Fingerprint, FragmentDescriptor, FieldWords, Filters, Sorts, packedFieldKeys)`. |
| `candidate.json`, `candidate.ids.bin`, `candidate.records.bin`, `plan.json` | `tsuri-plan-3` | Prepared candidate state awaiting `publish`. |
| `staging/` | `.cbor.gz` files | Newly encoded public objects staged before linking into `--index-dir`. |
| `journal.json` | `tsuri-journal-3` | 3-state crash recovery journal (`prepared` → `objects-written` → `head-replaced`). |

Public `.cbor.gz` objects live once in `--index-dir` and are never duplicated inside `.tsuri`.

## Incremental preparation and clean-leaf reuse

1. `build.PrepareStream` streams changes one document at a time, applies last-wins per `SourceKey`, computes canonical content fingerprints and skips unchanged documents immediately. If nothing changed, `Plan.Unchanged` is true and zero files are written.
2. Changed documents are analysed across worker goroutines; `state.FieldKeyPacker` interns unique term keys into a pointer-free `packedFK` arena, streams `candidate.records.bin` to scratch and drops `FieldKeys` before term sorting.
3. On incremental updates (`parent != nil`), `mergeParentProfileTerms` and `tree.BuildSplicedStream` merge dirty term keys against the parent `Terms` tree in `--index-dir`, reusing clean parent `Entry` descriptors without reading or re-compressing unchanged leaves.
4. `tsuri check --deep` (`build.VerifyDeep`) rebuilds from `records.bin` and public leaves with `ReusePolicy = nil` (and re-indexes `--site`/`--records` when supplied) to verify byte-identical object and manifest digests.

## Local publication and crash recovery

`publish.Publish` acquires both `--state` and `--index-dir` locks:

1. Writes `journal.json` in phase `prepared`.
2. Links staged `objects/`, `manifests/` and `client/` files into `--index-dir` in bounded `4 MiB` batches via `internal/publicfs` (`fsync`ing files and directories) and verifies every reachable reference exists on disk; updates `journal.json` to `objects-written`.
3. Atomically renames `head.json` and `fsync`s `--index-dir`; updates `journal.json` to `head-replaced`, promotes `candidate.*` to `root.json` / `ids.bin` / `records.bin`, removes `staging/` and clears `journal.json`.
4. On crash recovery (`Settle` on next lock entry), if `head.json` on disk already matches `journal.HeadTag`, `Settle` finishes promotion idempotently; otherwise pre-switch candidates remain unpublished and `root.json` stays intact.
