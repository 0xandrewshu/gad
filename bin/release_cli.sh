#!/usr/bin/env bash
# Cuts a gad release: tags the tip of origin/main (or of --branch, for a dev build) and pushes the
# tag once you confirm (or pass --yes), which starts release.yml. It returns then; with --wait it
# watches release.yml build and publish the release. See docs/releasing.md.
#
# It never touches your working tree, branches or local tags, so it runs from any checkout. Needs
# `gh`, logged in, and `timeout` (on macOS, from coreutils): every network call is bounded, so a hung one fails
# with a message instead of waiting for ever.
#
# Usage: bin/release_cli.sh [--publish-version vX.Y.Z] [--branch name] [--yes] [--allow-migration-change] [--wait]
#   --publish-version  the version to release, higher than the last. Asks for it if you leave it out;
#                      a bare vX.Y.Z works too. vX.Y.Z-alpha.N is a prerelease, as are -beta.N, -rc.N
#                      and -dev.N (an internal build): no machine updates to one by itself.
#   --branch           for a -dev.N version: the branch to build, merged or not, as it is on origin
#                      (default: main).
#   --yes              publish without asking, for running headless. Needs the version.
#   --allow-migration-change
#                      with --yes, publish a prerelease that changes a database migration an earlier prerelease of the
#                      same version shipped. Without --yes, it asks instead.
#   --wait             watch the release until it's published.
set -euo pipefail

# As release.yml checks them, and gad reads them (versionRe in go/internal/release/release.go): a number has at
# most 9 digits.
NUMBERS='v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})'
RELEASE_PATTERN="^$NUMBERS\$"
VERSION_PATTERN="^$NUMBERS(-(dev|alpha|beta|rc)\.[1-9][0-9]{0,8})?\$"
VERSION_HELP='vX.Y.Z, or vX.Y.Z-alpha.N (or beta, rc, dev): numbers without leading zeros, and N from 1'
NET_TIMEOUT=${RELEASE_NET_TIMEOUT:-300}       # seconds for each fetch, push or GitHub query, as bin/publish_release.sh
WATCH_TIMEOUT=${RELEASE_WATCH_TIMEOUT:-3600}  # seconds to watch the release run build and publish (--wait)

die() {
  echo "release: $*" >&2
  exit 1
}

# net <seconds> <command...>: a network call, bounded in time; on a timeout it says which call it was. Git can't
# prompt for a password here (timeout runs it in the background, where a prompt would hang until the limit), so it
# fails at once: use a credential helper or an SSH agent.
net() {
  local limit=$1 code=0
  shift
  GIT_TERMINAL_PROMPT=0 timeout "$limit" "$@" || code=$?
  ((code != 124)) || echo "release: gave up after ${limit}s: $*" >&2
  return "$code"
}

# highest: the highest of the vX.Y.Z lines on stdin, or nothing. Other lines are ignored.
highest() {
  { grep -E "$RELEASE_PATTERN" || true; } | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | sed -n '$s/^/v/p'
}

# highest_prerelease <vX.Y.Z> <stages>: the highest prerelease of that version on stdin whose stage is
# in <stages>, such as 'alpha|beta|rc' (which sort in that order), or nothing.
highest_prerelease() {
  { grep -E "^${1//./\\.}-($2)\.[1-9][0-9]*$" || true; } | LC_ALL=C sort -t. -k3,3 -k4,4n | sed -n '$p'
}

# next_minor <vX.Y.Z>
next_minor() {
  local major minor
  IFS=. read -r major minor _ <<<"${1#v}"
  echo "v$major.$((minor + 1)).0"
}

# tag_commit <tag>: the commit of origin's tag, fetched. It isn't read from FETCH_HEAD, which another fetch in
# this checkout can replace.
tag_commit() {
  local object
  object=$(net "$NET_TIMEOUT" git ls-remote --tags --refs origin "refs/tags/$1") || die "can't list $1 on origin"
  object=$(cut -f1 <<<"$object")
  [[ -n $object ]] || die "can't find $1 on origin"
  net "$NET_TIMEOUT" git fetch --quiet --no-tags origin "refs/tags/$1" || die "can't fetch $1 from origin"
  git rev-parse --verify --quiet "$object^{commit}" || die "can't read the commit of $1"
}

