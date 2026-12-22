#!/usr/bin/env bash
# Run a command inside an isolated child cgroup below the workspace memory limit.
set -u
name=${1:?cgroup name required}
shift
case "$name" in ''|*[!a-zA-Z0-9_-]*) echo "invalid cgroup name: $name" >&2; exit 2;; esac
[ "$#" -gt 0 ] || { echo "command required" >&2; exit 2; }

mem=${CG_MEM:-1024M}
gomem=${CG_GOMEM:-800MiB}
procs=${CG_PROCS:-2}
cg="/sys/fs/cgroup/system.slice/tsuri-$name-$$"
rc=143

if [ -d /sys/fs/cgroup/system.slice ] && sudo -n true 2>/dev/null; then
    sudo mkdir -p "$cg"
    printf '%s\n' "$mem" | sudo tee "$cg/memory.max" >/dev/null
    printf '0\n' | sudo tee "$cg/memory.swap.max" >/dev/null
    printf '0\n' | sudo tee "$cg/memory.oom.group" >/dev/null
    printf '512\n' | sudo tee "$cg/pids.max" >/dev/null
    finish() {
        echo 1 | sudo tee "$cg/cgroup.kill" >/dev/null 2>&1 || true
        sleep 0.05
        peak=$(cat "$cg/memory.peak" 2>/dev/null || echo 0)
        oom=$(awk '/^oom_kill / {print $2}' "$cg/memory.events" 2>/dev/null || echo 0)
        sudo rmdir "$cg" 2>/dev/null || true
        if [ -n "${CG_SUMMARY_FILE:-}" ]; then
            printf '{"exit_code":%d,"peak_bytes":%s,"oom_kills":%s}\n' "$rc" "${peak:-0}" "${oom:-0}" > "$CG_SUMMARY_FILE"
        fi
    }
    trap 'rc=143; finish; exit 143' TERM INT HUP
    (
        sudo sh -c "echo $BASHPID > '$cg/cgroup.procs'"
        export GOMAXPROCS="$procs" GOMEMLIMIT="$gomem" GOFLAGS="${GOFLAGS:--p=1}" GOGC="${GOGC:-100}" CGO_ENABLED=0
        exec "$@"
    ) &
    child=$!
    wait "$child"
    rc=$?
    trap - TERM INT HUP
    finish
    exit "$rc"
else
    export GOMAXPROCS="$procs" GOMEMLIMIT="$gomem" GOFLAGS="${GOFLAGS:--p=1}" GOGC="${GOGC:-100}" CGO_ENABLED=0
    "$@"
    rc=$?
    if [ -n "${CG_SUMMARY_FILE:-}" ]; then
        printf '{"exit_code":%d,"peak_bytes":0,"oom_kills":0}\n' "$rc" > "$CG_SUMMARY_FILE"
    fi
    exit "$rc"
fi
