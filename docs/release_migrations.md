# Release channels and database migrations

How an installed gad finds prereleases in other repos besides releases, and how a prerelease's database
migrations are applied, and why it works this way. The commands are in `docs/cli.md` ("Updates"), and cutting
prereleases in `docs/releasing.md` ("Prereleases").

## Why

gad can be developed in a private repo and published to a public one (`docs/releasing.md`, "Publish a
release"). Its releases (`vX.Y.Z`) are on the public repo, and its prereleases (`-dev.N`, `-alpha.N`,
`-beta.N`, `-rc.N`) on the private one. An installed gad reads only the public repo, so it can't list or
install a private prerelease, and `install.sh` can't either. A prerelease also refuses the shared database
when it has new migrations, so even one installed by hand can't be the gad you use every day.

## Sources and channels

An installed gad reads releases from up to three repos and puts them in one order. Every repo uses the same
version numbers, so that's a sort.

```toml
# ~/.config/gad/config.toml: the global config only
[update]
channel  = "rc"             # release (the default), rc or dev
rc_repo  = "acme/gad-dev"   # where alpha, beta and rc builds come from; the public repo if left out
dev_repo = "acme/gad-dev"   # where dev builds come from; the public repo if left out
```

| Channel   | The newest of                                         |
|-----------|-------------------------------------------------------|
| `release` | the public repo's releases                            |
| `rc`      | the public repo's releases, and `rc_repo`'s alpha, beta and rc builds |
| `dev`     | the public repo's releases, and `dev_repo`'s dev builds |

- **Each repo gives only its own kind.** A plain `vX.Y.Z` counts only from the public repo (the one
  `go/internal/release/release.go` names), so another repo can never send a release to every machine. Dev
  builds in `rc_repo` and alpha, beta and rc builds in `dev_repo` are passed over.
- **The rc and dev tracks don't mix.** Dev builds are numbered by themselves and sort below an alpha or an rc of
  the same version. A machine that saw both would move to `v0.22.0-rc.5` and never on to `v0.22.0-dev.2`. Each
  track joins the releases instead: `v0.22.0` comes after every `v0.22.0-rc.N` and `v0.22.0-dev.N`.
- **gad never goes back by itself.** A machine on `v0.22.0-dev.3` that moves to the `release` channel stays on
  it until `v0.22.0` is out.
- **Only the global config and the environment set a source.** A repo's own config could otherwise send a
  cloned repo's builds to your updater.
- **A private repo is read with a token from the first request,** since it answers 404 to one without. The
  public repo is read without one, as now, until GitHub's hourly limit is reached. The token comes from where it
  does now (`$GH_TOKEN`, `$GITHUB_TOKEN`, then `gh auth token`) and goes only to GitHub's API.
- **Without a token,** the background check reads only the public repo and says nothing. `gad update --version
  0.22.0-rc.5` says that the source needs a login: `gh auth login`, or `$GH_TOKEN`.

## Updating

| | A release | A prerelease (alpha, beta, rc or dev) |
|---|---|---|
| **The background check** | installs it, and the new gad migrates the shared database | never installs it. On the rc or dev channel, it says once on stderr that a newer one is out: `gad v0.22.0-rc.6 is out on the rc channel (from acme/gad-dev), and this is v0.22.0-rc.5. To install it: gad update` |
| **`gad update`** | installs it, and the new gad migrates the shared database | installs it, and doesn't migrate. It says to run `gad db migrate` when the build has migrations the database doesn't (`gad db migrate --check`) |
| **`install.sh`** | as before | `GAD_RC_REPO` or `GAD_DEV_REPO`, with `GAD_VERSION`, after the pipe |

```sh
curl -fsSL https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh |
  GAD_RC_REPO=acme/gad-dev GAD_VERSION=v0.22.0-rc.5 GAD_INSTALL_DIR="$HOME/bin" sh
```

