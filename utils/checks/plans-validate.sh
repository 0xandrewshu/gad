#!/usr/bin/env bash
# Every top-level dated plan in plans/ must convert, store and round-trip with this commit's gad, so a
# plan edit gad can't read (or a parser change that breaks a plan) fails CI. In memory: it writes no file
# in the repo and no database.
#
# gad's report (JSON) goes to <report>, or to stdout without one. Its stderr can quote plan text.
#
# Usage: utils/checks/plans-validate.sh [<report>]
set -euo pipefail
cd "$(dirname "$0")/../.."

if (($# > 1)); then
  echo "usage: utils/checks/plans-validate.sh [<report>]" >&2
  exit 2
fi
report=${1:-/dev/stdout}

shopt -s nullglob
plans=(plans/[0-9]*-*.md)
if ((${#plans[@]} == 0)); then
  echo "plans-validate: no plans in plans/: they're in gad's database." >&2
  exit 0
fi

bin=$(mktemp -d)
trap 'rm -rf "${bin:?}"' EXIT
go -C go build -o "$bin/gad" .
"$bin/gad" plans validate "${plans[@]}" >"$report"
