#!/usr/bin/env bash
# Copies a gad release from the private repo to the public one, as one commit (docs/releasing.md, "Publish a
# release"). Runs in a checkout of the private repo, on the maintainer's machine. It changes no working tree,
# local branch or tag: it pushes only the branches named below.
#
#   prepare  exports a commit of the private main, keeps the paths in utils/release/internal/public-paths.txt,
#            removes AGENTS.md's private blocks, checks the result, and makes one commit of it on top of the
#            public main, with the version's message from that commit's utils/release/internal/release_messages.txt. With --yes it pushes the public main to the private repo's public-main, that commit
#            to its release/vX.Y.Z, and opens a pull request between the two for review. Nothing reaches the
#            public repo.
#   publish  once the review approves: pushes that same commit to the public main, moves the private repo's
#            public-main up to it and deletes release/vX.Y.Z. The release itself is cut next, in a clone of
#            the public repo (bin/release_cli.sh).
#
# Without --yes, each command checks everything and says what it would push, but pushes nothing.
#
# Usage:
#   bin/publish_release.sh prepare --version vX.Y.Z --private <remote> --public <remote> --names <file> [--commit <rev>] [--yes] [--allow-migration-change]
#   bin/publish_release.sh publish --version vX.Y.Z --private <remote> --public <remote> --names <file> --commit <sha> [--yes] [--allow-migration-change]
#     --private  the private repo, as a remote name or URL. Its main has the commit, and a vX.Y.Z-* prerelease
#                tag on it: every public release is tried as a private prerelease first
#     --public   the public repo, as a remote name or URL
#     --names    a file outside the repo: private names, one a line (# starts a comment). Any of them in the
#                copy or its message, in any letter case, stops it: anywhere in a line, or for a name of 4
#                characters or fewer, as a whole word, so that it doesn't match inside a hash
#     --commit   prepare: the private commit to release (default: the tip of the private main).
#                publish: the commit the review approved, which release/vX.Y.Z must still be
#     --allow-migration-change
#                with --yes: go on when the commit changes a database migration that a vX.Y.Z-* prerelease
#                shipped (edited, deleted or renamed). Without it, both commands warn, and --yes stops. publish
#                checks again, for a prerelease cut while the release was in review
#
# Needs git, gitleaks, gh (logged in), timeout (on macOS, from coreutils) and the tools of make check. For this script's tests only:
# GAD_PUBLISH_CHECK is run in place of `make check`, and GAD_PUBLISH_GH in place of gh.
set -euo pipefail

# As bin/release_cli.sh checks them. A public release is never a prerelease.
RELEASE_PATTERN='^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$'
NET_TIMEOUT=300 # seconds for each fetch, push or GitHub call
NOREPLY='@users\.noreply\.github\.com$'
ALLOWLIST=utils/release/internal/public-paths.txt
MESSAGES=utils/release/internal/release_messages.txt
STRIP=utils/release/internal/strip-private.sh
STRIP_TEST=go/internal/release/strip_private_test.go
# From this script's own checkout, which may not be the one it runs in.
CHANGED_MIGRATIONS=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/utils/release/internal/changed-migrations.sh

die() {
  printf 'publish: %s\n' "$*" >&2
  exit 1
}

usage() {
  sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
}

# net: a network call, bounded in time. Git can't prompt for a password here (timeout runs it in the background, where a
# prompt would hang until the limit), so it fails at once: use a credential helper or an SSH agent.
net() {
  GIT_TERMINAL_PROMPT=0 timeout "$NET_TIMEOUT" "$@"
}

# fetch_tip <remote> <branch>: fetches that branch of the remote and prints its commit, or nothing if the
# remote has no such branch.
fetch_tip() {
  local heads
  heads=$(net git ls-remote --heads "$1" "refs/heads/$2") || die "can't list the branches of $1"
  [[ -n $heads ]] || return 0
  net git fetch -q --no-tags "$1" "refs/heads/$2" || die "can't fetch $2 from $1"
  git rev-parse --verify -q 'FETCH_HEAD^{commit}'
}

