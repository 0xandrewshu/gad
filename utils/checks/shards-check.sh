#!/usr/bin/env bash
# Fails unless the shard names on stdin, one per line, are those of test-shard.sh, in its order. A CI
# config that runs one job per shard pipes its list in, or a shard's tests would never run there.
#
# Usage: yq '.jobs.test.strategy.matrix.shard[]' .github/workflows/check.yml | utils/checks/shards-check.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

if ! diff <(utils/checks/test-shard.sh --list) -; then
  echo "shards-check: the CI config's shards (>) and utils/checks/test-shard.sh --list (<) differ" >&2
  exit 1
fi
