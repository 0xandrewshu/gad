#!/usr/bin/env bash
# Takes this repo's private text out of an exported copy of it, before that copy is published: each block of
# AGENTS.md from a line `<!-- private -->` to a line `<!-- /private -->`, both included. Runs anywhere, and changes
# only the directory given. It refuses a git checkout, so it can't change your working tree.
#
# It removes nothing, and fails, when a marker is broken: a block left open, one inside another, a closing line with
# no opening one, a marker that isn't a line of its own, or a marker in any other file than AGENTS.md (this script
# and its test name the markers, and are let through).
#
# Usage: utils/release/internal/strip-private.sh <exported-dir> [--yes]
#   without --yes, it only says what it would remove.
set -euo pipefail

OPEN='<!-- private -->'
CLOSE='<!-- /private -->'
# The two files that name the markers on purpose.
SELF=utils/release/internal/strip-private.sh
TEST=go/internal/release/strip_private_test.go

die() {
  echo "strip-private: $*" >&2
  exit 1
}

[[ $# -ge 1 && $# -le 2 && ($# -eq 1 || $2 == --yes) ]] || die "usage: strip-private.sh <exported-dir> [--yes]"
dir=${1%/}
[[ -f $dir/AGENTS.md ]] || die "$dir has no AGENTS.md"
[[ ! -e $dir/.git ]] || die "$dir is a git checkout: give an exported copy (git archive)"

# A marker anywhere but AGENTS.md is a mistake: it would be published as it is.
others=$(grep -rlF -e '<!-- private' -e '<!-- /private' "$dir" |
  sed "s#^$dir/##" | grep -vxF -e AGENTS.md -e "$SELF" -e "$TEST" || true)
[[ -z $others ]] || die "a private marker is outside AGENTS.md, in: $(paste -sd' ' <<<"$others")"

# strip prints AGENTS.md without its private blocks, and on stderr what it took out. It fails, naming the line, on a
# broken marker.
strip() {
  awk -v opening="$OPEN" -v closing="$CLOSE" '
    function fail(msg) { printf "strip-private: AGENTS.md line %d: %s\n", NR, msg > "/dev/stderr"; bad = 1; exit 1 }
    $0 == opening { if (inside) fail("a block opens inside another"); inside = 1; start = NR; blocks++; next }
    $0 == closing { if (!inside) fail("a block closes that never opened"); inside = 0; removed += NR - start + 1; next }
    index($0, "<!-- private") || index($0, "<!-- /private") { fail("a private marker that is not a line of its own") }
    inside { next }
    { print }
    END {
      if (bad) exit 1
      if (inside) { printf "strip-private: AGENTS.md line %d: a block opens and never closes\n", start > "/dev/stderr"; exit 1 }
      printf "remove %d private block(s), %d line(s), from AGENTS.md\n", blocks, removed > "/dev/stderr"
    }' "$dir/AGENTS.md"
}

stripped=$(strip) || exit 1
if [[ ${2:-} != --yes ]]; then
  echo "preview only: add --yes to remove"
  exit 0
fi
printf '%s\n' "$stripped" >"$dir/AGENTS.md"
