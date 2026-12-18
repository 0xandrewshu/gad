#!/usr/bin/env bash
# Fails if a commit range adds or modifies a file over 100 KB (go/go.sum and docs/THIRD_PARTY_NOTICES.txt exempt: both are generated). CI runs it over a
# PR's commits, as the backstop for the pre-commit hook's `size` check, which checks staged files.
#
# Each file added, copied, modified or renamed between <base> and <head> is measured as it is at
# <head>. A plan that big is continued in a new plan with /plan-spinoff replace, not bypassed: an
# agent has to be able to read a plan whole.
#
# MAX_SIZE is the one limit: utils/git_hooks/pre-commit reads it from this file.
#
# Usage: utils/checks/size-check.sh <base> <head>
set -euo pipefail
cd "$(dirname "$0")/../.."

MAX_SIZE=102400 # 100 KB

if (($# != 2)); then
  echo "usage: utils/checks/size-check.sh <base> <head>" >&2
  exit 2
fi
base=$1 head=$2

# The file list goes through a temp file, not process substitution, so a failed git diff (an
# unknown base, say) stops the script under set -e instead of reading as an empty, passing range.
# NUL-delimited, so git doesn't quote unusual paths (such as non-ASCII names).
list=$(mktemp)
trap 'rm -f "$list"' EXIT
git diff --name-only -z --no-renames --diff-filter=ACMR "$base" "$head" >"$list"

big=() big_plan=false
while IFS= read -r -d '' f; do
  [[ $f == go/go.sum || $f == docs/THIRD_PARTY_NOTICES.txt ]] && continue
  size=$(git cat-file -s "$head:$f")
  if ((size > MAX_SIZE)); then
    big+=("$f ($((size / 1024)) KB)")
    [[ $f == plans/*.md ]] && big_plan=true
  fi
done <"$list"

if ((${#big[@]} == 0)); then
  echo "size-check: ok, no file over $((MAX_SIZE / 1024)) KB in $base..$head"
  exit 0
fi

echo "size-check: files over $((MAX_SIZE / 1024)) KB:"
printf '    %s\n' "${big[@]}"
if $big_plan; then
  echo "    A plan over 100 KB: continue it in a new plan with /plan-spinoff replace."
  echo "    Don't bypass this for plans: an agent has to be able to read a plan whole."
fi
echo "    Anything else: shrink or split it."
exit 1
