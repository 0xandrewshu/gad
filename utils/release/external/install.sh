#!/bin/sh
# Install gad from its GitHub releases into ~/.local/bin, or update it there.
#
#   curl -fsSL https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
#
# Settings, all optional (put them after the pipe: `| GAD_VERSION=… sh`):
#   GAD_VERSION       the release to install, such as v0.1.0 or v0.2.0-alpha.1 (default: the latest)
#   GAD_INSTALL_DIR   where to put gad (default: ~/.local/bin)
#   GAD_RC_REPO       the GitHub repo, as owner/name, that an alpha, beta or rc GAD_VERSION comes from, such as a
#                     private one (default: gad's own). It's asked with a token from the first request
#   GAD_DEV_REPO      the same, for a dev GAD_VERSION. A release (vX.Y.Z) comes only from gad's own repo
#   GH_TOKEN          used only when GitHub's hourly limit for downloads without a login is reached,
#                     else $GITHUB_TOKEN, else `gh auth token`
#   GAD_GITHUB_API_URL  another address for GitHub's API: https, or http on this machine, since a token
#                     may be sent there. Not $GITHUB_API_URL, which other tools set for their own GitHub
#
# See docs/releasing.md.
set -eu

REPO=0xandrewshu/gad

die() {
  echo "install gad: $*" >&2
  exit 1
}

# As gad's own updater checks it (safeForToken in go/internal/release/release.go). An @ could hide the real host
# behind a user name, as in http://localhost:1@example.com.
API_URL=${GAD_GITHUB_API_URL:-https://api.github.com}
API_URL=${API_URL%/}
case "$API_URL" in
  *@*) die "GAD_GITHUB_API_URL can't have an @ in it: a token may be sent there" ;;
  https://?* | http://localhost | http://localhost[:/]* | http://127.0.0.1 | http://127.0.0.1[:/]* | 'http://[::1]' | 'http://[::1]'[:/]*) ;;
  *) die "GAD_GITHUB_API_URL must be an https address, or http on this machine: a token may be sent there" ;;
esac
# The repo GAD_VERSION comes from: gad's own for a release or the latest, else the one named for its kind.
from=$REPO
case "${GAD_VERSION:-}" in
  *-dev.*) from=${GAD_DEV_REPO:-$REPO} ;;
  *-alpha.* | *-beta.* | *-rc.*) from=${GAD_RC_REPO:-$REPO} ;;
