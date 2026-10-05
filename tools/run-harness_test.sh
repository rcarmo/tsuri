#!/usr/bin/env bash
# Lightweight lifecycle checks; only the outer harness owns this test fixture.
set -eu
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
if [ "${TSURI_HARNESS-}" != policy ]; then
    exec bash "$repo/tools/run-harness.sh" policy tests bash "$0"
fi
fixture="$TSURI_SCRATCH_DIR/suite"
export TSURI_TMP_ROOT="$fixture"
mkdir -p "$fixture/runs" "$fixture/cache"
printf keep > "$fixture/runs/report.json"
printf keep > "$fixture/cache/keep"
harness="$repo/tools/run-harness.sh"
pids=()
trap 'for pid in "${pids[@]}"; do kill -TERM -- "-$pid" 2>/dev/null || true; kill -TERM "$pid" 2>/dev/null || true; done' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
assert_clean() { [ ! -d "$fixture/build/harness-check-0" ] || fail 'scratch retained'; }
wait_file() {
    for ((i=0; i<100; i++)); do [ ! -s "$1" ] || return 0; sleep 0.02; done
    fail "missing readiness file $1"
}
# Success, failure and deterministic repeat reuse.
for iteration in 1 2; do
    bash "$harness" check build sh -c 'printf "%s" "$TSURI_SCRATCH_DIR"; touch "$TMPDIR/disposable"' > "$fixture/runs/path-$iteration"
    assert_clean
done
cmp "$fixture/runs/path-1" "$fixture/runs/path-2"
status=0
bash "$harness" check build sh -c 'touch "$TMPDIR/disposable"; exit 7' || status=$?
[ "$status" = 7 ] || fail 'failure status lost'
assert_clean
# TERM cancels descendants and cleans before releasing the slot.
bash "$harness" check build sh -c 'echo $$ > "$TSURI_TMP_ROOT/runs/term-ready"; sleep 60' &
wrapper=$!; pids+=("$wrapper")
wait_file "$fixture/runs/term-ready"
group=$(cat "$fixture/runs/term-ready"); pids+=("$group")
kill -TERM "$wrapper"
status=0; wait "$wrapper" || status=$?
[ "$status" = 143 ] || fail 'TERM status lost'
assert_clean
kill -0 -- "-$group" 2>/dev/null && fail 'TERM descendant survived'
# SIGKILL leaves scratch, but a still-live child keeps the lock.
bash "$harness" check build sh -c 'touch "$TMPDIR/disposable"; echo $$ > "$TSURI_TMP_ROOT/runs/kill-ready"; sleep 60' &
wrapper=$!; pids+=("$wrapper")
wait_file "$fixture/runs/kill-ready"
group=$(cat "$fixture/runs/kill-ready"); pids+=("$group")
kill -KILL "$wrapper"; wait "$wrapper" 2>/dev/null || true
[ -d "$fixture/build/harness-check-0" ] || fail 'SIGKILL fixture not retained'
bash "$harness" check build sh -c 'printf "%s" "$TSURI_SCRATCH_DIR"' > "$fixture/runs/concurrent-path"
grep -q 'harness-check-1$' "$fixture/runs/concurrent-path" || fail 'active scratch reclaimed'
status=0; TSURI_HARNESS_EXCLUSIVE=1 bash "$harness" check build true 2>/dev/null || status=$?
[ "$status" = 2 ] || fail 'exclusive writer admitted concurrently'
kill -TERM -- "-$group"
for ((i=0; i<100; i++)); do
    if flock -n "$fixture/runs/locks/check-0.lock" true; then break; fi
    sleep 0.02
done
[ "$i" -lt 100 ] || fail 'dead owner lock not released'
bash "$harness" check build sh -c '[ ! -e "$TMPDIR/disposable" ]; printf "%s" "$TSURI_SCRATCH_DIR"' > "$fixture/runs/stale-path"
cmp "$fixture/runs/path-1" "$fixture/runs/stale-path"
assert_clean
# Invalid names and scratch symlinks fail closed without deleting the target.
status=0; bash "$harness" '../escape' build true 2>/dev/null || status=$?
[ "$status" = 2 ] || fail 'invalid name admitted'
mkdir -p "$fixture/cache/target"
ln -s "$fixture/cache/target" "$fixture/build/harness-check-0"
status=0; bash "$harness" check build true 2>/dev/null || status=$?
[ "$status" = 2 ] || fail 'scratch symlink admitted'
[ -d "$fixture/cache/target" ] || fail 'symlink target deleted'
rm "$fixture/build/harness-check-0"
[ "$(cat "$fixture/runs/report.json")" = keep ] || fail 'report removed'
[ "$(cat "$fixture/cache/keep")" = keep ] || fail 'cache removed'
printf 'PASS: success/failure/TERM, repeat reuse, concurrent SIGKILL ownership, stale recovery, symlink rejection and evidence preservation\n'
