#!/usr/bin/env bash
# Applies every goose migration, undoes them all, and applies them again, on a throwaway
# database. Fails if any migration's +goose Down doesn't undo its Up cleanly enough for the
# next Up to run.
#
# Shared by the pre-push hook (utils/git_hooks/pre-push, when migrations change) and CI
# (make ci, every run). goose's version is GOOSE_VERSION in the Makefile, so both use the same.
#
# Usage: scripts/migration-check.sh
set -euo pipefail
cd "$(dirname "$0")/.."

GOOSE_VERSION=$(sed -n 's/^GOOSE_VERSION := //p' Makefile)
[[ -n $GOOSE_VERSION ]] || { echo "migration-check: no GOOSE_VERSION in the Makefile" >&2; exit 1; }

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

goose=(go run "github.com/pressly/goose/v3/cmd/goose@$GOOSE_VERSION"
  -dir go/internal/store/migrations sqlite3 "$dir/check.db")
"${goose[@]}" up
"${goose[@]}" reset
"${goose[@]}" up
