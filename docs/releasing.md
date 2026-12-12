# Installing and releasing gad

gad ships as GitHub releases on `0xandrewshu/gad`. Every install needs
GitHub access to read the release. What users fetch is in `utils/release/external/`, so moving a file there breaks
their commands; `utils/release/internal/` and `bin/release_cli.sh` are ours to change.
To release from a fork, change the repository named in `go/internal/release/release.go`, `utils/release/external/install.sh`,
`utils/release/external/action.yml` and `.github/ISSUE_TEMPLATE/config.yml`. Installing and updating need github.com and
raw.githubusercontent.com.

| File                            | Does                                                                       |
|---------------------------------|----------------------------------------------------------------------------|
| `bin/release_cli.sh`            | Cuts a release: tags `main` and pushes the tag, which starts the workflow  |
| `utils/release/external/install.sh` | Downloads a release, checks its SHA-256 and installs it                    |
| `utils/release/external/action.yml` | The same for a GitHub Actions job, built from source                       |
| `utils/release/internal/release-build.sh` | Builds the archives: linux and darwin, amd64 and arm64                     |
| `.github/workflows/release.yml` | Runs on a `vX.Y.Z` or `vX.Y.Z-alpha.N` tag: builds the web page in its own job, then tests, builds gad and publishes                           |

## Install with curl

On a machine logged in to `gh`:

```sh
echo "Authorization: Bearer $(gh auth token)" | curl -fsSL -H @- \
  https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
```

Without `gh`, export a fine-grained token with read access to this repo's contents as `GH_TOKEN`,
and use `Bearer $GH_TOKEN` in the command. The header goes to curl on stdin (`-H @-`) so that other
users of the machine can't read the token from the process list.

It installs to `~/.local/bin/gad` without sudo and says so if that isn't on your PATH. From then on gad
updates itself, and `gad update` does it by hand (`docs/cli.md`, "Updates"). v0.1.0 and v0.2.0 can't yet:
run the command again to update those. Settings go after the pipe:

```sh
… | GAD_VERSION=v0.1.0 sh                     # a given release, not the latest
… | GAD_INSTALL_DIR="$HOME/bin" sh            # somewhere else
```

`gad version` prints which gad you have, and asks GitHub whether the installed gad has a newer release (`Checking upgrade: …`). Inside this repo, the repo's own `bin/gad` answers
(`docs/local_gad.md`); `GAD_DELEGATED=1 gad version` asks the installed one.

The installed gad always comes from a release, never from a checkout, `main` included: it's the only one that
may create or upgrade the shared database, `~/.config/gad/gad.db`. A checkout builds its own `bin/gad` (`make gad`).

## Install in GitHub Actions

```yaml
- uses: 0xandrewshu/gad/utils/release/external@<commit SHA> # v0.1.0
- run: gad plans validate plans/*.md
```

Once, so that your other repos may use it: in this repo, Settings → Actions → General →
Access → "Accessible from repositories owned by the user '0xandrewshu'". Or:

```sh
gh api -X PUT repos/0xandrewshu/gad/actions/permissions/access -f access_level=user
```

The action needs no token: it builds the source GitHub fetched for it, at the commit you pin, and
caches the binary. That gad has no web page (`gad serve` says so), since building it takes Node. It runs on Linux and macOS with Go 1.21 or later, which GitHub's runners have.
A step that writes plans needs a session, such as `GAD_SESSION: human` in its `env:`
(`gad help session`).

## Cut a release

**A release reaches every machine by itself,** within about a day, unless `update.auto` is false there. A new
gad also upgrades the shared database at its first command, and older gads then refuse it. To take one
back, fix `main` and cut the next version: going back with `gad update --version` is for one machine.

The updater relies on the archives' names, `checksums.txt` and the line `Current version:` of `gad version`
(`go/internal/release/`). Change them only in a way that the gads already installed understand.

```sh
bin/release_cli.sh                                    # suggests the next minor version, or v0.1.0 for the first release
bin/release_cli.sh --publish-version v0.1.1           # a given version, higher than the last
bin/release_cli.sh --publish-version v0.1.1 --yes     # headless: publishes without asking
bin/release_cli.sh --wait                             # also watches the release until it's published
```

It tags the tip of `origin/main`, whatever you have checked out, and needs `gh` logged in. It fetches
`main` and reads the remote's tags first, and stops if the version isn't higher than the last release, if
`main` has no commits since then, or if the Check workflow hasn't passed on that code (a run on `main` at that commit, or else the merged PR's
run, if it tested the current `main`). It asks before it pushes the tag, which is what
publishes the release; `--yes` skips only that question, not the checks. It returns once the tag is pushed, so a failure in the release workflow shows
only on GitHub. With `--wait` it watches the workflow, fails if that does, and lists what was published.

By hand, it's:

```sh
git fetch origin
git tag v0.1.0 origin/main
git push origin v0.1.0
```

The workflow refuses a tag that isn't `vX.Y.Z` or a prerelease's, or isn't on `main` (a dev build's may be elsewhere). Watch it with
`gh run list --workflow release.yml`. If it fails before publishing, fix `main` and tag the next
version.

### Prereleases

A prerelease puts a build of `main` on the machines you choose, while the others stay on the last release:

```sh
bin/release_cli.sh --publish-version v0.19.0-alpha.1 --yes
gad update --version 0.19.0-alpha.1    # on the machine that should have it
gad update --version 0.18.0            # and back
```

A gad from v0.17.0 or before doesn't know these versions. Install the first one over it with
`GAD_VERSION=v0.18.0-alpha.1` ("Install with curl", above).

| Version             | For                                                                                  |
|---------------------|--------------------------------------------------------------------------------------|
| `vX.Y.Z-dev.N`      | An internal build, also of a branch that isn't merged. Numbered by itself, so one can also come after an alpha or an rc  |
| `vX.Y.Z-alpha.N`    | Early: things are missing or will change                                             |
| `vX.Y.Z-beta.N`     | Complete, and needs trying out                                                       |
| `vX.Y.Z-rc.N`       | Released as `vX.Y.Z` unless a problem turns up                                       |

- **Order:** dev, alpha, beta, rc, then `vX.Y.Z`. N starts at 1. The script refuses a step back, such as an alpha
  after a beta, and any prerelease of a version that's out.
- **It's as strict as for a release:** the tip of `main` (or a dev build's branch, below), with Check passed. It needs commits since the last one of
  its stage; going on to the next stage, or to `vX.Y.Z`, can be on the same commit.
- **No machine gets one by itself.** A machine that has one updates itself to the next release (`vX.Y.Z`), but not to
  another prerelease.
- **It doesn't create or upgrade the shared database,** as its migration could still change, and the other gads would
  refuse the database. So with a new migration it stops at the first command that needs the database. Try it on a
  copy of a backup (`gad db backup-ls` names them):

  ```sh
  cp ~/.config/gad/gad.db.bak-day-20261212 /tmp/try.db
  GAD_DB=/tmp/try.db gad plans list
  ```

**A dev build of a branch that isn't merged:**

```sh
bin/release_cli.sh --publish-version v0.18.0-dev.1 --branch feat/x --yes
```

It takes the branch as it is on `origin`, so push first. Check must have passed on that commit: in the branch's PR, or
started with `gh workflow run check.yml --ref feat/x`. The branch must have the last release in it, so rebase an old
one first. Its release is built by the branch's own `release.yml`, like any tag's.
