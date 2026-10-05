#!/usr/bin/env bash
# Own one reusable scratch slot; never clean caches, reports or sibling slots.
set -eu
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
name=${1:?harness name required}; area=${2:?build or tests required}; shift 2
case "$name" in ''|*[!a-z0-9-]*) echo 'invalid harness name' >&2; exit 2;; esac
case "$area" in build|tests) ;; *) echo 'invalid harness area' >&2; exit 2;; esac
[ "$#" -gt 0 ] || exit 2
export TSURI_INHERITED_TMPDIR=${TSURI_INHERITED_TMPDIR-${TMPDIR-}}
root=${TSURI_TMP_ROOT:-$(sh "$repo/tools/workpaths.sh" "$repo")}
case "$root" in /*) ;; *) echo 'absolute work root required' >&2; exit 2;; esac
[ "$root" != / ] || exit 2
command -v flock >/dev/null
command -v setsid >/dev/null
locks="$root/runs/locks"
mkdir -p "$locks" "$root/$area"
for parent in "$root" "$root/runs" "$locks" "$root/$area"; do
    [ ! -L "$parent" ] || { echo 'symlink work directory rejected' >&2; exit 2; }
done
# Locks remain bounded and outside disposable trees. A dead owner releases flock.
for ((slot=0; slot<64; slot++)); do
    lock="$locks/$name-$slot.lock"
    [ ! -L "$lock" ] || { echo 'symlink lock rejected' >&2; exit 2; }
    exec 9>"$lock"
    if flock -n 9; then break; fi
    exec 9>&-
    [ "${TSURI_HARNESS_EXCLUSIVE-0}" != 1 ] || { echo 'exclusive harness busy' >&2; exit 2; }
done
[ "$slot" -lt 64 ] || { echo 'all harness slots busy' >&2; exit 2; }
scratch="$root/$area/harness-$name-$slot"
[ ! -L "$scratch" ] || { echo 'symlink scratch rejected' >&2; exit 2; }
# Reclaim only this locked slot, including leftovers after SIGKILL or host failure.
rm -rf -- "$scratch"
mkdir -p "$scratch/tmp" "$scratch/go"
export TSURI_TMP_ROOT="$root" TSURI_HARNESS="$name" TSURI_SCRATCH_DIR="$scratch"
export TMPDIR="$scratch/tmp" TMP="$scratch/tmp" TEMP="$scratch/tmp" GOTMPDIR="$scratch/go"
child=
cleanup() {
    status=$?
    trap - EXIT INT TERM HUP
    if [ -n "$child" ]; then
        kill -TERM -- "-$child" 2>/dev/null || true
        # Keep the slot locked until descendants have stopped using its files.
        for ((attempt=0; attempt<20; attempt++)); do
            kill -0 -- "-$child" 2>/dev/null || break
            sleep 0.1
        done
        kill -KILL -- "-$child" 2>/dev/null || true
        wait "$child" 2>/dev/null || true
    fi
    rm -rf -- "$scratch"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
# Descendants inherit the lock: a killed wrapper cannot expose active scratch.
setsid -- "$@" &
child=$!
status=0
wait "$child" || status=$?
exit "$status"
