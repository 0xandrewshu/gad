#!/usr/bin/env bash
# Builds gad for every platform it's released on, as <out-dir>/gad_<os>_<arch>.tar.gz plus
# checksums.txt (SHA-256). release.yml publishes the result, check.yml runs it on every PR, and
# install.sh downloads by these names.
#
# Each archive also has gad's license and those of the code it contains (make notices).
#
# The web page (make ui) must be built first: gad embeds it, and compiles without it.
#
# gad's SQLite driver is pure Go (modernc.org/sqlite), so every target builds without cgo.
#
# Usage: utils/release/internal/release-build.sh <version> <out-dir>
set -euo pipefail

if (($# != 2)); then
  echo "usage: utils/release/internal/release-build.sh <version> <out-dir>" >&2
  exit 2
fi
version=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root/go"

if [[ ! -f web/dist/index.html ]]; then
  echo "release-build: the web page isn't built (go/web/dist/index.html): run make ui" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

archives=()
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  echo "== $target"
  CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/} go build -trimpath \
    -ldflags "-s -w -X gad/cli.version=$version" -o "$work/gad" .
  archive=gad_${target/\//_}.tar.gz
  tar -czf "$out/$archive" -C "$work" gad -C "$root" LICENSE -C "$root/docs" THIRD_PARTY_NOTICES.txt
  archives+=("$archive")
done

cd "$out"
if command -v sha256sum >/dev/null; then sha256sum "${archives[@]}"; else shasum -a 256 "${archives[@]}"; fi >checksums.txt
cat checksums.txt
