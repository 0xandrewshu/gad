#!/usr/bin/env bash
# gitleaks over the commits of a range, with .gitleaks.toml: CI's backstop for the hooks' secret scans.
# --diff-merges=separate also scans merge commits' diffs, as the pre-push hook does.
#
# Exits 1 on a leak, and 2 when gitleaks itself fails (for example a bad .gitleaks.toml).
#
# Usage: utils/checks/secrets-check.sh <base> <head>
set -uo pipefail
cd "$(dirname "$0")/../.." || exit 2

if (($# != 2)); then
  echo "usage: utils/checks/secrets-check.sh <base> <head>" >&2
  exit 2
fi

# gitleaks reports a range git can't read as no leaks, so check the two commits first.
for c in "$1" "$2"; do
  git rev-parse --verify --quiet --end-of-options "$c^{commit}" >/dev/null || {
    echo "secrets-check: no commit $c" >&2
    exit 2
  }
done

# Leaks exit 3, so they aren't mistaken for any other failure.
gitleaks git --no-banner --redact --verbose --no-color --log-level error \
  --config .gitleaks.toml --exit-code 3 \
  --log-opts="--diff-merges=separate $1..$2" .
case $? in
  0) echo "secrets-check: ok, no leaks in $1..$2" ;;
  3) exit 1 ;;
  *) exit 2 ;;
esac