# check_run <branch> <sha>: the check.yml run on <sha> in <branch>, as "status conclusion url", or nothing: one that
# passed if there's any, else the newest. A run still going, such as a scheduled one, doesn't hide one that passed.
# Fails when GitHub can't be asked: a $(...) doesn't stop at a failure, so each query returns its own.
check_run() {
  local run
  run=$(net "$NET_TIMEOUT" gh run list --workflow check.yml --branch "$1" --commit "$2" --status success --limit 1 \
    --json status,conclusion,url --jq '.[] | "\(.status) \(.conclusion) \(.url)"') || return
  [[ -n $run ]] || run=$(net "$NET_TIMEOUT" gh run list --workflow check.yml --branch "$1" --commit "$2" --limit 1 \
    --json status,conclusion,url --jq '.[] | "\(.status) \(.conclusion) \(.url)"') || return
  echo "$run"
}

# pr_check <sha>: the check.yml run of the PR merged as <sha>, as "status conclusion url", or
# nothing. A PR's run tests its head merged into main as main is then, so it counts only if it was
# created after <sha>'s parent was: otherwise it tested an older main.
pr_check() {
  local head since
  head=$(net "$NET_TIMEOUT" gh api "repos/{owner}/{repo}/commits/$1/pulls" \
    --jq ".[] | select(.merge_commit_sha == \"$1\" and .merged_at != null) | .head.sha") || return
  [[ -n $head ]] || return 0
  since=$(git show -s --format=%ct "$1^")
  net "$NET_TIMEOUT" gh run list --workflow check.yml --event pull_request --commit "$head" --limit 1 \
    --json status,conclusion,url,createdAt \
    --jq ".[] | select((.createdAt | fromdate) > $since) | \"\(.status) \(.conclusion) \(.url)\""
}

