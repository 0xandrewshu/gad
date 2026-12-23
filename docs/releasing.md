# Installing and releasing gad

gad ships as GitHub releases on `0xandrewshu/gad`. What users fetch is in `utils/release/external/`, so moving a file there breaks
their commands; `utils/release/internal/` and `bin/release_cli.sh` are ours to change.
To release from a fork, change the repository named in `go/internal/release/release.go`, `utils/release/external/install.sh`,
`utils/release/external/action.yml` and `.github/ISSUE_TEMPLATE/config.yml`. Installing and updating need github.com and
raw.githubusercontent.com.

| File                            | Does                                                                       |
|---------------------------------|----------------------------------------------------------------------------|
| `bin/release_cli.sh`            | Cuts a release: tags `main` and pushes the tag, which starts the workflow  |
| `bin/publish_release.sh`        | Copies a release from a private repo to the public one, as one commit ("Publish a release") |
| `utils/release/internal/public-paths.txt` | The paths that copy takes; anything else stays private           |
| `utils/release/internal/strip-private.sh` | Takes the private blocks out of `AGENTS.md` in the copy          |
| `utils/release/internal/changed-migrations.sh` | Lists the migrations a build changed since earlier prereleases shipped them, for the two scripts above to warn |
| `utils/release/external/install.sh` | Downloads a release, checks its SHA-256 and installs it                    |
| `utils/release/external/action.yml` | The same for a GitHub Actions job, built from source                       |
| `utils/release/internal/release-build.sh` | Builds the archives: linux and darwin, amd64 and arm64                     |
| `utils/release/internal/third-party-notices.sh` | Writes `docs/THIRD_PARTY_NOTICES.txt`, the licenses of the code in gad, which each archive holds (`make notices`, after a dependency is added or removed) |
| `.github/workflows/release.yml` | Runs on a `vX.Y.Z` or `vX.Y.Z-alpha.N` tag: builds the web page in its own job, then tests, builds gad and publishes                           |

## Install with curl

```sh
curl -fsSL https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
```

It needs no login. GitHub limits how many requests a network may make each hour without one. When that's used up, the
script uses `$GH_TOKEN`, `$GITHUB_TOKEN` or `gh`'s login, if there is one.

It installs to `~/.local/bin/gad` without sudo and says so if that isn't on your PATH. From then on gad
updates itself, and `gad update` does it by hand (`docs/cli.md`, "Updates"). Settings go
after the pipe:

```sh
… | GAD_VERSION=v0.1.0 sh                     # a given release, not the latest
… | GAD_INSTALL_DIR="$HOME/bin" sh            # somewhere else
```

`GAD_GITHUB_API_URL` points it, and gad's own updates, at another address for GitHub's API. It must be https, or
http on this machine, since a token may be sent there. The script ignores `GITHUB_API_URL`, which other tools set.

`gad version` prints which gad you have, and asks GitHub whether the installed gad has a newer release (`Checking upgrade: …`). Inside this repo, the repo's own `bin/gad` answers
(`docs/local_gad.md`); `GAD_DELEGATED=1 gad version` asks the installed one.

The installed gad always comes from a release, never from a checkout, `main` included: it's the only one that
may create or upgrade the shared database, `~/.config/gad/gad.db`. A checkout builds its own `bin/gad` (`make gad`).

## Install in GitHub Actions

```yaml
- uses: 0xandrewshu/gad/utils/release/external@<commit SHA> # v0.1.0
- run: gad plans validate plans/*.md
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

It tags the tip of `origin/main`, whatever you have checked out, and needs `gh` logged in and `timeout` (on macOS, from
coreutils): each fetch, push and GitHub query gives up after 5 minutes, and `--wait` after an hour. It fetches
`main` and reads the remote's tags first, and stops if the version isn't higher than the last release, if
`main` has no commits since then, or if the Check workflow hasn't passed on that code (a run on `main` at that commit that
passed, also when a newer one is still going, or else the merged PR's run, if it tested the current `main`). A dev build
needs a run at that commit itself, as its release workflow does: start one with `gh workflow run check.yml --ref main`. It asks before it pushes the tag, which is what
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
gad db migrate                         # if it says so: apply its migrations, after a backup
gad update --version 0.18.0            # and back
```

A machine can also follow the prereleases: with `channel = "rc"` (or `"dev"`) under `[update]` in its global config,
`gad update` installs the newest rc (or dev) build, and gad says when a newer one is out. The prereleases can be in
another repo, such as the private one they're tried in, named by `rc_repo` or `dev_repo` there; gad asks it with a
token (`docs/cli.md`, "Updates", and `docs/release_migrations.md`). A new machine gets one with the public
`install.sh` and `GAD_RC_REPO` (or `GAD_DEV_REPO`) after the pipe:

