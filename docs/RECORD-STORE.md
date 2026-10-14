# Record-store operations

`record-update` prepares and publishes a field-enabled v5 generation in one
command. It uses a separate private store; legacy `prepare`, `publish`, `recover`
and `rollback` continue to use snapshot state and their existing journal.

## Create and update

```sh
tsuri record-update --state ./private-records --out ./public-search \
  --site ./site --lineage example --metadata description,summary
```

The state, output and site directories must be disjoint. Never serve private
state. The command requires exactly one of `--site DIR` and `--records FILE`.
Explicit records use the same upsert/remove JSON input as `prepare`. Unlike
`prepare --complete`, a record-tree site scan never infers removals. Send explicit
remove records for deleted pages.

Body and title are searchable automatically. `--metadata` is one comma-separated
list; metadata comes from `data-tsuri-meta` attributes. Filter and sort attributes
use the existing extraction rules. Reuse the same metadata selection and
partition flags on every invocation. Defaults are `--leaf-bytes 131072`,
`--docs-per-leaf 256` and `--fanout 16`. A changed configuration fails with a
migration-required error; no migration command exists yet.

`search`, `check`, `serve` and full `export` read the public v5 generation. CLI
`search` returns optional `fields` with names, local positions, excerpts and
UTF-16 highlights. Legacy body properties remain; title/metadata-only hits have
no fabricated body positions or highlights.

## Publication and recovery

Private objects are immutable `records/<digest>.json` files. `records-head` names
the committed private root; `generation/current` binds the public manifest and
head. Preparation carries an opaque, process-local verified-parent proof.

Publication checks the bound private parent and touched nodes, validates staging
paths/content hashes, writes immutable dependencies and manifest, verifies the
complete public closure, then conditionally switches `head.json` last. It commits
the private delta only after confirming the public head. A repeat update preserves
the public head. Matching empty heads are insufficient for a verified no-op.

An interruption leaves `record-publication.json` and blocks later updates:

```sh
tsuri record-update --state ./private-records --out ./public-search --recover
```

Recovery clears an unpublished intent only when the public/private parents still
agree. If the candidate is visible, it checks the persisted manifest/head binding,
verifies public closure, audits private records and reconciles the private head.
Foreign roots or inconsistent candidates fail and retain the journal. Do not
manually remove the journal or edit private records. Direct concurrent private
writers can still race with publication; final admission fails and recovery is
required. Use one coordinated publisher for this store/output pair.

## Cost and compatibility limits

### Measured update cost (not a performance budget)

These measurements are narrow data-structure evidence, not an end-to-end
latency or publication-cost guarantee:

| Operation and scope | Corpus | Nodes read | Nodes written |
|---|---:|---:|---:|
| One-key private record-tree edit (`SC-040`) | 1,000 | 6 | 6 |
| One-key private record-tree edit (`SC-040`) | 10,000 | 7 | 7 |
| Four-ID range from a common-term member tree | 1,000 | 13 | — |
| Four-ID range from a common-term member tree | 10,000 | 20 | — |

The first pair shows near-constant edit work for the private record-tree layer;
the range-read count grows modestly with tree depth. These are not measurements
of full record-generation preparation or publication, and do not cover no-op,
removal, or language-move end-to-end cost. No runtime or cost budget is agreed;
full-tree startup audit, full-closure publication verification, and all-member
filter updates remain explicit known costs. The operational private-record BDD
feature is explicitly `@seed-exempt` from the planning-only traceability seed;
its scenarios retain individual tags and executable receipts.

### Performance acceptance: deferred

Optimisation is paused. Functional correctness and safe publication are the
acceptance bar for this phase; no latency, throughput, or cost budget has been
agreed, so performance is deferred rather than accepted. Known non-local work:
startup audits the complete private tree, publication verifies the complete
public closure, and filter updates read all members of an affected value. Do not
interpret functional tests or the measurements below as a performance guarantee.

Manifest assembly inherits profile/field/sort declarations and refreshes changed
roots without enumerating field-stat buckets. It still serialises the compact
registry and refreshes profile columns. Staging may contain valid intermediate
objects outside the live closure. End-to-end bounded-cost acceptance has no
completed receipt.

Empty field-v5 generations are supported: removing the last document publishes
an empty profile registry, search returns no results, and `search.Verify` accepts
the generation. Legacy stable-ID migration remains unsupported. To change corpus
configuration or migrate legacy data, rebuild into a new empty private store and
publish to a separate output directory; do not reuse the old store or output as
a migration target. For example:

```sh
tsuri record-update --state ./private-records-v2 --out ./public-search-v2 \
  --site ./site --lineage example --metadata description,summary
```

After validating the new generation, switch the serving configuration to the
new output directory. Keep the previous store/output intact for rollback. There
is no in-place migration command. Legacy rollback/retention journals do not
manage the record-store private head; do not use them to roll back a record
publication. No record-specific rollback or retention workflow exists. Public
files use the same reader format, but the body-only LAN prototype has not been
redeployed with this pipeline.

See [TSURI-007](spec/TSURI-007-incremental.md) for the incremental requirements and
[implementation status](IMPLEMENTATION.md) for tests and release gaps.

## Browser preview bundle

`record-update` now includes embedded browser assets. The manifest lists their
content-addressed references and the head identifies the verified entry, so
`serve` can open the normal interactive preview. Library callers can supply
`WithClient` to `PrepareRecordGeneration`; omitting it retains an existing bundle.
Changing only the bundle creates a new generation. Client staging is restricted
to hash/size-matching references from the candidate manifest.

The isolated Chromium fixture tests normal bootstrap, EN title/PT metadata
rendering, links and Load more, plus API phrase/filter/sort/paging checks. It uses
the current generated client and has no clean-source release receipt. The LAN
prototype has not been redeployed.
