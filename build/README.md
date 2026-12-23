# build

Package `build` normalises document changes, computes content fingerprints and prepares candidate Format Major 3 generations (`Prepare`, `PrepareStream`, `LoadSavedPlan`, `VerifyDeep`).

- Unchanged fingerprints in `.tsuri/records.bin` skip HTML extraction, word analysis and fragment encoding; an all-unchanged input short-circuits with zero writes.
- Changed documents stream through bounded worker goroutines; `state.FieldKeyPacker` interns unique term keys into a pointer-free byte arena and writes `candidate.records.bin` before external k-way term sorting (`109 MiB` peak RSS on `R10k`).
- Incremental updates merge dirty keys against the parent `Terms` and `Pages` trees in `--index-dir` via `tree.BuildSplicedStream`, reusing clean leaf descriptors without re-compression.
- `VerifyDeep` (`tsuri check --deep`) rebuilds from cached records without clean-leaf reuse and verifies byte-identical object and manifest digests.
