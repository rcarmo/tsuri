# Regression evidence for inherited behaviour

## Decision

On 31 October 2026, Rui approved using explicitly labelled regression replays for inherited code, while retaining red-first development for new changes. The approval answers this question:

> For inherited code, may acceptance use explicitly labelled regression replays, while retaining red-first requirements for new changes?

The inherited baseline is `e39c1d1af9538631fc7ed3d56b79fcb415bbd895`. This is a limited chronology exception for behaviour already present at that revision, not approval of a release, implementation, expected result or evidence bundle. Behaviour added or changed afterwards still requires a meaningful failing test before implementation, followed by the same test passing.

## Replay evidence

A regression replay establishes that an existing assertion detects a specified defect. It does not reconstruct an original development red. Each replay used for acceptance must:

- identify the inherited behaviour and its requirement, scenario and assertion IDs;
- be explicitly labelled `Regression replay` in the failed run's `note`, with a link or path to this decision;
- identify the full clean replay source revision, unmodified baseline and injected defect, preserving a reviewable source diff or equivalent Git objects;
- preserve the actual command, environment, fixture identities, failed assertions, step counts and execution log;
- fail because of the intended observable defect, not compilation, missing tools, invalid setup, no selected tests or undefined/pending steps;
- link to actual passing execution of the same assertions on the clean, unmodified candidate source.

A controlled fault-injection replay must not enter the release source or live deployment. A historical revision may serve as the replay when its identified defect exercises the same assertion; its actual identity and history must remain explicit. Existing archived evidence is not rewritten or relabelled as original development chronology. New records may cite the preserved runs, with their replay classification and provenance intact.

## Unchanged acceptance requirements

The exception changes only the permitted chronology evidence for inherited behaviour. Required assertions still come from the independent catalogue, and each needs actual execution evidence. Aggregate suite success must not be expanded into unobserved assertion results. A replay for one assertion does not establish sensitivity of every assertion in its scenario.

The existing evidence schema and meaningful-failure checks remain unchanged. Replay classification and source history require maintainer review; the JSON checker does not establish their truth. Final passing scenarios and all required suites must still belong to one clean release revision, with valid fixture and runtime identities, no failed/skipped/undefined/pending acceptance steps, and independent review. Release and deployment approvals remain separate.
