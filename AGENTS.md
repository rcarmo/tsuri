# Repository guide for agents

Tsuri is a standalone Go indexing library, CLI and WebAssembly browser search engine (`github.com/rcarmo/tsuri`, Format Major 3). Read the relevant contract before editing.

## Reference map

| Topic | Source |
|---|---|
| Architecture, layout and dependencies | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) |
| CLI, browser and Go embedding guides | [docs/CLI.md](docs/CLI.md), [docs/BROWSER.md](docs/BROWSER.md), [docs/GO-API.md](docs/GO-API.md) |
| Normative requirements | [docs/SPEC.md](docs/SPEC.md), [docs/spec/README.md](docs/spec/README.md) |
| Ratified layout, runtime, trust and resource budgets | [docs/decisions/README.md](docs/decisions/README.md) |
| Gherkin scenarios and traceability seed | [specs/README.md](specs/README.md), [specs/tsuri-traceability-seed.json](specs/tsuri-traceability-seed.json) |
| Contribution rules and test harnesses | [CONTRIBUTING.md](CONTRIBUTING.md), [tests/README.md](tests/README.md) |
| Documentation and commit style | [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) |
| Upstream licences and provenance | [NOTICE](NOTICE), [testdata/README.md](testdata/README.md) |

## Gates and commands

Run commands through `Makefile` targets so caches and scratch stay inside `TSURI_TMP_ROOT` (`<base>/tsuri/worktrees/<cksum>/` via `tools/workpaths.sh`). Hold `CGO_ENABLED=0`, `GOMAXPROCS=2` and `GOFLAGS=-p=1` constant on resource-bounded runs.

```sh
make check          # fmt check, go vet, spec-check, harness tests and -short unit tests (< 3 min)
make test-full      # full property, fault-injection and corpus tests package by package
make check-browser  # client provenance + Chromium, Firefox and WebKit suites
make bdd            # standalone Godog scenarios (use BDD_TAGS=@SC-083 for a single scenario)
make fuzz           # bounded format and analysis fuzzing
make bench-build    # isolated 1 GiB cgroup build/update/query benchmark (BENCH_PROFILE=r1k|r5k|r10k)
make client         # rebuild client/dist with TinyGo 0.45.0 (Go 1.27.5) and Binaryen 134
make verify         # clean-tree release gate: executes all suites, writes RELEASE_REPORT and runs release-check
```

## Engineering invariants

- Keep `search` and `client/go-core` free of `net/http`, `crypto/tls`, `regexp`, `encoding/json`, HTML parsers and third-party CBOR/Unicode libraries (`TestCoreHasNoHTTP`).
- Maintain a single writer and a single format (`format.Major = 3`). Reject unsupported format majors explicitly; do not add legacy shims or Asyncify/JSPI fallbacks.
- Require explicit `--index-dir` / `Options.IndexDir` and `--state` paths with no defaults; reject overlapping source, state, index and export directories.
- Validate untrusted disk and network bytes on entry (`docs/decisions/trust-boundary.md`); trust in-process encodes and digest-addressed private cache entries without re-decoding. Never mutate a library caller's `GOGC` or `GOMEMLIMIT`.
- Keep manifests free of tombstones and quarantine released document IDs across retained generations (`state.Registry`). Incremental updates must remain digest-identical to an uncached full rebuild (`tsuri check --deep`).
- Commit source changes and regenerated `client/dist` assets in separate commits as `Rui Carmo <392683+rcarmo@users.noreply.github.com>`. Pull with `git pull --no-rebase`. Follow [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) for all prose and commit messages.