esac
case "$from" in
  */*/* | /* | */ | *[!A-Za-z0-9._/-]* | -* | .* | */. | */..) die "$from isn't a GitHub repo as owner/name" ;;
  */*) ;;
  *) die "$from isn't a GitHub repo as owner/name" ;;
esac
API="$API_URL/repos/$from/releases"

# get <token> <accept> <url> <file>: prints the HTTP status, and fails when it's an error. The token goes to
# curl on stdin, so it's never in `ps`. curl drops the header when GitHub redirects a download to its storage host.
# Without a token, curl doesn't retry: a 429 would wait out its retries (about 15 seconds) before fetch tries a token.
get() {
  auth=
  retry=0
  [ -z "$1" ] || { auth="header = \"Authorization: Bearer $1\""; retry=3; }
  printf '%s\n' "$auth" | curl -fsSL --retry "$retry" -K - -H "Accept: $2" -o "$4" -w '%{http_code}' "$3"
}

# fetch <accept> <url> <file>: without a token, unless GitHub's limit for that is reached (403 or 429).
fetch() {
  status=$(get "$token" "$@") && return 0
  [ -z "$token" ] || return 1
  case "$status" in 403 | 429) ;; *) return 1 ;; esac
  token=${GH_TOKEN:-${GITHUB_TOKEN:-}}
  if [ -z "$token" ] && command -v gh >/dev/null 2>&1; then
    token=$(gh auth token 2>/dev/null </dev/null) || token=
  fi
  [ -n "$token" ] && get "$token" "$@" >/dev/null
}

# asset <name>: download a release asset to $tmp/<name>, by its ID in the release's JSON: an asset's "url"
# comes just before its "name".
asset() {
  id=$(tr ',{}' '[\n*]' <"$tmp/release.json" | awk -v want="$1" '
    /^ *"url": *"[^"]*\/releases\/assets\/[0-9]+"/ { id = $0; sub(/" *$/, "", id); sub(/.*\//, "", id) }
    /^ *"name": *"/ { n = $0; sub(/^ *"name": *"/, "", n); sub(/" *$/, "", n); if (n == want && id != "") { print id; exit } }')
  [ -n "$id" ] || die "release $tag has no $1"
  fetch application/octet-stream "$API/assets/$id" "$tmp/$1" || die "can't download $1"
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1
}

# Everything runs from main, called on the last line, so a download cut short runs nothing.
main() {
  command -v curl >/dev/null 2>&1 || die "needs curl"
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "no build for $(uname -s)" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "no build for $(uname -m)" ;;
  esac

  token=
  # Another repo, such as a private one, answers 404 without a token, so it gets one from the start.
  if [ "$(printf '%s' "$from" | tr '[:upper:]' '[:lower:]')" != "$(printf '%s' "$REPO" | tr '[:upper:]' '[:lower:]')" ]; then
    token=${GH_TOKEN:-${GITHUB_TOKEN:-}}
    if [ -z "$token" ] && command -v gh >/dev/null 2>&1; then
      token=$(gh auth token 2>/dev/null </dev/null) || token=
    fi
    [ -n "$token" ] || die "$from is read with a token, and none was found: run 'gh auth login', or set GH_TOKEN"
  fi
  tmp=$(mktemp -d)
  new=
  trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT
  trap 'exit 1' HUP INT TERM

  release=latest
  [ -z "${GAD_VERSION:-}" ] || release="tags/v${GAD_VERSION#v}"
  fetch application/vnd.github+json "$API/$release" "$tmp/release.json" ||
    die "can't read release ${GAD_VERSION:-latest} of $from. A 404 means there's no such release, or that the token can't read $from. A 403 or 429 means GitHub's hourly limit for your network is reached: try again later, run 'gh auth login', or set GH_TOKEN"
  tag=$(tr ',{}' '[\n*]' <"$tmp/release.json" | sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$tag" ] || die "can't find the version in GitHub's answer"
  if [ -z "${GAD_VERSION:-}" ]; then
    case "$tag" in *-*) die "GitHub's latest release, $tag, is a prerelease. To install it anyway, set GAD_VERSION=$tag" ;; esac
  fi

  archive=gad_${os}_${arch}.tar.gz
  asset checksums.txt
  asset "$archive"
  want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  got=$(sha256 "$tmp/$archive")
  [ -n "$want" ] && [ "$want" = "$got" ] || die "checksum mismatch for $archive: want ${want:-(none listed)}, got $got"
  tar -xzf "$tmp/$archive" -C "$tmp" gad

  # Written beside the old gad, then renamed over it: a running gad keeps its file, and a failure
  # leaves the old one in place.
  dir=${GAD_INSTALL_DIR:-$HOME/.local/bin}
  mkdir -p "$dir"
  new=$(mktemp "$dir/.gad.XXXXXX")
  cat "$tmp/gad" >"$new"
  chmod 755 "$new"
  mv -f "$new" "$dir/gad"
  new=
  echo "Installed gad $tag to $dir/gad"

  found=$(command -v gad || true)
  if [ -z "$found" ]; then
    echo "$dir isn't on your PATH. Add it in your shell profile: export PATH=\"$dir:\$PATH\""
  elif ! [ "$found" -ef "$dir/gad" ]; then
    echo "Warning: your PATH finds another gad first: $found"
  fi
}

main "$@"