```sh
curl -fsSL https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh |
  GAD_RC_REPO=acme/gad-dev GAD_VERSION=v0.19.0-rc.1 sh
```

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
  another prerelease, also on the rc or dev channel: there, gad says a newer one is out, and `gad update` installs it.
- **It creates or upgrades the shared database only with `gad db migrate`,** as its migration could still change, and
  the other gads would then refuse the database. So with a new migration, every command that needs the database
  stops and says so, and the daemon's `gad serve` stays down until `gad db migrate` and `gad daemon restart`. To try it
  without touching the shared database, use a copy of a backup (`gad db backup-ls` names them):

  ```sh
  cp ~/.config/gad/gad.db.bak-day-20261212 /tmp/try.db
  GAD_DB=/tmp/try.db gad plans list
  ```
- **A migration may change until the release,** but a machine that ran `gad db migrate` on an earlier prerelease keeps
  it as it was, with no error. So `bin/release_cli.sh` lists each migration a new prerelease edited, deleted or renamed
  since an earlier prerelease of the same version shipped it, and asks before it goes on (with `--yes`, it stops unless
  `--allow-migration-change`). Such a machine, once it has the new prerelease, restores the migration backup from before
  the first of those prereleases it migrated to (`gad db backup-ls`: a migration backup's name has the version it
  upgraded from; then `gad db backup-restore <name>`): the restore applies the new prerelease's migrations to it. It
  replaces every plan and change saved since that backup. The database as it was is kept first, as a
  `<database>.bak-prerestore-*` backup of its own, so they can still be found there. A later backup, a daily one too,
  already has the changed migration. One at a version the new prerelease doesn't have, because its migration was
  deleted or renamed, is refused as newer: renumber a copy of it by hand first, as `docs/guidelines/schema.md`
  describes for v0.23.0's folded migrations.

**A dev build of a branch that isn't merged:**

```sh
bin/release_cli.sh --publish-version v0.18.0-dev.1 --branch feat/x --yes
```

It takes the branch as it is on `origin`, so push first. Check must have passed on that commit: in the branch's PR, or
started with `gh workflow run check.yml --ref feat/x`. The branch must have the last release in it, so rebase an old
one first. Its release is built by the branch's own `release.yml`, like any tag's.

## Publish a release

gad can be worked on in a private repo, and published from it to the public one, one commit a release. The public
repo never gets the private history: each release is a new commit of the private files on top of the public `main`.
A plain `vX.Y.Z` is cut only in the public repo, the one `go/internal/release/release.go` names, and
`bin/release_cli.sh` refuses one anywhere else. In the private repo, every release is tried as a prerelease first.

**Once, before the first copy,** the public repo needs a `main` to build on. Its last commit must be titled
`vX.Y.Z: <summary>` (or `gad vX.Y.Z: <summary>`, as releases up to v0.23.0 were), for the last release it holds, and
be by a GitHub noreply address, as author and committer: `prepare` reuses that author and stops otherwise. It can
be one commit of the last release's files, or one commit for each past release, built apart from the private history
(new commits, with no private commit as a parent) and read in full before the push. That seeding push is the only one
that doesn't go through `publish`; after it, every public commit does.

1. **Try it privately:** `bin/release_cli.sh --publish-version vX.Y.Z-dev.1` in the private repo, and the next
   `-dev.N` after each fix. An alpha, beta or rc is for when others should try it first.
2. **Write the release notes** into `utils/release/internal/release_messages.txt` ("Release notes", below),
   through a pull request like any change, and merge it. Its diff is where you read them before they're published.
   `prepare` reads them from the release's commit, so they must be on `main` before the prerelease you release is
   cut, and changing them afterwards takes a new `-dev.N`.
