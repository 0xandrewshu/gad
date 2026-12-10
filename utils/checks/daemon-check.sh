#!/usr/bin/env bash
# TestDaemonService on a Linux CI machine: the one test that make ci skips, since it adds a systemd
# service for the user it runs as. Lingering starts that user's systemd, which a runner doesn't have
# without a login.
#
# It changes the machine it runs on, so it's for CI only and needs sudo. Run the test itself to try it
# by hand (utils/git_hooks/README.md, "CI").
#
# Usage: utils/checks/daemon-check.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

if [[ ${CI:-} != true ]]; then
  echo "daemon-check: only for a CI machine (set CI=true): it turns on lingering for your user" >&2
  exit 2
fi

sudo loginctl enable-linger "$(id -un)"
XDG_RUNTIME_DIR="/run/user/$(id -u)"
export XDG_RUNTIME_DIR
timeout 30 sh -c 'until systemctl --user show-environment >/dev/null 2>&1; do sleep 0.5; done'
GAD_TEST_DAEMON=1 go -C go test -count=1 -v -run '^TestDaemonService$' .
