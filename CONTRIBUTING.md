# Contributing

Read [docs/SPEC.md](docs/SPEC.md) before changing contracts or code. [docs/IMPLEMENTATION.md](docs/IMPLEMENTATION.md) has the phased rewrite plan; [AGENTS.md](AGENTS.md) contains agent workflow instructions.

## A complete change

1. Refine the numbered requirement and its concrete acceptance criteria.
2. Add reviewed Gherkin and independent fixture expectations.
3. Bind a driver and record a meaningful failing behavioural assertion.
4. Implement the behaviour with focused tests.
5. Run the same assertion green; record revision-linked evidence and update traceability.

Behaviour must follow the red-first sequence above. Until phase M9, kept analysis and extraction code may use explicitly labelled replays under the [regression-evidence decision](docs/decisions/inherited-regression-evidence.md); replays do not waive assertion completeness or release review.

Run `make check` for unit and integrity checks. `make verify` is the release gate and deliberately fails while acceptance suites are missing. A green unit suite is useful but does not satisfy unimplemented search scenarios. The seed checker only recognises scenario headers and tags; use a real Gherkin runner for executable acceptance.

Keep externally hosted application tests outside the standalone release gate. Public fixtures must be small, synthetic or appropriately licensed. Do not regenerate goldens merely to clear a test failure; review the semantic change, upstream version and licence first.

Use the Make targets, Go 1.27.1 or newer compatible patched release, `gofmt` and focused commits. Keep a clean checkout when capturing final evidence. Retain maintainer output under `<base>/tsuri/worktrees/<stable-key>/{build,tests,logs,runs}` and reproducible caches in its `cache/`; Make exports the owning tool cache variables. `WORKSPACE_TMP_BASE` overrides base selection; otherwise CI uses runner/inherited/system temp and local work uses usable `/workspace/tmp` or system temp. See `AGENTS.md` and `tools/workpaths.sh`. Keep unique runs beneath that scoped root. Existing active `.artifacts/` are preserved until consumers and provenance are checked, but new scratch must not use them. Check in compact reviewed evidence descriptions or publish CI artefacts with hashes and retention appropriate to the claim.

## Review checklist

- Requirement, scenario, driver and assertion IDs agree.
- Error and recovery cases are tested.
- Native/browser shared semantics have independent expected results.
- Undefined, skipped and pending acceptance steps cannot pass release verification.
- Documentation says what ran and what remains untested.
- Dependencies, generated code and fixtures include licence/provenance records.
- No secrets, private content, external replacement paths or generated databases are tracked.
- `git diff --check` passes; the commit describes one coherent change.
