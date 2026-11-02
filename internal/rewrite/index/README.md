# Collection assembly

`BuildTerms` assembles a field's terms and postings from assigned IDs and
analyser output. It uses the shared tree builder for both roles.

Surface dictionaries, runs, positions and document IDs are canonical and
input-order independent. The complete inline body stays inline at 4 KiB and
uses a contextual postings tree above it. Returned objects form the complete
terms/postings closure, unique and digest ordered. Caller analyses are never
mutated; cancelled or invalid inputs return no partial result.

Tests cover literal run/flag/delta expectations, duplicate occurrences, exact
4 KiB and one-byte-over boundaries, complete chunked closure verification,
real EN/PT analyses and maximum IDs, concurrent calls and a separate occurrence
map oracle with permutation fuzzing.

```sh
make test-focused TEST_PKGS=./internal/rewrite/index TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/index TEST_RUN=.
```

The staged SC-026 slice covers only field assembly, not generation/query
acceptance. Filters/member bodies, statistics, values, sorts, fragments,
manifest/head, generation assembly and `Output.Write` remain M4 work. Prepare,
private roots, bounded incremental edits/counters and dry runs belong to build.