# remote_url <remote>: a remote's push URL, or the argument when it's a URL already.
remote_url() {
  git remote get-url --push "$1" 2>/dev/null || printf '%s\n' "$1"
}

# version_of <commit>: the vX.Y.Z at the start of a release commit's subject, `vX.Y.Z: …` (`gad vX.Y.Z: …` up to
# v0.23.0).
version_of() {
  git log -1 --format=%s "$1" | sed -nE 's/^(gad )?(v[0-9]+\.[0-9]+\.[0-9]+): .*/\2/p'
}

# release_message <file> <vX.Y.Z>: a release's commit message from a messages file (see $MESSAGES), or nothing if
# the file has none: the lines after `=== vX.Y.Z`, up to the next `=== ` line, without blank lines at the end.
release_message() {
  awk -v want="=== $2" '
    $0 == want { on = 1; next }
    /^=== / { on = 0 }
    on { lines[++n] = $0 }
    END { while (n > 0 && lines[n] == "") n--; for (i = 1; i <= n; i++) print lines[i] }
  ' "$1"
}

# newer <a> <b>: whether vX.Y.Z a is higher than b.
newer() {
  [[ $1 != "$2" && $(printf '%s\n' "${1#v}" "${2#v}" | sort -t. -k1,1n -k2,2n -k3,3n | tail -1) == "${1#v}" ]]
}

# check_public_refs <private main>: stops if any ref of the public repo, pull requests' included, shares history
# with the private main: is one of its commits, or is built on one. The public history never has a commit of the
# private one, so any common ancestor means private commits reached it. The refs' commits are fetched first
# (by id, so no ref here changes), since one built on the private main may hold commits this checkout lacks.
check_public_refs() {
  local refs sha ref base code
  local -a shas=()
  refs=$(net git ls-remote "$public") || die "can't list the refs of $public"
  while read -r sha ref; do
    [[ -n $sha ]] && ! git cat-file -e "$sha" 2>/dev/null && shas+=("$sha")
  done <<<"$refs"
  if ((${#shas[@]})); then
    net git fetch -q --no-tags --no-write-fetch-head "$public" "${shas[@]}" || die "can't fetch the refs of $public to check them"
  fi
  while read -r sha ref; do
    [[ -n $sha ]] || continue
    git cat-file -e "$sha^{commit}" 2>/dev/null || continue # a tag of a tree or a blob has no history
    code=0
    base=$(git merge-base "$sha^{commit}" "$1") || code=$?
    case $code in
      0) die "the public repo's $ref (${sha:0:7}) has ${base:0:7}, a commit of the private main, in its history. Stop, and read docs/releasing.md, \"After a bad push\"" ;;
      1) ;; # no common history
      *) die "can't compare the public repo's $ref (${sha:0:7}) with the private main" ;;
    esac
  done <<<"$refs"
}

# check_tags: the version must be free on both repos.
check_tags() {
  local r found
  for r in "$private" "$public"; do
    found=$(net git ls-remote --tags "$r" "refs/tags/$version") || die "can't list the tags of $r"
    [[ -z $found ]] || die "$version is a tag in $r already"
  done
}

