#!/usr/bin/env bash
# Checks the round trip on every plan in a directory, through `gad plans validate`.
#
#   utils/checks/corpus-check.sh <plans-dir>
#
# For each YYYY-MM-DD-*.md plan (other .md files, such as AGENTS.md, are skipped), it first adds
# the drafted "## Blockers" and "## Links" appendices to a plan that lacks them
# (go/internal/withdraft), as an agent would after convert exits 4: corpora such as the plans archive
# predate them. Then `gad plans validate` runs on the drafts, all stored in one in-memory
# database in file order, and does the rest: convert, create, get (the baseline), render,
# convert the render, update, get (must equal the baseline), render again (must be the same).
# See runValidatePlans in go/cli/validate.go.
#
# Prints one line per failure and a summary; exits 1 if anything failed. Needs jq.
set -euo pipefail

dir=${1:?usage: utils/checks/corpus-check.sh <plans-dir>}
repo=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/gad-corpus.XXXXXX")
trap 'rm -rf "$work"' EXIT

(cd "$repo/go" && go build -o "$work/gad" . && go build -o "$work/withdraft" ./internal/withdraft)

plans=0 failures=0
drafts=()
shopt -s nullglob
for f in "$dir"/[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]-*.md; do
  plans=$((plans + 1))
  slug=$(basename "$f" .md)
  if ! "$work/withdraft" "$f" >"$work/$slug.md" 2>"$work/d.err"; then
    echo "FAIL $slug: draft: $(head -3 "$work/d.err" | tr '\n' ' ')"
    failures=$((failures + 1))
    continue
  fi
  drafts+=("$work/$slug.md")
done

warnings=0
if ((${#drafts[@]})); then
  # Exit 1 (a plan failed) and 4 (one lacks its appendices) still print the report.
  "$work/gad" plans validate "${drafts[@]}" >"$work/v.json" 2>"$work/v.err" || true
  if [[ ! -s $work/v.json ]]; then
    echo "gad plans validate printed no report:" >&2
    cat "$work/v.err" >&2
    exit 1
  fi
  jq -r '.plans[] | select(.ok | not) | "FAIL \(.slug): \(.errors[0].step): \(.errors[0].message)"' "$work/v.json"
  failures=$((failures + $(jq '[.plans[] | select(.ok | not)] | length' "$work/v.json")))
  warnings=$(jq '[.plans[].warnings[]] | length' "$work/v.json")
fi

echo "$plans plans, $failures failures, $warnings warnings"
[ "$failures" -eq 0 ]
