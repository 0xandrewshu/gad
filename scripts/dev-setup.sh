#!/usr/bin/env bash
# Sets up this checkout for work, after `make gad` (`make dev` and `make dev-local` run both): gives it
# its ports, and loads the plans its database doesn't have. Safe to run again.
#
# Usage: scripts/dev-setup.sh local|global [plans/<plan>.md ...]
#   With no plans named: every plans/*.md, or without any, every plan in the repo's plans repo (plans.repo).
#
#   local    the checkout's own database, .config/gad/gad.db, created if it's missing. A plan file git
#            has no changes in is left as it is.
#   global   the database every checkout shares. A plan named that's already there is pushed again, which
#            brings an older file up to date. A plan that isn't gets a new version in its title line.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd -P)
mode=$1
shift
named=$#
dir=plans
if [ "$named" -eq 0 ]; then
  shopt -s nullglob
  set -- plans/*.md
  if [ $# -eq 0 ]; then
    # No plans here: the plans repo has them, if the repo has one.
    dir=$(bin/gad config show --json | sed -n '/"plans.repo": {/,/}/s/.*"value": "\(.*\)".*/\1/p')
    if [ -n "$dir" ] && [ -d "$dir" ]; then
      set -- "$dir"/[0-9]*.md
    fi
  fi
fi

# Writes record who made them. Run by hand, that's a person; an agent's session is already set.
if [ -z "${GAD_SESSION:-}${CLAUDE_CODE_SESSION_ID:-}" ]; then export GAD_SESSION=human; fi

# Never load plans into the wrong database: GAD_DB or the config can point at the other kind.
db=${GAD_DB:-$(bin/gad config show --json | sed -n '/"db.path": {/,/}/s/.*"value": "\(.*\)".*/\1/p')}
[[ "$db" == /* ]] || db=$root/$db # a relative GAD_DB is from here, the root
own=$root/.config/gad/gad.db
if [ "$mode" = local ] && [ "$db" != "$own" ]; then
  echo "make dev-local: this checkout uses $db, not its own database." >&2
  echo "  Unset GAD_DB, or set path = \".config/gad/gad.db\" under [db] in .config/gad/config.toml." >&2
  echo "  To use the shared database: make dev" >&2
  exit 1
fi
if [ "$mode" = global ]; then
  if [[ "$db" == "$root"/* ]]; then
    echo "make dev: this checkout uses its own database, $db." >&2
    echo "  To use the shared one, take path out of [db] in .config/gad/config.toml (and unset GAD_DB)." >&2
    echo "  To load plans into its own: make dev-local" >&2
    exit 1
  fi
  # bin/gad refuses to create it too, but once for each plan.
  if [ ! -f "$db" ]; then
    echo "make dev: there's no $db yet, and only an installed gad may create it." >&2
    echo "  Store a first plan with the installed gad: GAD_DELEGATED=1 GAD_SESSION=human gad sync push plans/<plan>.md" >&2
    exit 1
  fi
fi

bin/wt ports >/dev/null
stored_plans=$(bin/gad plans list --all-repos) # stop now if gad can't use the database

loaded=0 there=0 failed=0
# A new database and plan files as git has them: load every plan at once, so blockers between plans stay
# linked whatever the order. If a plan is refused, nothing was saved, and the loop below loads the plans
# it can and reports the rest. Plans already stored aren't pushed again: that could rewrite their files.
if [ "$mode" = local ] && [ "$named" -eq 0 ] && [[ "$stored_plans" != *'"slug"'* ]] &&
  [ $# -gt 0 ] && [ -z "$(git -C "$dir" status --porcelain -- ':(glob)*.md')" ]; then
  rm -f "$dir"/.*.gad.base.json # from another database, as below
  code=0
  out=$(bin/gad sync push --all "$dir" --keep-version 2>&1) || code=$?
  if [ "$code" -eq 3 ]; then # every plan was saved, but not every file written: the output says what to run
    echo "$out" >&2
    exit 1
  elif [ "$code" -eq 0 ]; then
    loaded=$#
    set --
  fi
fi
for file in "$@"; do
  if [ ! -f "$file" ]; then
    echo "no plan file $file" >&2
    failed=$((failed + 1))
    continue
  fi
  id=$(sed -n 's/.*<!-- gad:plan:\([0-9a-f-]*\).*/\1/p' "$file" | head -1)
  stored=false
  if bin/gad plans get "${id:-$(basename "$file" .md)}" >/dev/null 2>&1; then stored=true; fi
  if $stored && { [ "$mode" = local ] || [ "$named" -eq 0 ]; }; then
    there=$((there + 1))
    continue
  fi
  # A base beside a plan this database doesn't have is from another one (the checkout changed
  # databases), and a push would refuse it. The file holds everything, edits included.
  $stored || rm -f "$(dirname "$file")/.$(basename "$file" .md).gad.base.json"
  push=(bin/gad sync push "$file")
  if [ "$mode" = local ] && git ls-files --error-unmatch "$file" >/dev/null 2>&1 && git diff --quiet HEAD -- "$file"; then
    push+=(--keep-version)
  fi
  # The warnings are about the plans' contents: shown only when a push fails.
  if ! out=$("${push[@]}" 2>&1); then
    echo "$out" >&2
    if $stored; then
      echo "  If you haven't edited the file, take the database's copy: bin/gad sync pull $id --discard" >&2
    fi
    failed=$((failed + 1))
  elif $stored; then
    echo "up to date: $file"
  else
    loaded=$((loaded + 1))
  fi
done

echo "bin/gad uses $db"
echo "  plans: $loaded loaded, $there already there$([ "$failed" -eq 0 ] || echo ", $failed failed (above)")"
echo "  see the page: bin/gad serve"
[ "$failed" -eq 0 ]