# check_tree <dir> [<message file>]: private names, private markers and secrets in an exported tree, and in the
# commit message.
check_tree() {
  local dir=$1 hits code
  # A long name counts anywhere in a line, a short one only as a whole word: three letters turn up by chance in
  # a lockfile's hashes and in base64 text.
  hits=$({ grep -rnIiF -f "$tmp/names" -- "$dir" "${@:2}"; grep -rnIiwF -f "$tmp/short" -- "$dir" "${@:2}"; } |
    sort -u | sed "s#^$dir/##" | cut -c1-200 || true)
  [[ -z $hits ]] || die "private names in the copy:
$hits"
  # File and folder names are published too.
  (cd "$dir" && find . -mindepth 1 | sed 's#^\./##') >"$tmp/paths"
  hits=$({ grep -iF -f "$tmp/names" "$tmp/paths"; grep -iwF -f "$tmp/short" "$tmp/paths"; } | sort -u || true)
  [[ -z $hits ]] || die "private names in the copy's paths:
$hits"
  # The markers are split here, so that this file has none.
  hits=$(grep -rlF -e '<!--'' private' -e '<!--'' /private' -- "$dir" | sed "s#^$dir/##" | grep -vxF -e "$STRIP" -e "$STRIP_TEST" || true)
  [[ -z $hits ]] || die "a private marker is left in: $(paste -sd' ' <<<"$hits")"
  code=0
  gitleaks dir --no-banner --redact --no-color --log-level error --exit-code 3 "$dir" >&2 || code=$?
  case $code in
    0) ;;
    3) die "gitleaks found secrets in the copy (above)" ;;
    *) die "gitleaks failed (exit $code)" ;;
  esac
  echo "checked: no private names, private markers or secrets" >&2
}

