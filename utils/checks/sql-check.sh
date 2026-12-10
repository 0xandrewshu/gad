#!/usr/bin/env bash
# Fails if Go code builds or runs SQL outside sqlc's generated queries.
#
#   1. No database/sql call (Exec, Query, QueryRow, Prepare, with or without Context) in non-test
#      Go code, except in go/internal/store/db/, which sqlc generates.
#   2. In go/internal/store/db/, every such call passes a named query constant, never a literal or
#      an expression.
#   3. No SQL keyword in a fmt.Sprintf/Sprint or string concatenation in non-test Go code.
#
# Allowed exceptions: the goose migration runner (a library, not our code) and the PRAGMA setup,
# which is a DSN parameter in go/internal/store/store.go, not a query. syscall.Exec runs a program, not SQL.
#
# Usage: utils/checks/sql-check.sh [dir]   (default: go/, the Go module)
set -euo pipefail
cd "${1:-$(dirname "$0")/../../go}"

calls='\.(Exec|Query|QueryRow|Prepare)(Context)?\('
status=0
report() { echo "sql-check: $1"; status=1; }

go_files() { find . -name '*.go' ! -name '*_test.go' ! -path './.git/*' "$@"; }

# 1. Calls outside the generated package.
while IFS= read -r hit; do
  report "database call outside go/internal/store/db: $hit"
done < <(go_files ! -path '*/internal/store/db/*' -print0 | xargs -0 grep -nE "$calls" | grep -v 'syscall\.Exec(' || true)

# 2. Generated calls must pass a constant: ctx, then an identifier, then "," or ")".
while IFS= read -r hit; do
  report "generated call without a named query: $hit"
done < <(go_files -path '*/internal/store/db/*' -print0 | xargs -0 grep -nE "$calls" |
  grep -vE "${calls}ctx, [A-Za-z_][A-Za-z0-9_]*[,)]" || true)

# 3. SQL built from strings.
sql='(SELECT|INSERT|UPDATE|DELETE|DROP|CREATE|ALTER|PRAGMA|WHERE)[[:space:]]'
while IFS= read -r hit; do
  report "SQL built from strings: $hit"
done < <(go_files ! -path '*/internal/store/db/*' -print0 |
  xargs -0 grep -nE "fmt\.Sprint[fl]?\(\"[^\"]*$sql|\"[^\"]*${sql}[^\"]*\" *\+|\+ *\"[^\"]*$sql" || true)

exit $status
