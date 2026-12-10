#!/usr/bin/env bash
# govulncheck over the Go module: fails on vulnerabilities in code paths gad actually calls, except the
# accepted IDs in ALLOWED. Its version is pinned, and `go run` checks it against the Go checksum database.
#
# Usage: utils/checks/vuln-check.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

GOVULNCHECK_VERSION=v1.10.0
# Accepted IDs, separated by spaces, with one comment line each saying why:
#   (none)
ALLOWED=""

work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT

go -C go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" -format json ./... >"$work/out.json"
# JSON mode always exits 0. A finding is reachable when its trace names a function (package- and
# module-level findings don't fail).
jq -rs --arg allowed "$ALLOWED" '
  (map(.osv // empty | {(.id): .summary}) | add // {}) as $summary
  | map(.finding // empty | select(.trace[0].function) | .osv) | unique[]
  | if IN($allowed | split(" ")[]) then "allowed\t\(.)" else "blocking\t\(.)\t\($summary[.])" end
' "$work/out.json" >"$work/found.tsv"
cat "$work/found.tsv"
if grep -q '^blocking' "$work/found.tsv"; then
  echo "vuln-check: reachable vulnerabilities found; see https://pkg.go.dev/vuln/<ID>"
  exit 1
fi
echo "vuln-check: ok"
