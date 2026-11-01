#!/bin/sh
set -eu
# Caller supplies a policy-scoped fixture root; never create ad-hoc system temp.
fixture=$1
repo=$(pwd -P)
mkdir -p "$fixture/workspace" "$fixture/runner" "$fixture/inherited" "$fixture/system" "$fixture/override"
suffix=/tsuri/worktrees/$(printf '%s' "$repo" | cksum | awk '{print $1}')
resolve() { env -u TSURI_INHERITED_TMPDIR -u WORKSPACE_TMP_BASE -u RUNNER_TEMP -u TMPDIR -u CI -u GITHUB_ACTIONS -u GITLAB_CI "$@" sh tools/workpaths.sh "$repo" "$fixture/workspace" "$fixture/system"; }
assert() { [ "$1" = "$2" ] || { printf 'got %s; want %s\n' "$1" "$2" >&2; exit 1; }; }
assert "$(resolve WORKSPACE_TMP_BASE="$fixture/override" CI=true RUNNER_TEMP="$fixture/runner")" "$fixture/override$suffix"
assert "$(resolve CI=true RUNNER_TEMP="$fixture/runner" TMPDIR="$fixture/inherited")" "$fixture/runner$suffix"
assert "$(resolve CI=true TMPDIR="$fixture/inherited")" "$fixture/inherited$suffix"
assert "$(resolve GITHUB_ACTIONS=true)" "$fixture/system$suffix"
for ci in '' 0 false; do assert "$(resolve CI="$ci")" "$fixture/workspace$suffix"; done
assert "$(resolve TSURI_INHERITED_TMPDIR="$fixture/inherited" TMPDIR="$fixture/runner" CI=true)" "$fixture/inherited$suffix"
# An absent workspace whose parent is absent falls back without creating it.
got=$(env -u TSURI_INHERITED_TMPDIR -u WORKSPACE_TMP_BASE -u RUNNER_TEMP -u TMPDIR -u CI -u GITHUB_ACTIONS -u GITLAB_CI sh tools/workpaths.sh "$repo" "$fixture/absent-parent/workspace" "$fixture/system")
assert "$got" "$fixture/system$suffix"
[ ! -e "$fixture/absent-parent" ]
for ci in '' 0 false; do
    got=$(env -u WORKSPACE_TMP_BASE -u RUNNER_TEMP -u GITHUB_ACTIONS -u GITLAB_CI CI="$ci" TSURI_INHERITED_TMPDIR="$fixture/inherited" TMPDIR="$fixture/runner" sh tools/workpaths.sh "$repo" "$fixture/absent-parent/workspace" "$fixture/system")
    assert "$got" "$fixture/inherited$suffix"
done
# An absent workspace must fall back even when its parent is writable.
for ci in '' 0 false; do
    got=$(env -u WORKSPACE_TMP_BASE -u RUNNER_TEMP -u GITHUB_ACTIONS -u GITLAB_CI CI="$ci" TSURI_INHERITED_TMPDIR="$fixture/inherited" TMPDIR="$fixture/runner" sh tools/workpaths.sh "$repo" "$fixture/absent-workspace" "$fixture/system")
    assert "$got" "$fixture/inherited$suffix"
done
got=$(env -u TSURI_INHERITED_TMPDIR -u WORKSPACE_TMP_BASE -u RUNNER_TEMP -u TMPDIR -u CI -u GITHUB_ACTIONS -u GITLAB_CI sh tools/workpaths.sh "$repo" "$fixture/absent-workspace" "$fixture/system")
assert "$got" "$fixture/system$suffix"
[ ! -e "$fixture/absent-workspace" ]
other=$(resolve WORKSPACE_TMP_BASE="$fixture/override")
assert "$other" "$fixture/override$suffix"
printf 'PASS: override, CI runner/inherited/system, false CI, absent workspace and TMPDIR snapshot\n'