3. **Prepare the copy**, in a checkout of the private repo:

   ```sh
   bin/publish_release.sh prepare --version vX.Y.Z --private origin --public <public repo URL> \
     --names ~/private-names.txt                                # checks, and shows what it would push
   bin/publish_release.sh prepare … --yes                       # pushes it for review
   ```

   It takes the commit that has the `vX.Y.Z-*` tag (the tip of the private `main` by default), warns when it changed a
   migration that one of the version's prereleases shipped (with `--yes`, it stops unless `--allow-migration-change`),
   keeps only the paths in `public-paths.txt`, takes out `AGENTS.md`'s private blocks, and stops on a private name from the
   `--names` file (kept outside the repo; a name of 4 characters or fewer counts only as a whole word, so a hash that
   happens to hold it doesn't stop the copy), a private marker left anywhere, a secret (gitleaks, default rules), or a
   failing `make check` on the copy alone. It also stops when the commit's notes file has no block for the version,
   or its subject isn't `vX.Y.Z: …`. It then makes one commit on top of the public `main`, with the notes as its
   message, by the address of the public repo's last commit, which must be a GitHub noreply address. With `--yes`,
   it pushes the public `main` to the private repo's `public-main`, the new commit to its `release/vX.Y.Z`, and opens
   a pull request between them.
4. **Review the pull request** in the private repo: its diff is what the public repo gets. Don't merge it.
5. **Publish it:** `bin/publish_release.sh publish --version vX.Y.Z --private origin --public <URL> --names … --commit
   <the reviewed commit>`, then again with `--yes`. It pushes that commit to the public `main`, moves `public-main` up
   to it, and deletes `release/vX.Y.Z`.
6. **Cut the release** in a clone of the public repo: `gh workflow run check.yml --ref main`, and once it passes,
   `bin/release_cli.sh --publish-version vX.Y.Z`.
7. **Check the release page** (`gh release view vX.Y.Z -R <public repo>`): `release.yml` gives it the notes' subject
   as its title, and their body above GitHub's generated notes. If it didn't, set them from the release commit:
   `gh release edit vX.Y.Z -R <public repo> --title "$(git log -1 --format=%s vX.Y.Z)" --notes-file <its body>`,
   keeping the "Full Changelog" line at the end.

Nothing else is pushed from the private repo to the public one: no branch, tag or private history, and never `--all`,
`--mirror` or `--tags`. A new top-level file or folder stays private until it's added to `public-paths.txt`.

A change offered in the public repo, such as a contribution, is made in the private repo, or the next copy undoes it.
For the same reason Dependabot opens pull requests only on the private repo: `public-paths.txt` leaves
`.github/dependabot.yml` out of the copy with a `!` line. The public repo keeps Dependabot alerts, with automatic
security updates off, and the fix for an alert is made in the private repo.

### Release notes

Each release's notes are the message of its public commit, kept in `utils/release/internal/release_messages.txt` as
a block that starts at a line `=== vX.Y.Z`. The file stays private: `public-paths.txt` leaves it out. Write them from
the titles of the changes since the last public release:

- **The subject:** `vX.Y.Z: <summary>`, which `prepare` checks for, then a blank line. The summary names what a user
  gets, not how it was built.
- **Four sections,** in this order, each left out when it's empty: `New:`, `Changed:`, `Breaking:` and `Fixed:`.
- **The user's problem first.** Each item says, in a user's words, what it solves or what's now different for them.
  The commands, flags, settings and files that changed go in an indented list under it.
- **A prefix for what isn't a user's feature.** An item about how gad is built, tried or released, rather than how
  it's used, starts with a prefix that says so, such as `(Release process)`, and goes at the end of its section.
- **Nothing private:** no private repository, person, host, plan or path, and no pull request numbers (`#12`): on
  the public repo, that number is another one. `prepare` stops on a name from its `--names` file, and on `#12`.

```text
v0.23.0: agents take requests when you ask, and plans hold their own agent rules

New:
- A plan can hold its own rules for the agents that work on it, so you don't repeat them in every prompt.
  - A plan's `## Agent Instructions` section, which `gad tasks start` prints.
- (Release process) Try a build before it's released, without moving every machine to it.
  - `update.channel` (`release`, `rc` or `dev`) says which builds `gad update` installs.

Breaking:
- The database goes from version 1 to 2, and a gad before v0.23.0 then refuses it.
```

Releases up to v0.23.0 were titled `gad vX.Y.Z: <summary>`, and written before these rules.

### After a bad push

Something private that reaches a public repo has to be treated as copied: anyone may have cloned or forked it in
the meantime, and that can't be taken back.

1. **Rotate any secret** in it first: a key, a token, a password. Deleting it doesn't make it safe again.
2. **Take it out of the repo:** delete the release and its tag (`gh release delete vX.Y.Z --cleanup-tag`), then
   force-push `main` back to the commit before (`git push --force origin <good commit>:main`), in a clone of the
   public repo. In the private repo, move `public-main` back with it (`git push --force origin <good
   commit>:public-main`), or the next `prepare` can't push it, and delete `release/vX.Y.Z` if it's still there.
3. **Ask GitHub Support** to remove the cached views of the commit (its URL keeps working until they do), and the
   pull request refs, which a force-push doesn't touch.
