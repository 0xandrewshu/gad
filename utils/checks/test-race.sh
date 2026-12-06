#!/usr/bin/env bash
# go test -race for one shard of the Go packages, so CI can run the shards as parallel jobs
# (.github/workflows/check.yml). `make ci` runs every package at once instead.
#
#   utils/checks/test-race.sh <shard>    run one shard: cli-1, cli-2, cli-3, e2e, api or rest
#   utils/checks/test-race.sh --list     print the shard names, one per line
#
# cli is split by test name: the tests sorted, then dealt out in turn, so tests with the same
# prefix (TestCopy*, TestUndo*) land in different parts. Each shard gets go test's -timeout 20m
# (a later -timeout in the extra arguments wins). rest is every package no other shard
# names, so a new package is tested without changing this file. Extra arguments go to go test.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)/go"

shards=(cli-1 cli-2 cli-3 e2e api rest)
cli_parts=3

if [[ ${1:-} == --list ]]; then
  printf '%s\n' "${shards[@]}"
  exit 0
fi
shard=${1:?usage: utils/checks/test-race.sh <shard> [go test flags] (shards: ${shards[*]})}
shift

# One part of a package's top-level tests: every n-th, starting at the k-th (1-based).
tests_part() { # <package> <k> <n>
  go test -race -list '.*' "$1" | grep '^Test' | sort | awk -v k="$2" -v n="$3" 'NR % n == k % n'
}

case $shard in
  cli-[1-9])
    k=${shard#cli-}
    ((k <= cli_parts)) || { echo "test-race: no shard $shard (cli has $cli_parts parts)" >&2; exit 2; }
    names=$(tests_part ./cli "$k" "$cli_parts" | paste -sd '|' -)
    [[ -n $names ]] || { echo "test-race: $shard has no tests" >&2; exit 1; }
    exec go test -race -timeout 20m -run "^($names)\$" "$@" ./cli
    ;;
  e2e) exec go test -race -timeout 20m "$@" . ;;
  api) exec go test -race -timeout 20m "$@" ./api ;;
  rest)
    pkgs=$(go list ./... | grep -vxE 'gad|gad/cli|gad/api')
    # shellcheck disable=SC2086 # one package path per word
    exec go test -race -timeout 20m "$@" $pkgs
    ;;
  *)
    echo "test-race: no shard $shard (shards: ${shards[*]})" >&2
    exit 2
    ;;
esac
