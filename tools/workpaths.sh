#!/bin/sh
# Maintainer-only portable scratch resolver. Capture input before redirecting it.
set -eu
repo=${1:-$(pwd -P)}
workspace=${2:-/workspace/tmp}
system=${3:-/tmp}
inherited=${TSURI_INHERITED_TMPDIR-${TMPDIR-}}
ci=false
for flag in "${CI-}" "${GITHUB_ACTIONS-}" "${GITLAB_CI-}"; do
  case "$flag" in ''|0|false|FALSE|False) ;; *) ci=true ;; esac
done
if [ -n "${WORKSPACE_TMP_BASE-}" ]; then
  base=$WORKSPACE_TMP_BASE
elif [ "$ci" = true ]; then
  base=${RUNNER_TEMP:-${inherited:-$system}}
elif { [ -d "$workspace" ] && [ -w "$workspace" ]; } || { [ ! -e "$workspace" ] && [ -d "$(dirname "$workspace")" ] && [ -w "$(dirname "$workspace")" ]; }; then
  base=$workspace
else
  base=${inherited:-$system}
fi
case "$base" in /*) ;; *) echo 'WORKSPACE_TMP_BASE/temp base must be absolute' >&2; exit 1 ;; esac
# POSIX cksum is stable across runs and does not depend on a Git branch name.
key=$(printf '%s' "$repo" | cksum | awk '{print $1}')
printf '%s/tsuri/worktrees/%s\n' "${base%/}" "$key"
