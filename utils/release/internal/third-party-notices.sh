#!/usr/bin/env bash
# Prints the licenses of the code that a released gad contains: Go's standard library, the Go modules it links on
# any platform it's released for, and the npm packages its web page is made from. Each archive holds the
# result, docs/THIRD_PARTY_NOTICES.txt, because those licenses ask for a copy in what's distributed.
#
# `make notices` writes the file, and CI runs this with --check. No versions are in it, so it changes only with a
# license or a dependency, not with each update.
#
# Needs ui/node_modules (make ui).
#
# Usage: utils/release/internal/third-party-notices.sh [--check]
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/../../.."

if [[ ${1:-} == --check ]]; then
  if ! diff -u docs/THIRD_PARTY_NOTICES.txt <("$0"); then
    echo "docs/THIRD_PARTY_NOTICES.txt is out of date. Fix: make notices" >&2
    exit 1
  fi
  echo "third-party-notices: ok"
  exit 0
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# notice <name> <dir>: keeps every license and notice file at the top of dir, each text once, with the names it's for.
notice() {
  local f key found=false
  for f in "$2"/*; do
    [[ -f $f ]] || continue
    case "$(basename "$f" | tr '[:upper:]' '[:lower:]')" in
      licen[sc]e* | copying* | copyright* | notice* | patents*) ;;
      *) continue ;;
    esac
    found=true
    tr -d '\r' <"$f" >"$work/text"
    key=$(git hash-object --no-filters "$work/text")
    [[ -f $work/$key.text ]] || echo "$key" >>"$work/order"
    mv "$work/text" "$work/$key.text"
    echo "$1" >>"$work/$key.names"
  done
  if ! $found; then
    echo "third-party-notices: $1 has no license file in $2" >&2
    exit 1
  fi
}

# GOWORK and GOFLAGS of the caller don't apply, as in a release.
export GOWORK=off GOFLAGS=
notice "Go standard library (go.dev)" "$(go -C go env GOROOT)"

modules=$(for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/} \
    go -C go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' .
done | sort -u)
while read -r name dir; do
  notice "$name" "$dir"
done <<<"$modules"

# Type declarations (@types, csstype) aren't in the page.
packages=$(cd ui && npm ls --omit=dev --all --parseable | sed -n 's#.*/node_modules/##p' |
  { grep -vE '^(@types/|csstype$)' || true; } | sort -u)
[[ -n $packages ]] || { echo "third-party-notices: no npm packages found: run make ui first" >&2; exit 1; }
while read -r name; do
  notice "$name (npm)" "ui/node_modules/$name"
done <<<"$packages"

# Copied in, not installed: shadcn/ui's CSS (ui/src/shadcn/) and its components (ui/src/components/ui/).
notice "shadcn/ui (copied into ui/src/shadcn and ui/src/components/ui)" ui/src/shadcn

echo "gad is under the MIT License (LICENSE). It contains the code below, under these licenses."
while read -r key; do
  printf '\n%s\n' "$(printf '=%.0s' {1..80})"
  uniq "$work/$key.names"
  printf '%s\n\n' "$(printf -- '-%.0s' {1..80})"
  cat "$work/$key.text"
  echo
done <"$work/order"
