#!/usr/bin/env bash
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$root"
if [[ -z ${TSURI_SCRATCH_DIR:-} ]]; then
  exec bash tools/run-harness.sh cross-build build bash tools/cross-build.sh
fi
: "${TSURI_SCRATCH_DIR:?cross-build requires scoped harness storage}"
[[ $TSURI_SCRATCH_DIR = /* && -d $TSURI_SCRATCH_DIR && ! -L $TSURI_SCRATCH_DIR ]] || exit 2
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
  os=${target%/*}; arch=${target#*/}
  output="$TSURI_SCRATCH_DIR/tsuri-$os-$arch"
  [[ $os != windows ]] || output+=.exe
  printf 'Cross-compiling CLI %s (not platform execution)\n' "$target"
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 "${GO:-go}" build -race=false -trimpath -o "$output" ./cmd/tsuri
  [[ -s $output ]] || { printf 'Missing build output for %s\n' "$target" >&2; exit 1; }
done