# changed_migrations <version> <sha> <tags>: the migrations that <sha> changed since the earlier prereleases of
# <version>'s vX.Y.Z on origin, as changed-migrations.sh lists them, or nothing.
changed_migrations() {
  local version=$1 sha=$2 tags=$3 base=${1%%-*} tag pairs=()
  while read -r tag; do
    [[ -z $tag || $tag == "$version" ]] || pairs+=("$tag=$(tag_commit "$tag")")
  done < <({ grep -E "^${base//./\\.}-(dev|alpha|beta|rc)\.[1-9][0-9]*$" || true; } <<<"$tags")
  ((${#pairs[@]} == 0)) || utils/release/internal/changed-migrations.sh "$sha" "${pairs[@]}"
}

# release_run <tag> <sha>: the ID of the tag's release.yml run, or nothing if it hasn't started.
release_run() {
  net "$NET_TIMEOUT" gh run list --workflow release.yml --event push --branch "$1" --commit "$2" --limit 1 \
    --json databaseId --jq '.[].databaseId'
}

usage() {
  echo "usage: bin/release_cli.sh [--publish-version vX.Y.Z[-alpha.N]] [--branch name] [--yes] [--allow-migration-change] [--wait]" >&2
  exit 2
}

main() {
  local public here sha tags latest suggested base stage stages last since commits commit version='' branch=main ci reply run='' wait=false yes=false
  local allow=false changed line
  while (($#)); do
    case $1 in
      --wait) wait=true ;;
      --yes) yes=true ;;
      --allow-migration-change) allow=true ;;
      --branch | --branch=*)
        if [[ $1 == --branch ]]; then
          shift
          (($#)) || usage
        fi
        branch=${1#--branch=}
        [[ -n $branch ]] || usage
        ;;
      --publish-version | --publish-version=* | v*)
        [[ -z $version ]] || usage
        if [[ $1 == --publish-version ]]; then
          shift
          (($#)) || usage
        fi
        version=${1#--publish-version=}
        [[ -n $version ]] || usage
        [[ $version =~ $VERSION_PATTERN ]] ||
          die "$version isn't $VERSION_HELP"
        ;;
      *) usage ;;
    esac
    shift
  done
  if $yes && [[ -z $version ]]; then die "--yes needs --publish-version vX.Y.Z"; fi
  cd "$(dirname "${BASH_SOURCE[0]}")/.."
  command -v gh >/dev/null || die "needs the GitHub CLI, gh"
  command -v timeout >/dev/null || die "needs timeout, to bound each network call (on macOS: brew install coreutils)"
  # Every gh call below uses the repo the tag is pushed to, not gh's default, which can differ.
  GH_REPO=$(git remote get-url --push origin)
  export GH_REPO

  net "$NET_TIMEOUT" git fetch --quiet --no-tags origin "+refs/heads/$branch:refs/remotes/origin/$branch" ||
    die "can't fetch $branch from origin. Is it pushed?"
  sha=$(git rev-parse "refs/remotes/origin/$branch")

  # The remote's tags, not the local ones, which can be stale or never pushed.
  tags=$(net "$NET_TIMEOUT" git ls-remote --tags --refs origin) || die "can't list the tags on origin"
  tags=$(cut -d/ -f3- <<<"$tags")
  latest=$(highest <<<"$tags")
  if [[ -n $latest ]]; then suggested=$(next_minor "$latest"); else suggested=v0.1.0; fi

  echo "Latest release tag: ${latest:-none}"
  if [[ -z $version ]]; then
    read -r -p "New version [$suggested]: " version || die "no version given"
    version=${version:-$suggested}
    version=v${version#v}
    [[ $version =~ $VERSION_PATTERN ]] || die "$version isn't $VERSION_HELP"
  fi
  # Every installed gad updates to a plain vX.Y.Z of the repo that release.go names, so that's the only repo
  # one is cut in. In another, such as the private repo releases are copied from, only prereleases are.
  if [[ $version =~ $RELEASE_PATTERN ]]; then
    public=$(sed -nE 's/^[[:space:]]*repo[[:space:]]*= "([^"]+)"$/\1/p' go/internal/release/release.go)
    here=$(sed -nE 's#^(https://github\.com/|git@github\.com:|ssh://git@github\.com/)([^/]+/[^/]+)$#\2#p' <<<"${GH_REPO%.git}")
    # tr, not ${x,,}: macOS's /bin/bash is 3.2.
    [[ -n $public && $(tr '[:upper:]' '[:lower:]' <<<"$here") == "$(tr '[:upper:]' '[:lower:]' <<<"$public")" ]] ||
      die "$version is a public release, and origin is ${here:-$GH_REPO}, not $public. Copy it there first
(bin/publish_release.sh, docs/releasing.md) and cut it in a clone of $public. Here, cut a prerelease, such as $version-rc.1"
  fi
  [[ $branch == main || $version == *-dev.* ]] ||
    die "$version has to come from main. Only a dev build, such as ${version%%-*}-dev.1, can come from $branch"
  base=${version%%-*} # a prerelease of vX.Y.Z comes before vX.Y.Z, so it's too late once that's out
  if [[ -n $latest ]] &&
    [[ $base == "$latest" || $(printf '%s\n' "$latest" "$base" | highest) != "$base" ]]; then
    die "$version isn't higher than $latest"
  fi

  # since: the release that this one must have new commits after. A prerelease's is the last one of its
  # stage, so that the same commit can go on from alpha to beta, and from rc to the release.
  since=$latest
  if [[ $version != "$base" ]]; then
    stage=${version#*-}
    stage=${stage%.*}
    stages='alpha|beta|rc'
    [[ $stage != dev ]] || stages=dev # internal builds are numbered by themselves, also beside an alpha
    last=$(highest_prerelease "$base" "$stages" <<<"$tags")
    if [[ -n $last ]]; then
      [[ $version != "$last" && $(printf '%s\n' "$last" "$version" | highest_prerelease "$base" "$stages") == "$version" ]] ||
        die "$version isn't higher than $last"
      [[ $last != "$base-$stage."* ]] || since=$last
    fi
  fi

  # Without the last release, a dev build could be older than the database it meets, and its release.yml
  # is an old one.
  if [[ $branch != main && -n $latest ]]; then
    commit=$(tag_commit "$latest")
    git merge-base --is-ancestor "$commit" "$sha" ||
      die "$branch doesn't have $latest in it. Rebase it onto origin/main and push it, then release again"
  fi

  if [[ -n $since ]]; then
    commit=$(tag_commit "$since")
    commits=$(git --no-pager log --oneline "$commit..$sha")
    [[ -n $commits ]] || die "nothing to release: origin/$branch (${sha:0:7}) has no commits since $since"
  fi

  # release.yml runs only the Go tests, so the rest of check.yml must have passed on this code. Most
  # pushes to main run no check.yml, so without a run on main, the merged PR's run counts. On another
  # branch it's the run of its open PR, or one started by hand. Except for a dev build: release.yml
  # builds one only after a run on the tagged commit itself, since its code may not be reviewed, so a
  # PR's run would let the tag through here and stop the build there.
  ci=$(check_run "$branch" "$sha") || die "can't read check.yml's runs from GitHub"
  [[ -n $ci || $branch != main || $version == *-dev.* ]] || ci=$(pr_check "$sha") || die "can't read the merged PR's check.yml run from GitHub"
  [[ $ci == "completed success "* ]] || die "Check hasn't passed on $branch at ${sha:0:7}: ${ci:-no run found. Start one, then release again:
  gh workflow run check.yml -R $GH_REPO --ref $branch}"

  # A machine that ran gad db migrate on an earlier prerelease keeps that migration as it was then: say so before a
  # prerelease that changed one goes out, and ask.
  changed=''
  [[ $version == "$base" ]] || changed=$(changed_migrations "$version" "$sha" "$tags")
  if [[ -n $changed ]]; then
    echo
    echo "Warning: $version changes database migrations that earlier prereleases of $base shipped:"
    while read -r line; do echo "  $line"; done <<<"$changed"
    echo "A machine that ran gad db migrate on one of those keeps its schema at that version, and $version won't fix it."
    echo "Once it has $version, it restores the migration backup from before the first of those prereleases it migrated to"
    echo "(gad db backup-ls: a migration backup's name has the version it upgraded from; then gad db backup-restore <name>),"
    echo "which applies $version's migrations to it, and replaces what was saved since (kept in a backup of its own)."
    echo "A later backup, a daily one too, has the changed migration in it already. One at a version $version doesn't have"
    echo "(its migration deleted or renamed) is refused as newer: renumber a copy of it by hand first, as"
    echo "docs/guidelines/schema.md describes for v0.23.0's folded migrations."
    if $yes; then
      $allow || die "$version changes a migration an earlier prerelease shipped. To release it anyway, add --allow-migration-change"
    else
      read -r -p "Release it anyway? [y/N] " reply || reply=''
      [[ $reply =~ ^[Yy]([Ee][Ss])?$ ]] || {
        echo "Nothing pushed."
        exit 1
      }
    fi
  fi

  echo
  if [[ -n $since ]]; then
    echo "Commits since $since:"
    echo "$commits"
  else
    echo "First release, from:"
    git --no-pager log --oneline -1 "$sha"
  fi
  echo
  if $yes; then
    echo "Publishing $version from $branch at ${sha:0:7}."
  else
    read -r -p "Publish $version from $branch at ${sha:0:7}? [y/N] " reply || reply=''
    if [[ ! $reply =~ ^[Yy]([Ee][Ss])?$ ]]; then
      echo "Nothing pushed."
      exit 1
    fi
  fi

  # Straight to the remote, so a failed push leaves no local tag behind. --no-follow-tags: with
  # push.followTags set, git would also push (and so release) other local tags.
  net "$NET_TIMEOUT" git push --no-follow-tags origin "$sha:refs/tags/$version" ||
    die "the push failed. Check whether the tag got there: git ls-remote --tags origin $version"

  if ! $wait; then
    echo "Pushed $version. The release workflow builds and publishes it; check on it with
  gh run list -R $GH_REPO --workflow release.yml --branch $version"
    return
  fi

  echo "Waiting for the release workflow to start..."
  for _ in {1..24}; do
    # A failed query (a timeout too) stops here: only a query that found no run is tried again.
    run=$(release_run "$version" "$sha") ||
      die "$version is pushed, but asking GitHub for its release run failed. Look with
  gh run list -R $GH_REPO --workflow release.yml --branch $version"
    [[ -z $run ]] || break
    sleep 5
  done
  if [[ -z $run ]]; then
    die "$version is pushed, but no release run started in 2 minutes. Look again with
  gh run list -R $GH_REPO --workflow release.yml
If there's still none, GitHub may have dropped the push. Push the tag again, at the same commit:
  git push origin :refs/tags/$version
  git push --no-follow-tags origin $sha:refs/tags/$version"
  fi

  net "$WATCH_TIMEOUT" gh run watch "$run" --exit-status --interval 10 ||
    die "the release run failed, or watching it did: gh run view -R $GH_REPO $run --log-failed"
  echo
  net "$NET_TIMEOUT" gh release view "$version" --json url,assets --jq '.url, (.assets[].name | "  " + .)' ||
    die "the release run passed, but reading the release failed: gh release view -R $GH_REPO $version"
}

main "$@"
