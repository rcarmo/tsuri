# Collection assembly

`BuildProfileTerms` assembles one profile-wide terms tree from assigned IDs and
field-labelled analyser output. Rows use `key + U+0000 + field`; posting chunks
retain field/key context. `BuildTerms` is the single-field wrapper.

Each posting owns its byte-sorted surface dictionary; no run index depends on
another document's surfaces. Dictionaries, runs, positions and document IDs are
canonical and input-order independent. The complete inline body stays inline
at 4 MiB and uses a contextual postings tree above it. Returned objects form the complete
terms/postings closure, unique and digest ordered. Caller analyses are never
mutated; cancelled or invalid inputs return no partial result.

`EditTerms` returns only newly reachable objects and replaced descriptors for
changed IDs, using their prior retrieval keys and replacement analyses. It
validates prior memberships and crosses the exact inline boundary without
scanning a complete posting body. Transition probes stop at the first
over-limit row; large document counts skip probing entirely.

`BuildFilters` assembles filters and member sets from assigned IDs. Repeated
values count once per document; empty sets contribute no row. Member bodies use
a 4 KiB inline limit and the shared tree builder. Context names and values
are non-empty UTF-8 without NUL, including empty-collection context names.
`EditFilters` applies changed documents' previous and replacement sets through
field-value and member-ID routes. Reordered or repeated set values preserve
identity; additions, releases and both inline transitions equal complete builds.
Terms and members share the same bounded inline probe.

`EditSorts` edits ID-routed typed rows and returns owned field roots plus exact
object additions/releases. It validates previous types and values. A field may
change type only when no unchanged holders remain; empty fields disappear.
Unchanged fields require no reads. Prepare applies statistics and values edits
directly through the shared tree editor, then combines all profile roots.

Tests cover literal run/flag/delta expectations, duplicate occurrences, exact
small structural inline boundaries, production-limit regression coverage, complete chunked closures,
real EN/PT analyses and maximum IDs, concurrent callers, and separate occurrence
and membership-map oracles with permutation fuzzing. A 10,000-document surface
change also checks distant chunk reuse and bounded one-row editing against a
full build.

```sh
make test-focused TEST_PKGS=./index TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./index TEST_RUN=.
```

`AnalyseDocument` derives body, title and selected metadata analyses, a public
fragment and a text-free contribution summary. A non-empty metadata title overrides
the supplied title; its terms weigh 48 and its text becomes the fragment title.
An empty override falls back and is omitted from fragment metadata. Selected
metadata terms weigh 24. The metadata selection reserves `title`. `BuildProfile` assembles
statistics, values, filters and typed sorts, with totals from statistics
aggregates. Body/title statistics include zero-length fields; absent metadata
has no statistics row.

`BuildGeneration` groups assigned documents by analysis profile and returns the
manifest, its encoded object, the complete public object closure and globally
ID-ordered contributions. IDs and URLs are unique across profiles; a live sort
field has one type. Empty generations contain only a manifest. The stored
manifest limit is 1 MiB, regardless of its decoded size. Ordered asset
descriptors are caller-supplied; assembly does not read asset files.

`NewOutput` validates and snapshots the complete public closure and declared
client asset bytes. It rejects private-role nodes, missing or surplus objects,
and mismatching assets. `Output.Write` is a single-writer local exporter:
immutable files and manifest first, atomic head replacement last. Existing
immutable bytes must match; an unchanged head keeps its file identity and
modification time. Rooted filesystem operations reject symlink entries; returned
errors clean up only the call's own temporary files. Fault tests cover initial
and subsequent writes, cancellation, retries and independent destinations.

Staged drivers establish assembly and local export only, not Prepare, query or
publication acceptance. Local export checks completeness, not an independent
source/row audit. Prepare orchestrates collection edits, private roots,
counters and dry runs in build.
