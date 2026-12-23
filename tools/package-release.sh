#!/usr/bin/env bash
# Build cross-platform CGO-free CLI release archives and SHA-256 checksums.
set -euo pipefail

version=${1:?version required (e.g. v0.1.0)}
outdir=${2:?output directory required}

rm -rf "$outdir"
mkdir -p "$outdir"

targets=(
  "linux amd64 tar.gz"
  "linux arm64 tar.gz"
  "darwin amd64 tar.gz"
  "darwin arm64 tar.gz"
  "windows amd64 zip"
)

for entry in "${targets[@]}"; do
  read -r goos goarch ext <<< "$entry"
  bin_name="tsuri"
  if [ "$goos" = "windows" ]; then
    bin_name="tsuri.exe"
  fi
  stem="tsuri-${version}-${goos}-${goarch}"
  stage="$outdir/$stem"
  mkdir -p "$stage"

  echo "Packaging $stem..."
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" GOFLAGS= \
    go build -trimpath -ldflags="-s -w -X main.version=${version}" \
    -o "$stage/$bin_name" ./cmd/tsuri

  cp LICENSE NOTICE README.md "$stage/"

  if [ "$ext" = "zip" ]; then
    (
      cd "$outdir"
      python3 -m zipfile -c "${stem}.zip" "$stem/$bin_name" "$stem/LICENSE" "$stem/NOTICE" "$stem/README.md"
    )
  else
    tar -C "$outdir" -czf "$outdir/${stem}.tar.gz" "$stem"
  fi
  rm -rf "$stage"
done

(
  cd "$outdir"
  sha256sum tsuri-* > checksums.txt
)
echo "Wrote release archives and checksums.txt in $outdir"