`gad update` with no version installs the newest build of the machine's channel. `gad version --list` lists the
builds of each channel's repo (`gad version --list rc`, only the rc channel's): the releases, then the rc builds,
then the dev builds, each from where it comes from. A repo it can't read, such as a private one without a token,
says why in its place, and the command fails once the others are listed. `gad version` compares the installed gad with the channel's newest
build, and on the rc and dev channels says where their builds come from.

## Migrations

**A release** migrates the shared database when it's installed: the new gad runs `gad db migrate`, since the old
one doesn't have its migrations. Every migration backs the database up first (`<database>.bak-migration-*`, or in
`db.backup_folder`), and `gad update` says which backup and how to restore it. A migration that fails is a warning:
the new gad's next command tries again. Until a running `gad serve` restarts as the new gad, within 10 minutes,
the old one may refuse to save to the newer database.

**A prerelease never migrates the shared database by itself.** Its migrations can still change before the
release, and once they're applied, every older gad refuses the database. Every command of a prerelease that
meets the shared database without its migrations stops, and says why and what to do:

```text
gad: migrate ~/.config/gad/gad.db: this gad, v0.22.0-rc.6, needs database version 3, and
~/.config/gad/gad.db is at version 2. A prerelease doesn't migrate the shared database by itself: its
migrations can still change before the release, and once they're applied, gads older than v0.22.0-rc.6
refuse the database. To apply them, after a backup: gad db migrate. To go back instead: gad update --version 0.21.0
```

**`gad db migrate`** applies the installed gad's migrations, after the same backup, and prints the backup's
name and two ways back. An older gad refuses the migrated database, so it can't restore the backup itself: going
back to one means stopping every gad and copying the backup over the database, and `gad db migrate` prints those
commands. `gad db backup-restore`, run by this gad or a later one, brings the backup up to its own version first:
that's the way back for a migration that changed between prereleases (below). `--check` only says whether it's
due. On a machine with no shared database yet, it creates one, at the gad's version. Any installed gad may run it;
a gad built in a checkout still creates and migrates only the checkout's own database (`docs/local_gad.md`), and
this only protects the shared database: any gad migrates another one by itself.

**`gad serve` stays down.** Run by its service (`gad daemon`), a server that meets such a database logs why
and exits 0. Both services treat a clean exit as stopped (systemd's `Restart=on-failure`, launchd's `KeepAlive`
with `SuccessfulExit` false), so it isn't restarted every few seconds. It leaves why in `serve.stopped`, in the
global directory, and `gad daemon status` shows it (`error: it stopped. …`); the next daemon server deletes it.
Run in a terminal, it exits 1. Its error ends with what to run: `gad db migrate`, then `gad daemon restart`.

## A migration that changes between prereleases

A migration can be reworked until the release: edited, renumbered or taken out. A machine that applied the
earlier one then has the wrong schema, without an error, since the version number says it's applied. That's
accepted, and the backup `gad db migrate` took is the way back: restored with the new prerelease (`gad db
backup-restore`), it gets the new migrations, and loses what was saved since, which the restore keeps in a backup
of its own.

It has to be the backup from before the first prerelease that applied the changed migration: `gad db migrate` names
its backups by the version they upgraded from, and a later backup (a daily one, or one from migrating to a later
prerelease) already has that migration. If the migration was deleted or renamed, a backup that has it is at a
version the new prerelease doesn't know, and `gad db backup-restore` refuses it as newer. Then renumber a copy of it by
hand first, as `docs/guidelines/schema.md` describes for v0.23.0's folded migrations.

So it's never a surprise, `bin/release_cli.sh`, before it cuts a prerelease, and `bin/publish_release.sh
prepare`, before it copies a release, compare the migrations with those of every earlier prerelease of the same
version (`utils/release/internal/changed-migrations.sh`). When one was edited, deleted or renamed, they say which,
and that every machine that ran `gad db migrate` on that prerelease has to restore its backup. `release_cli.sh`
then asks whether to go on; `prepare` warns in its preview. With `--yes`, both stop unless
`--allow-migration-change`.

Two dev builds of different branches can also use the same migration number for different migrations. Nothing
checks for that: the backup is the way back there too.
