# state

Package `state` manages the private `.tsuri` directory (`Store`, `Locked`, `Registry`, `FieldKeyPacker`) under `internal/dirlock` (`flock`) and `os.Root` confinement.

- `root.json` and `candidate.json` (`tsuri-state-3`) store lineage, revision, analyser, metadata configuration, manifest descriptor, `head_tag` and retained manifest history.
- `ids.bin` (`Registry`) persists `Next` and quarantined `(DocID, SourceKey, ReleasedRevision)` tuples so deleted document IDs are never reused while referenced by a retained manifest (`SC-075`).
- `records.bin` (`TSRC\x03\x01`) stores front-coded vocabulary and per-document fingerprints, descriptors, field word counts, filters, sorts and varint-packed `FieldKeys` (`EncodeRecordsTo`, `DecodeRecordsLight`, `DecodeRecordsSelective`).
- `journal.json` (`tsuri-journal-3`) records the 3-state local publication state (`prepared` → `objects-written` → `head-replaced`) settled automatically on lock entry.
