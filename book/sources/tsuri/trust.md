# In-process and external trust boundaries

Status: **agreed**. Applies alongside [filesystem path and lock rules](../FILESYSTEM-TRUST.md).

Requirements: TSURI-005, TSURI-007, TSURI-010, TSURI-013.

## Decision

Bytes crossing an external or public reader boundary are untrusted and undergo full cryptographic, framing and schema validation. Values constructed inside the current indexing process or read from the locked private record cache are trusted after structural header checks, without redundant re-decoding or post-write read-backs.

| Boundary | Policy |
|---|---|
| Public readers (`search`, browser worker, `tsuri check`, `tsuri export`) | Untrusted. Enforce path allowlists, declared byte limits, SHA-256 over stored bytes, single-member gzip framing with exact decoded size, deterministic CBOR preflight, `[magic, major, minor, kind, payload]` identity, typed structural invariants and parent routing ranges/counts. |
| In-process object emission (`format.Encode`, `tree.Build`, `index`) | Trusted after `CheckRecord` + single deterministic CBOR encode + gzip. Callers never run `DecodeRecord` on bytes they just encoded or re-marshal entries to compare equality. |
| Local `--index-dir` writes (`internal/publicfs`, `publish`) | Trusted local filesystem under `internal/dirlock`. Missing digests are written to destination-local temporary files, `fsync`ed, linked into `objects/` or `manifests/`, and directory-`fsync`ed once per batch. Existing regular files with matching names are verified by stat/existence without rewriting or post-write read-back. |
| Private `.tsuri` record cache and ID registry (`state`, `build`) | Protected by `0700`/`0600` modes, `os.Root` containment and `internal/dirlock`. Decoders check magic, version, record lengths and checksums/bounds without storing duplicate `.cbor.gz` public objects or invoking `format.DecodeRecord`. |
| Clean-leaf reuse in `tree.Build` | When a cut `[Low..High, Count]` overlaps zero `dirtyKeys` and matches an entry in the parent generation whose object exists as a regular file of `StoredSize` bytes in `--index-dir`, `tree.Build` reuses that `Entry` without re-encoding or compressing the leaf. `tsuri check --deep` rebuilds every collection from scratch without clean-leaf reuse and verifies identical manifest and object digests. |
