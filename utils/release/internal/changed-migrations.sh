#!/usr/bin/env bash
# Lists the database migrations that a build has changed since earlier prereleases shipped them: edited, deleted or
# renamed, not added. A machine that ran gad db migrate on such a prerelease keeps the old schema at that version
# number, so bin/release_cli.sh and bin/publish_release.sh warn before they release one. Runs in a git checkout whose
# object store has every commit named, and changes nothing.
#
# Usage: utils/release/internal/changed-migrations.sh <commit> [<tag>=<commit>]...
#   Prints a line "<tag> <M|D> <file>" for each migration file that <commit> edited (M) or deleted (D) since the
#   commit of that tag, and nothing when there's none. A renamed file shows as deleted.
set -euo pipefail

MIGRATIONS=go/internal/store/migrations

die() {
  echo "changed-migrations: $*" >&2
  exit 1
}

main() {
  (($# >= 1)) || die "usage: changed-migrations.sh <commit> [<tag>=<commit>]..."
  local commit=$1 pair tag from status file diff
  shift
  git rev-parse --verify --quiet "$commit^{commit}" >/dev/null || die "can't find the commit $commit"
  for pair in "$@"; do
    [[ $pair == ?*=?* ]] || die "want <tag>=<commit>, not $pair"
    tag=${pair%%=*}
    from=${pair#*=}
    git rev-parse --verify --quiet "$from^{commit}" >/dev/null || die "can't find the commit of $tag, $from"
    # Read first: a diff that fails must stop the release, not look like one that found nothing.
    diff=$(git diff --no-renames --name-status "$from" "$commit" -- "$MIGRATIONS") ||
      die "can't compare the migrations of $tag with $commit"
    while IFS=$'\t' read -r status file; do
      case $status in
        M | D) echo "$tag $status $file" ;;
      esac
    done <<<"$diff"
  done
}

main "$@"