# export_tree <commit> <dir>: the commit's listed paths, less the ones a `!` line excludes, with AGENTS.md's
# private blocks removed. Sets paths to the list, excludes to the `!` lines without their `!`, and left to the
# paths left out, by folder.
export_tree() {
  local c=$1 dir=$2 list p
  list=$(git show "$c:$ALLOWLIST" 2>/dev/null) || die "${c:0:7} has no $ALLOWLIST"
  paths=() excludes=()
  while IFS= read -r p; do # not mapfile: bash 3.2
    if [[ $p == '!'* ]]; then excludes+=("${p#!}"); else paths+=("$p"); fi
  done < <(grep -vE '^[[:space:]]*(#|$)' <<<"$list")
  ((${#paths[@]})) || die "$ALLOWLIST lists no paths"
  for p in "${paths[@]}"; do
    [[ -n $(git ls-tree --name-only "$c" -- "${p%/}") ]] || die "$ALLOWLIST lists $p, which ${c:0:7} doesn't have"
  done
  # An exclusion that matches nothing would let through what it was written to keep out: a typo stops the copy.
  for p in ${excludes[@]+"${excludes[@]}"}; do # bash 3.2: an empty array is unset under set -u
    [[ -n $p && -n $(git ls-tree --name-only "$c" -- "${p%/}") ]] ||
      die "$ALLOWLIST excludes !$p, which ${c:0:7} doesn't have"
  done
  mkdir -p "$dir"
  git archive "$c" -- "${paths[@]}" | tar -x -C "$dir"
  for p in ${excludes[@]+"${excludes[@]}"}; do rm -rf "${dir:?}/${p%/}"; done
  git show "$c:$STRIP" >"$tmp/strip-private.sh" 2>/dev/null || die "${c:0:7} has no $STRIP"
  bash "$tmp/strip-private.sh" "$dir" --yes >&2 || die "AGENTS.md's private blocks couldn't be removed (above)"
  # A file is copied when it is a listed file or inside a listed folder, and isn't an excluded file or inside an
  # excluded folder.
  left=$(git ls-tree -r --name-only "$c" | awk -v list="$(printf '%s\n' "${paths[@]}")" \
    -v skip="$(printf '%s\n' ${excludes[@]+"${excludes[@]}"})" '
    function in_list(f, l, n,   i) { for (i = 1; i <= n; i++) if (l[i] != "" && (f == l[i] || (l[i] ~ /\/$/ && index(f, l[i]) == 1))) return 1; return 0 }
    BEGIN { n = split(list, l, "\n"); m = split(skip, s, "\n") }
    { if (in_list($0, l, n) && !in_list($0, s, m)) next; print }' |
    awk -F/ '{ print (NF > 1 ? $1 "/" : $1) }' | sort | uniq -c | awk '{ printf "%s (%d) ", $2, $1 }')
}

# run_checks <dir>: make check on a copy of the exported tree, in a new git repo of its own.
run_checks() {
  local check=${GAD_PUBLISH_CHECK:-make check} log
  log=$(mktemp -t publish-check.XXXXXX)
  cp -a "$1" "$tmp/check"
  # A throwaway repo, so the person's own git settings (hooks, signing) stay out of it.
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$tmp/check" init -q
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$tmp/check" add -A -f
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$tmp/check" -c user.name=check -c user.email=check@example.com \
    commit -q -m "the release, to check"
  echo "running $check on the copy..." >&2
  (cd "$tmp/check" && bash -c "$check") >"$log" 2>&1 || {
    tail -40 "$log" >&2
    die "$check failed on the copy (the end of its output is above; all of it in $log)"
  }
  rm -f "$log"
}

# make_commit <dir> <parent> <message file> <date>: one commit of the tree in dir on top of parent, by the
# public repo's author. Prints its id.
make_commit() {
  local gitdir tree
  gitdir=$(git rev-parse --absolute-git-dir)
  GIT_INDEX_FILE=$tmp/index git --git-dir="$gitdir" --work-tree="$1" -C "$1" add -A -f .
  tree=$(GIT_INDEX_FILE=$tmp/index git --git-dir="$gitdir" write-tree)
  GIT_AUTHOR_NAME=$author_name GIT_AUTHOR_EMAIL=$author_email GIT_AUTHOR_DATE=$4 \
    GIT_COMMITTER_NAME=$author_name GIT_COMMITTER_EMAIL=$author_email GIT_COMMITTER_DATE=$4 \
    git commit-tree --no-gpg-sign "$tree" -p "$2" -F "$3"
}

# public_author <commit>: sets author_name and author_email from the public main's last commit, which must use
# a GitHub noreply address: never the address that private merges carry.
public_author() {
  author_name=$(git log -1 --format=%an "$1")
  author_email=$(git log -1 --format=%ae "$1")
  [[ $author_email =~ $NOREPLY && $(git log -1 --format=%ce "$1") =~ $NOREPLY ]] ||
    die "the public main's last commit (${1:0:7}) isn't by a GitHub noreply address, so its author can't be reused"
}

# github_repo <url>: owner/name of a GitHub URL, or nothing.
github_repo() {
  local u=${1%.git}
  sed -nE 's#^(https://github\.com/|git@github\.com:|ssh://git@github\.com/)([^/]+/[^/]+)$#\2#p' <<<"$u"
}

# check_migrations <commit> <ls-remote of the version's tags>: warns when the commit changed a database migration that
# one of the version's prereleases shipped, since a machine that ran gad db migrate on it keeps it as it was. With
# --yes, that stops prepare, unless --allow-migration-change.
check_migrations() {
  local c=$1 line tag sha changed
  local -a pairs=() objects=()
  while read -r line; do
    tag=${line#* }
    sha=${line%% *}
    [[ $tag =~ ^${version//./\\.}-(dev|alpha|beta|rc)\.[1-9][0-9]*$ ]] || continue
    objects+=("$sha")
    pairs+=("$tag=$sha")
  done < <(awk '$2 !~ /\^\{\}$/ { t = $2; sub("refs/tags/", "", t); print $1, t }' <<<"$2")
  ((${#pairs[@]})) || return 0
  net git fetch -q --no-tags --no-write-fetch-head "$private" "${objects[@]}" || die "can't fetch the prerelease tags of $version"
  changed=$("$CHANGED_MIGRATIONS" "$c" "${pairs[@]}") || die "can't compare the migrations with the prereleases'"
  [[ -n $changed ]] || return 0
  echo "Warning: ${c:0:7} changes database migrations that prereleases of $version shipped:"
  while read -r line; do echo "  $line"; done <<<"$changed"
  echo "A machine that ran gad db migrate on one of those keeps its schema at that version, and $version won't fix it."
  echo "Once it has $version, it restores the migration backup from before the first of those prereleases it migrated to"
  echo "(gad db backup-ls: a migration backup's name has the version it upgraded from; then gad db backup-restore <name>),"
  echo "which applies $version's migrations to it, and replaces what was saved since (kept in a backup of its own)."
  echo "A later backup, a daily one too, has the changed migration in it already. One at a version $version doesn't have"
  echo "(its migration deleted or renamed) is refused as newer: renumber a copy of it by hand first, as"
  echo "docs/guidelines/schema.md describes for v0.23.0's folded migrations."
  if $yes && ! $allow; then
    die "${c:0:7} changes a migration that a prerelease shipped. To go on anyway, add --allow-migration-change"
  fi
}

prepare() {
  local privmain pubtip pubversion c tags pretag subject date new left body gh repo notes
  local -a paths excludes
  privmain=$(fetch_tip "$private" main)
  [[ -n $privmain ]] || die "$private has no main"
  pubtip=$(fetch_tip "$public" main)
  [[ -n $pubtip ]] || die "$public has no main: seed it first (docs/releasing.md, \"Once, before the first copy\")"
  c=$(git rev-parse --verify -q "${commit:-$privmain}^{commit}") || die "no commit $commit here: fetch it first"
  git merge-base --is-ancestor "$c" "$privmain" || die "${c:0:7} isn't on the private main"
  check_public_refs "$privmain"

  pubversion=$(version_of "$pubtip")
  [[ -n $pubversion ]] || die "the public main's last commit (${pubtip:0:7}) isn't a release commit (vX.Y.Z: …)"
  newer "$version" "$pubversion" || die "$version isn't higher than the public main's $pubversion"
  check_tags
  tags=$(net git ls-remote --tags "$private" "refs/tags/$version-*") || die "can't list the tags of $private"
  pretag=$(awk -v c="$c" '$1 == c { sub("refs/tags/", "", $2); sub(/\^\{\}$/, "", $2); print $2 }' <<<"$tags" | sort -u | paste -sd' ')
  [[ -n $pretag ]] || die "${c:0:7} has no $version-* prerelease tag in $private: try it as a prerelease first, such as
  bin/release_cli.sh --publish-version $version-rc.1"
  check_migrations "$c" "$tags"
  public_author "$pubtip"

  # The notes come from the commit, like the code: they were reviewed and merged in the private repo first.
  notes=$tmp/notes
  git show "$c:$MESSAGES" >"$tmp/messages" 2>/dev/null || die "${c:0:7} has no $MESSAGES"
  release_message "$tmp/messages" "$version" >"$notes"
  [[ -s $notes ]] || die "${c:0:7} has no notes for $version in its $MESSAGES: merge them, then cut a new prerelease"
  subject=$(head -1 "$notes")
  [[ $subject =~ ^${version//./\\.}:\ .+ ]] ||
    die "the notes for $version in $MESSAGES must start with \"$version: <summary>\", not \"$subject\""
  [[ -z $(sed -n 2p "$notes") ]] || die "the notes for $version in $MESSAGES need a blank line after their subject"
  ! grep -qE '(^|[^[:alnum:]&/])#[0-9]+' "$notes" ||
    die "the notes for $version name a pull request by number (#N), which on the public repo would point at another one"

  export_tree "$c" "$tmp/tree"
  check_tree "$tmp/tree" "$notes"
  run_checks "$tmp/tree"
  # The private commit's time, so the same input always makes the same commit, and a preview shows its id.
  date="$(git log -1 --format=%ct "$c") +0000"
  new=$(make_commit "$tmp/tree" "$pubtip" "$notes" "$date")
  # Only AGENTS.md may differ from the private commit, outside the excluded paths, and no private commit is
  # reachable from the new one.
  local -a skip=(':!AGENTS.md')
  for p in ${excludes[@]+"${excludes[@]}"}; do skip+=(":!${p%/}"); done
  [[ -z $(git diff --name-only "$c" "$new" -- "${paths[@]}" "${skip[@]}") ]] ||
    die "the copy differs from ${c:0:7} in more than AGENTS.md: a git setting (autocrlf, a filter) changed it"
  [[ $(git rev-list "$new" "^$pubtip") == "$new" ]] || die "the new commit reaches more than itself"

  echo
  echo "Release $version"
  echo "  from:  ${c:0:7} of the private main ($pretag): $(git log -1 --format=%s "$c")"
  echo "  onto:  ${pubtip:0:7} of the public main: $(git log -1 --format=%s "$pubtip")"
  echo "  as:    $new, by $author_name <$author_email>"
  echo "  diff:  $(git diff --shortstat "$pubtip" "$new")"
  echo "  left out: ${left:-nothing}"
  echo
  sed 's/^/    /' "$notes"
  echo
  if ! $yes; then
    echo "Preview only, nothing pushed. With --yes: push ${pubtip:0:7} to public-main and $new to release/$version in $private,"
    echo "and open a pull request between them for review."
    return
  fi

  net git push -q --no-follow-tags "$private" "$pubtip:refs/heads/public-main" ||
    die "can't move public-main in $private to ${pubtip:0:7}: it has commits the public main hasn't"
  net git push -q --no-follow-tags "$private" "$new:refs/heads/release/$version" ||
    die "can't push release/$version to $private: does it exist already? Then delete it there and prepare again"
  echo "Pushed release/$version to $private."

  gh=${GAD_PUBLISH_GH:-gh}
  repo=$(github_repo "$(remote_url "$private")")
  [[ -n $repo || -n ${GAD_PUBLISH_GH:-} ]] || die "$private isn't a GitHub repo, so open the pull request by hand: release/$version into public-main"
  body="The public repo's next commit, made by bin/publish_release.sh from ${c:0:7} of main ($pretag).

**Review only: don't merge.** This pull request shows exactly what the public repo will get. To publish it, run in
a checkout of this repo:

    bin/publish_release.sh publish --version $version --private $private --public $public --names <your names file> --commit $new

Then cut the release in a clone of the public repo (docs/releasing.md, \"Publish a release\")."
  net "$gh" pr create -R "${repo:-test/test}" --base public-main --head "release/$version" --title "$subject" --body "$body"
}

publish() {
  local privmain pubtip rel parents c tags
  [[ -n $commit ]] || die "publish needs --commit: the commit the review approved"
  pubtip=$(fetch_tip "$public" main)
  [[ -n $pubtip ]] || die "$public has no main"
  rel=$(fetch_tip "$private" "release/$version")
  [[ -n $rel ]] || die "$private has no release/$version: prepare it first"
  c=$(git rev-parse --verify -q "$commit^{commit}") || die "no commit $commit here"
  [[ $c == "$rel" ]] || die "release/$version is ${rel:0:7}, not the $commit you approved: review it again"
  parents=$(git rev-list --parents -n 1 "$rel")
  [[ $parents == "$rel $pubtip" ]] ||
    die "release/$version isn't one commit on top of the public main (${pubtip:0:7}): it moved since. Prepare again"
  [[ $(git log -1 --format=%ae "$rel") =~ $NOREPLY && $(git log -1 --format=%ce "$rel") =~ $NOREPLY ]] ||
    die "${rel:0:7} isn't by a GitHub noreply address"
  [[ $(version_of "$rel") == "$version" ]] || die "${rel:0:7} isn't a commit of $version: $(git log -1 --format=%s "$rel")"
  privmain=$(fetch_tip "$private" main)
  [[ -n $privmain ]] || die "$private has no main"
  check_public_refs "$privmain"
  ! git merge-base --is-ancestor "$rel" "$privmain" || die "${rel:0:7} is a commit of the private main"
  check_tags
  # Again: a prerelease cut while the release was in review may have shipped a migration it then changes.
  tags=$(net git ls-remote --tags "$private" "refs/tags/$version-*") || die "can't list the tags of $private"
  check_migrations "$rel" "$tags"

  mkdir "$tmp/tree"
  git archive "$rel" | tar -x -C "$tmp/tree"
  git log -1 --format=%B "$rel" >"$tmp/message"
  check_tree "$tmp/tree" "$tmp/message"

  echo
  echo "Publish $version: $rel onto ${pubtip:0:7} of the public main"
  echo "  $(git log -1 --format=%s "$rel")"
  echo "  $(git diff --shortstat "$pubtip" "$rel")"
  echo
  if ! $yes; then
    echo "Preview only, nothing pushed. With --yes: push it to $public main, move public-main in $private to it,"
    echo "and delete release/$version there. This can't be taken back."
    return
  fi
  net git push -q --no-follow-tags "$public" "$rel:refs/heads/main" || die "the push to $public failed: nothing was published"
  echo "Pushed $version to $public main."
  net git push -q --no-follow-tags "$private" "$rel:refs/heads/public-main" ||
    die "published, but public-main in $private didn't move to ${rel:0:7}: push it by hand"
  net git push -q --no-follow-tags "$private" ":refs/heads/release/$version" ||
    die "published, but release/$version in $private wasn't deleted: delete it by hand"
  echo "Next, in a clone of the public repo: bin/release_cli.sh --publish-version $version"
}

main() {
  (($#)) || usage
  cmd=$1
  shift
  version='' private='' public='' names='' commit='' yes=false allow=false
  while (($#)); do
    case $1 in
      --notes) die "--notes is gone: prepare reads the notes from the commit's $MESSAGES" ;;
      --version | --private | --public | --names | --commit)
        (($# >= 2)) || die "$1 needs a value"
        printf -v "${1#--}" '%s' "$2"
        shift 2
        ;;
      --yes)
        yes=true
        shift
        ;;
      --allow-migration-change)
        allow=true
        shift
        ;;
      -h | --help) usage ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  [[ $cmd == prepare || $cmd == publish ]] || usage
  command -v timeout >/dev/null || die "needs timeout, to bound each network call (on macOS: brew install coreutils)"
  # Set by a git hook, an alias or rebase --exec, these would point every git command here, the throwaway check repo's
  # included, at another repo.
  unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE GIT_PREFIX GIT_OBJECT_DIRECTORY
  [[ $version =~ $RELEASE_PATTERN ]] || die "--version must be vX.Y.Z: a public release is never a prerelease"
  [[ -n $private && -n $public ]] || die "--private and --public are both needed"
  [[ $(remote_url "$private") != "$(remote_url "$public")" ]] || die "--private and --public are the same repo"
  git rev-parse --git-dir >/dev/null 2>&1 || die "run it in a checkout of the private repo"
  [[ -f $names ]] || die "--names: no file ${names:-given}"
  names=$(realpath "$names")
  case $names in
    "$(git rev-parse --show-toplevel)"/*) die "--names is inside this repo: keep it outside, so it's never published" ;;
  esac
  # git archive with no path exports only the folder it runs in, so run at the top.
  cd "$(git rev-parse --show-toplevel)"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  grep -vE '^[[:space:]]*(#|$)' "$names" >"$tmp/all" || die "--names lists no names"
  # Names of 4 characters or fewer match as whole words (check_tree), the rest anywhere.
  awk 'length($0) > 4' "$tmp/all" >"$tmp/names"
  awk 'length($0) <= 4' "$tmp/all" >"$tmp/short"
  "$cmd"
}

main "$@"
