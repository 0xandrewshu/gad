#!/usr/bin/env bash
# Checks that each goose migration's +goose Down undoes its Up, on a throwaway database. It applies
# the migrations one at a time and saves the schema after each. Then it steps back down one at a
# time: after each Down the schema must be the one from before that Up, and the Up after it must
# give the same schema again. (Applying them all, resetting and applying again passes a Down that
# does nothing, as long as an earlier Down drops the same tables.)
#
# Shared by the pre-push hook (utils/git_hooks/pre-push, when migrations change) and CI
# (make ci, every run). goose's version is GOOSE_VERSION in the Makefile, so both use the same.
#
# Usage: utils/checks/migration-check.sh [migrations dir]   (default go/internal/store/migrations)
set -euo pipefail
cd "$(dirname "$0")/../.."

GOOSE_VERSION=$(sed -n 's/^GOOSE_VERSION := //p' Makefile)
[[ -n $GOOSE_VERSION ]] || { echo "migration-check: no GOOSE_VERSION in the Makefile" >&2; exit 1; }
migrations=${1:-go/internal/store/migrations}

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
db=$dir/check.db

# Build goose once: go run would check the module cache on every step.
GOBIN=$dir go install "github.com/pressly/goose/v3/cmd/goose@$GOOSE_VERSION"
goose() { "$dir/goose" -dir "$migrations" sqlite3 "$db" "$@" >"$dir/goose.log" 2>&1 || { cat "$dir/goose.log" >&2; exit 1; }; }

# The schema as text: every table, index, view and trigger, without SQL comments and with
# whitespace and identifier quoting normalized, since ALTER TABLE rewrites the stored SQL and a Down
# may rebuild a table from an older CREATE. String literals ('a  b') are kept exactly. goose's own
# table and SQLite's internal ones (the literal prefix sqlite_) are left out.
schema() {
  python3 -I - "$db" <<'PY'
import re, sqlite3, sys

def normalize(sql):
    # Split into string literals, kept as they are, and the code between them, from which comments
    # go. A quote inside a comment ("the plan's id") doesn't start a literal.
    parts, code, i, n = [], [], 0, len(sql)
    while i < n:
        c = sql[i]
        if c == "'":
            j = i + 1
            while j < n and not (sql[j] == "'" and sql[j + 1:j + 2] != "'"):
                j += 2 if sql[j] == "'" else 1  # '' is an escaped quote
            parts.append(("code", "".join(code))); code = []
            parts.append(("lit", sql[i:j + 1])); i = j + 1
        elif sql.startswith("--", i):
            j = sql.find("\n", i); i = n if j < 0 else j; code.append(" ")
        elif sql.startswith("/*", i):
            j = sql.find("*/", i + 2); i = n if j < 0 else j + 2; code.append(" ")
        else:
            code.append(c); i += 1
    parts.append(("code", "".join(code)))
    out = []
    for kind, text in parts:
        if kind == "code":
            text = re.sub(r'["`\[\]]', '', text)
            text = re.sub(r'\s+', ' ', text)
            text = re.sub(r'\s*([(),])\s*', r'\1', text)
        out.append(text)
    return "".join(out).strip()

con = sqlite3.connect(sys.argv[1])
rows = con.execute(
    "SELECT type, name, sql FROM sqlite_master"
    " WHERE name NOT GLOB 'sqlite_*' AND name != 'goose_db_version' AND tbl_name != 'goose_db_version'"
    " ORDER BY type, name").fetchall()
for typ, name, sql in rows:
    print(typ, name, normalize(sql or ''))
PY
}

versions=()
for f in "$migrations"/[0-9]*.sql; do
  versions+=("$(basename "$f" | sed 's/_.*//')")
done
[[ ${#versions[@]} -gt 0 ]] || { echo "migration-check: no migrations in $migrations" >&2; exit 1; }

# Up, one at a time: before[i] is the schema before migration i, after[i] the one after it.
declare -a before after
for i in "${!versions[@]}"; do
  before[i]=$(schema)
  goose up-by-one
  after[i]=$(schema)
done

# Down and up again, from the newest.
failed=0
for ((i = ${#versions[@]} - 1; i >= 0; i--)); do
  v=${versions[i]}
  goose down
  if [[ $(schema) != "${before[i]}" ]]; then
    echo "migration-check: $v's Down doesn't undo its Up. Left over, or missing, after the Down:" >&2
    diff <(echo "${before[i]}") <(schema) | sed 's/^/  /' >&2 || true
    failed=1
  fi
  goose up-by-one
  if [[ $(schema) != "${after[i]}" ]]; then
    echo "migration-check: $v's Up after its Down gives a different schema than the first time:" >&2
    diff <(echo "${after[i]}") <(schema) | sed 's/^/  /' >&2 || true
    failed=1
  fi
  goose down
done
[[ $failed -eq 0 ]] || exit 1
goose up
echo "migration-check: ${#versions[@]} migrations: each Down undoes its Up, and each Up runs again after it"
