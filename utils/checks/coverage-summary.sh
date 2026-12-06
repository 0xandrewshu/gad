#!/usr/bin/env bash
# Prints a markdown table of each package's statement coverage, from one or more go test
# -coverprofile files, with the total last. CI's test shards each write one; a block of code that
# appears in several counts once, as covered if any of them ran it. For information only: CI appends
# it to the run's summary, and nothing fails on it.
#
# Usage: utils/checks/coverage-summary.sh <cover.out> [<cover.out> ...]
#   make ci GO_TEST_FLAGS=-coverprofile=$PWD/tmp/cover.out && utils/checks/coverage-summary.sh tmp/cover.out
set -euo pipefail
[[ $# -gt 0 ]] || { echo "usage: utils/checks/coverage-summary.sh <cover.out> [<cover.out> ...]" >&2; exit 2; }
for f in "$@"; do
  [[ -s $f ]] || { echo "coverage-summary: no profile at $f" >&2; exit 1; }
done

# Each line after a file's "mode:" line is "<pkg>/<file>.go:<from>,<to> <statements> <count>".
awk '
  /^mode:/ { next }
  {
    stmts[$1] = $2
    if ($3 > 0) ran[$1] = 1
  }
  END {
    for (b in stmts) {
      file = substr(b, 1, index(b, ":") - 1)
      pkg = file; sub(/\/[^\/]*$/, "", pkg)
      all[pkg] += stmts[b]; total += stmts[b]
      if (b in ran) { hit[pkg] += stmts[b]; covered += stmts[b] }
    }
    print "### Test coverage"
    print ""
    print "| Package | Statements | Covered |"
    print "|---|---:|---:|"
    n = 0
    for (p in all) names[++n] = p
    for (i = 2; i <= n; i++) { # insertion sort: awk has no portable sort
      v = names[i]; j = i - 1
      while (j > 0 && names[j] > v) { names[j + 1] = names[j]; j-- }
      names[j + 1] = v
    }
    for (i = 1; i <= n; i++) {
      p = names[i]
      if (all[p] > 0) printf "| `%s` | %d | %.1f%% |\n", p, all[p], 100 * hit[p] / all[p]
      else printf "| `%s` | 0 | N/A |\n", p # only empty blocks
    }
    if (total > 0) printf "| **Total** | %d | **%.1f%%** |\n", total, 100 * covered / total
  }
' "$@"
