#!/usr/bin/env bash
# Prints "<base> <head>", the commits a CI run checks: from where <head> forked off <base>, up to <head>.
# Without <base>, origin/main: what a runner with only a branch push to go on wants. CI configs pass the
# range to size-check.sh and secrets-check.sh.
#
# Exits 3, printing nothing to stdout, when there's no usable base: no such commit (a force push), all
# zeros (a new branch), or no history in common.
#
# Usage: utils/checks/commit-range.sh <head> [<base>]
set -euo pipefail
cd "$(dirname "$0")/../.."

if (($# < 1 || $# > 2)); then
  echo "usage: utils/checks/commit-range.sh <head> [<base>]" >&2
  exit 2
fi
head=$1
from=${2-origin/main}

none() {
  echo "commit-range: no usable base: $1" >&2
  exit 3
}

head=$(git rev-parse --verify --quiet --end-of-options "$head^{commit}") || {
  echo "commit-range: no commit $1" >&2
  exit 2
}
[[ -n $from && ! $from =~ ^0+$ ]] || none "none given"
git rev-parse --verify --quiet --end-of-options "$from^{commit}" >/dev/null || none "$from isn't here"
base=$(git merge-base "$from" "$head") || none "$from and $head have no history in common"
echo "$base $head"
