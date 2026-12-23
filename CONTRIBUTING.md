# Contributing

Read [docs/SPEC.md](docs/SPEC.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) before changing contracts or code. Follow [.github/skills/technical-docs/SKILL.md](.github/skills/technical-docs/SKILL.md) for documentation, comments and commit messages.

## Change workflow

1. Update the numbered `TSURI-*` requirement in `docs/SPEC.md` or `docs/spec/` when observable behaviour changes.
2. Add or update the corresponding `SC-*` scenario in `specs/features/`, keep `specs/tsuri-traceability-seed.json` in sync (`make spec-check`), and include independently reviewed expected vectors.
3. Verify the test fails before the implementation change, then implement the change with focused unit, property or browser coverage.
4. Run `make check` during iteration. Run `make test-full` and `make check-browser` when touching storage, publication, query or client packages.
5. If WASM-imported Go packages or `client/src/*` changed, rebuild `make client` (TinyGo 0.45.0 on Go 1.27.5 + Binaryen 134) and commit `client/dist` separately from source changes.
6. On a clean committed working tree, run `make verify` to execute all standalone gates, record `RELEASE_REPORT` under `TSURI_TMP_ROOT` and validate release completeness with `cmd/release-check`.

Keep external consumer tests (`TSURI-011`, `SC-015`) in the consumer repository. Do not commit generated indexes, private `.tsuri` state, profiling captures, binaries or credentials.

## Review checklist

- `make check`, `make test-full`, `make check-browser` and `make verify` pass without skipped, pending or undefined scenarios.
- Incremental builds match `tsuri check --deep` full-rebuild digests, and no-op runs leave `head.json` untouched.
- Dependencies, generated stemmers and fixtures are recorded in [NOTICE](NOTICE) with their licences.
- `git diff --check` passes and each commit addresses one coherent change.
