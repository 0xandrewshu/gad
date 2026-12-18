# Local gad: this repo's own binary, config and database

When you work on gad itself, you want the gad you're changing: a fresh build and its own logs. The
plans stay in the database every checkout and repo shares, which only the stable, installed gad may
create or upgrade. This doc explains how the pieces fit together to do that.

Reference for every key:
`docs/config.example.toml`. User-facing summary: `docs/cli.md`, "Config, database and logs".

## The two setups at a glance

|                 | Global setup (every other repo)        | Local setup (this repo)                                    |
|-----------------|----------------------------------------|------------------------------------------------------------|
| Binary          | the gad on your PATH, such as `~/.local/bin/gad` | `bin/gad`, built by `make gad` (gitignored)             |
| Config          | `~/.config/gad/config.toml`            | `.config/gad/config.toml` (committed), on top of the global one   |
| Database        | `~/.config/gad/gad.db`                 | the same shared one; `.config/gad/gad.db` only for an unreleased migration |
| Logs            | `~/.config/gad/logs/gad.log`           | `.config/gad/logs/gad.log` (gitignored)                           |
| Who decides     | built-in defaults and the global config | `.config/gad/config.toml`'s `binary.path`; the binary's location for logs |

```text
~/.config/gad/                          ~/code/gad/                      (this repo)
├── config.toml   trusted_dirs ───────┐ ├── bin/gad          ← make gad   (binary.path)
├── gad.db        every repo's plans  │ ├── .config/gad/
└── logs/gad.log  installed gad's log │ │   ├── config.toml  committed
                                      └─┼─▶ └── logs/gad.log  bin/gad's log
                         trusts this ───┘
```

## What happens when you type `gad …` in this repo

```text
gad plans list                    (the gad on PATH, e.g. ~/.local/bin/gad)
 │
 ├─ 1. handover read (config.Handover), lenient: only the global trusted_dirs and the repo's
 │      binary.path, ignoring keys it doesn't know
 ├─ 2. handover check (go/main.go `delegate`, config.Resolved.Delegation):
 │      GAD_DELEGATED set?                       → run here
 │      no repo layer, or no binary.path?        → run here
 │      repo not under trusted_dirs?             → run here (step 3 warns)
 │      bin/gad missing or not executable?       → warn "isn't built", run here
 │      bin/gad is this very binary?             → run here
 │      otherwise                                → exec bin/gad
 ├─ 3. (running here) strict load: ~/.config/gad/config.toml, then .config/gad/config.toml;
 │      an untrusted repo keeps only an in-repo db.path, with a warning
 ├─ 4. open its log, beside the binary: ~/.config/gad/logs/gad.log
 │
 └─▶ bin/gad plans list           (same args, stdin/stdout/stderr, and exit code;
      │                            env adds GAD_DELEGATED=1, GAD_DELEGATED_FROM=~/.local/bin/gad)
      ├─ 1–2. GAD_DELEGATED is set → run here
      ├─ 3. strict load: same layers; unknown keys are an error here
      ├─ 4. open its log, beside *this* binary: .config/gad/logs/gad.log
      └─ 5. run the command against db.path = ~/.config/gad/gad.db, the shared database
```

Running `bin/gad` directly skips the handover. The config and database are the same either way,
because they depend on the working directory, not on which binary you typed.

## The pieces and how they connect

### `.config/gad/config.toml` (committed)

```toml
[binary]
path = "bin/gad"             # → <repo>/bin/gad, the make gad output

[log]
level = "debug"
```

- **Relative paths resolve from the repo root**, the directory that holds `.config/gad/`, not from
  `.config/gad/` itself.
- **Every key is optional.** A key it leaves out comes from the global config, then from the
  built-in default. It leaves out `db.path`, so this repo uses the shared database (see "The database").
- **It can't set `delegation.trusted_dirs`.** A repo can't trust itself, so gad rejects that key here.
- **gad finds it by walking up from the working directory**, stopping before `$HOME`, so it
  applies in every subdirectory of the repo. It's ignored when you work outside the repo, even
  if you run this repo's `bin/gad` by its full path.

### `~/.config/gad/config.toml` (yours, not in the repo)

```toml
[delegation]
trusted_dirs = ["~/code"]
```

- **The only setting the local setup needs from it is `trusted_dirs`.** Without it, this repo is
  untrusted. The installed gad doesn't hand over to `bin/gad`; it runs itself, warns on every
  command, and applies only `.config/gad/config.toml`'s `db.path`, since that path is inside the repo.
  It ignores `binary.path` and `log.level`.
- **A listed directory trusts every repo and worktree under it.** Paths are compared whole
  folder by folder, with symlinks resolved, so `~/code` doesn't trust `~/code-old`. A repo inside
  another git repo there isn't trusted, so a clone in this checkout's `tmp/` can't run its own
  build, but this checkout's worktrees are, even in `.claude/worktrees/`.
- **Why the trust check exists:** `binary.path` lives in a committed file, so without it, any
  repo you clone could make your gad run a program it ships.
- `$GAD_HOME` moves the whole global directory. `$XDG_CONFIG_HOME/gad` is used when it's set.

### The binary: `bin/gad`

- **Built by `make gad`**, gitignored, and rebuilt whenever you want your changes live.
- **It never updates itself.** `gad update` in this repo updates the installed gad, and so does the
  automatic update, which the installed gad starts before it hands the command over.
- **If it's missing** (a fresh clone, or a worktree before its first `make gad`), the installed
  gad warns and runs itself against the repo's config and database. An old installed gad might
  not understand a schema that a newer `bin/gad` migrated. Run `make gad` before relying on it.
- **The skills** (`/plan-create`, `/update-tasks` and the others) call `gad`, or `bin/gad` when no
  gad is on PATH. Both end up running `bin/gad` here: one by handing over, the other directly.

### The database: `~/.config/gad/gad.db`, shared

- **Used by every gad command run inside the repo,** whichever binary runs it, and by every other
  checkout and repo. Every checkout of this repo sees the same plans: `gad plans list` and
  `gad blockers list` show the repo you run them in, and `--all-repos` every repo's, while `gad serve`
  shows every repo's. Only `--db` or `$GAD_DB` overrides it.
- **Only an installed gad may create or upgrade it**: a checkout's
  migration may never be merged, and every other gad would then refuse the database. A checkout's
  `bin/gad` refuses to, and so do `make db`, `make db-down` and `make db-redo` (`Makefile`, `not-shared`).
  Install the release first (`docs/releasing.md`). To create it, store a plan with the installed gad
  (`GAD_DELEGATED=1 gad sync push <file>`), or restore a backup (`gad db backup-restore`); a command that only
  reads, such as `plans list`, creates nothing. To bring it up to a new release: `GAD_DELEGATED=1 gad plans list`.
- **A branch with a migration that isn't released** gives its checkout its own database. For one command,
  pass `--db repo`: `bin/gad serve --db repo` uses `.config/gad/gad.db` in the checkout, as the refusal
  suggests; `make dev` sets the checkout up that way. For all of them, `gad db set-config repo`
  adds `path = ".config/gad/gad.db"` under `[db]` in `.config/gad/config.toml`; `set-config global` takes it
  out again before the branch merges. `gad db copy-global` starts it as a copy of the shared
  database, to try the migration on real plans, and `gad db clear-repo` deletes it. That checkout's plans don't
  show in the shared database meanwhile.
- **History:** each checkout had its own `.config/gad/gad.db` until 2026-12-05;
  before that `.gad/gad.db`, and `./gad.db` until 2026-12-01. Those files stay where they were, as the
  record of the changes made in them.
- **Upgrades** back it up first, to `gad.db.bak-v<version>-<time>` beside it, and the first write of each day
  to `gad.db.bak-day-<date>` (`docs/cli.md`, "Backups").

### With a gad server on another machine

- **A checkout uses the server its global config picks** (`[server] name`, with `[servers.<name>] url`), or one set
  with `GAD_SERVER`, after the machine has joined it (`docs/servers.md`). Commands
  then go to the server's database, not `~/.config/gad/gad.db`, and `gad config show` says so under
  `server.name` and `runtime.server_url`.
- **This repo's `.config/gad/config.toml` doesn't pick a server,** so every checkout of it follows the global choice.
  A checkout that sets `db.path` (a branch with an unreleased migration, above) uses its own database instead: of
  `db.path` and `server.name`, the one set closer to the command wins, and one layer may not set both.
- **`bin/gad` talks to a server only if both speak a protocol in common.** A branch that changes an `/api/v1` call in a
  way an older gad would get wrong raises `api.Protocol` and adds it to `api.Protocols` (`go/api/machines.go`);
  against a server that doesn't answer it, gad says which side to update.
- **To try the client daemon,** run `bin/gad daemon poll` with the `GAD_HOME` that joined the throwaway server:
  `bin/gad daemon start` needs an installed release, and would replace your own daemon.
- **To try it on one machine,** run a throwaway server on this worktree's ports with its own database
  (`bin/gad serve --api-port <a port from bin/wt ports> --db /tmp/srv.db`) and point another `GAD_HOME` at that port; `go/remote_e2e_test.go`
  does the same with two machines.

### The logs: `.config/gad/logs/gad.log`

- **Where a log goes depends on the binary's location, not on any config.** A binary inside a
  repo that has `.config/gad/` logs there; any other binary logs to `~/.config/gad/logs/`. So
  `bin/gad` logs to `.config/gad/logs`, and the installed gad logs globally, even while working in
  this repo.
- **Each command writes a `start` line and an `end` line** (JSON), plus any `gad:` warning or
  error it printed. The start and end lines name the command and the flags it parsed, never their
  values. The copied `gad:` lines are as printed (cut to 500 characters), so an error can quote
  input, such as a reference that wasn't found.
- **`gad serve` also writes a `Request received` line for each HTTP request,** like a load balancer's access
  log, with no bodies or cookies, and lines for each agent it starts. Both also show in its terminal
  (`docs/cli.md`, "Logs").
- **A handover shows in both logs:**
  - the installed gad writes any delegation warning to the global log, before it execs;
  - `bin/gad` records `delegated_from` on every line.
- **Rotation:** a log rotates when it is over `log.max_size_mb` (default 5) or its first line is older than
  `log.rotate_hours` (default 24): `gad.log` becomes `gad.log.1` and older ones shift up. Anything past `log.max_backups`
  (default 3), or older than that many windows, is deleted. A server's `poll.log` (the client daemons' polls) does the
  same with `log.poll_rotate_hours` (3) and `log.poll_max_backups` (1). `max_backups = 0` deletes a full log instead.

### The ports: `.config/gad/env`

Each worktree has 10 ports of its own, so several can serve at once and each keeps its address:

| Checkout          | Ports     | Web page (`bin/gad serve`)   | API               |
|-------------------|-----------|------------------------------|-------------------|
| The main checkout | 8000-8009 | 8000                         | 8001              |
| First worktree    | 8010-8019 | 8010                         | 8011              |
| Second worktree   | 8020-8029 | 8020                         | 8021              |

- **`bin/wt add` picks them:** the lowest 10 no other worktree has, up to 8999. A worktree made
  another way gets its own on its first `bin/gad serve` or `bin/wt ports`.
- **They're kept in `.config/gad/env`** (gitignored), as `GAD_PORT_BASE`, `GAD_UI_PORT` and
  `GAD_API_PORT`. Until that file is deleted they don't change. Removing the worktree frees them.
- **`bin/wt list` shows every worktree's,** and `bin/wt ports` prints this one's.
- **gad reads `GAD_UI_PORT` and `GAD_API_PORT` from the file,** as `serve.port` and `serve.api_port`, and only in a
  trusted repo. `GAD_PORT_BASE` is for `bin/wt`. In dev mode, Vite has the page's port and gad the API's
  (`docs/web-page.md`).
- **Another clone of the repo** doesn't know about this one's worktrees, and starts at 8000 too.
- **The range is set in `bin/wt`** (`PORT_FIRST`, `PORT_LAST`).

## Env vars

| Var                  | Effect                                                                    |
|----------------------|---------------------------------------------------------------------------|
| `GAD_DB`             | overrides `db.path` (relative to the cwd)                                  |
| `GAD_ACTOR`          | overrides `identity.actor`                                                |
| `GAD_LOG_LEVEL`      | overrides `log.level`                                                     |
| `GAD_UI_PORT`        | overrides `serve.port` (the page), and `.config/gad/env`                  |
| `GAD_API_PORT`       | overrides `serve.api_port`, and `.config/gad/env`                         |
| `GAD_SERVE_PLAIN`    | `bin/gad serve` without dev mode: the page as last built                  |
| `GAD_HOME`           | moves the global dir (config, global db, global logs)                      |
| `GAD_DELEGATED`      | set by a handover to stop a second one; set it yourself to run exactly the binary you typed |
| `GAD_DELEGATED_FROM` | set by a handover: the binary that handed over (shown by `config show` and in logs) |

Flags (`--db`, `--actor`) beat env vars. Env vars beat the repo config, the repo config beats the
global config, and the global config beats the built-in defaults.

## Worktrees

`bin/wt` creates worktrees either next to the repo (`~/code/gad-<branch>`) or under
`.claude/worktrees/`. Each worktree checks out its own `.config/gad/config.toml`, so each one has
its own setup:

- **Binary:** `<worktree>/bin/gad`, built by `make dev` or `make gad`.
- **Database:** the shared `~/.config/gad/gad.db`, so a new worktree sees every plan at once.
- **Logs:** `<worktree>/.config/gad/logs/`.
- **Ports:** `<worktree>/.config/gad/env`, 10 for each worktree (see "The ports" above).
- **Trust:** a worktree is covered as long as it sits under a `trusted_dirs` entry, which
  `~/code` is for both kinds.

To set one up:

```sh
bin/wt add feat/my-thing && cd ../gad-featMyThing
make dev                        # build gad, then load plans into the checkout's own database (--db repo)
```

- **Which database:** `make dev` passes `--db repo` to every command, so it uses the checkout's own
  `.config/gad/gad.db` (see "The database") and a migration that isn't released yet doesn't stop it.
  See its page with `bin/gad serve --db repo`.
- **Which plans:** each `plans/*.md` in the checkout; this repo commits none, so there's usually nothing to
  load. To name some: `make dev PLAN="plans/a.md plans/b.md"`. A plan file it loads stays as it is, except one
  with edits that aren't committed, or with no version in its title line yet; those get a new version there,
  to commit with your work.
- **Running it again** rebuilds gad and loads only the plans the database doesn't have.

`make dev-shared` does the same on the shared database, once the checkout's migrations are released. A plan
named is pushed even when it's already there, which brings that file up to date with the database. It stops
if `GAD_DB` or the config points at the checkout's own database, or if the shared database doesn't exist yet:
only an installed gad may create it.

Agents use the database gad picks from where they run, and don't ask (AGENTS.md, Local setup and worktrees). A worktree that
hasn't rebased past the switch (2026-12-05) still has `db.path` in its config, and so its own database,
until it does.

## Tests and CI

- **Unit tests** build an `Env` without a config, so they never read your config files.
- **The end-to-end tests** run the built binary (`go/e2e_test.go` `gadEnv`) with:
  - `GAD_HOME` and `GAD_DB` pointing into a temp dir;
  - `GAD_DELEGATED=1`;
  - `XDG_CONFIG_HOME` cleared.

  They never read `~/.config/gad`, never hand over to `bin/gad`, and never touch the shared database
  or a checkout's `.config/gad/gad.db`.
- **`make test-docker`** runs a gad server and two machines as Linux containers, each with its own hostname,
  home and checkout, behind a TLS proxy (`utils/make/docker-machines.sh`). It needs
  Docker, so neither `make ci` nor CI runs it: run it after a change to how machines talk to a server. `KEEP=1`
  leaves them running, with the server's page on this worktree's ninth port.
- **CI** builds gad into `$RUNNER_TEMP` and runs it in the repo, where `bin/gad` isn't built. Each
  run prints one `isn't built` warning, which is expected.

## Common tasks

```sh
make dev                         # set up a new worktree or clone on its own database (see Worktrees)
make gad                         # rebuild the local binary
gad config show                  # what's in effect: settings and their sources; runtime: mode (local or global), exe, built_in, delegated_from, log_dir
gad config logs -n 20            # this binary's recent log lines
GAD_DELEGATED=1 gad plans list   # run the installed gad itself, without handing over
gad config init                  # write ~/.config/gad/config.example.toml (and config.toml if missing)
gad config init --repo           # start a .config/gad/config.toml in another repo
```

## Trying requests with real agents

Agents run as you, with a full shell and your Claude plan's limits, so ask before starting them. Use made-up repos and a
database file of their own, and run the server as the background one runs: outside any repo, with `GAD_DAEMON=1`.

```sh
T=$(mktemp -d) && mkdir "$T/home" "$T/out" && git init -q "$T/shop"    # commit a file or two in shop
GAD=$PWD/bin/gad
export GAD_HOME=$T/home GAD_DB=$T/e2e.db GAD_DELEGATED=1
(cd "$T/shop" && "$GAD" plans create < plan.md)    # run in the repo, so gad knows where its code is
(cd "$T/out" && GAD_DAEMON=1 "$GAD" serve --port <a port from bin/wt ports> --api-port <another>)
```

Run it in a shell of its own, which keeps the `export` off your other commands. `plan.md` needs the sections of a plan
file, `## Task List` among them.

## Code generation and checks

```sh
make tools      # install the pinned sqlc
make generate   # regenerate go/internal/store/db from the SQL (keep queries/*.sql ASCII: sqlc
                # expands t.* by byte offset, and a multi-byte character in a comment breaks it)
make check      # before a commit: format, lint, vet, sql-check, sqlc diff, go test ./...
make ci         # at the end of a phase, after the push: make check's checks plus migrations, go mod tidy and verify,
                # and the tests with -race, which CI runs only weekly. CI and how to
                # reproduce each step locally: utils/git_hooks/README.md, "CI"
utils/checks/corpus-check.sh <plans-dir>   # draft appendices, then gad plans validate every plan
go -C go run ./internal/withdraft ../plans/x.md # print a plan with its drafted appendices added
GAD_CORPUS=/dir1:/dir2 go -C go test ./internal/mdplan -run RoundTripCorpus   # markdown round trip
```

## Troubleshooting

| Symptom                                                    | Cause and fix                                                                     |
|------------------------------------------------------------|-----------------------------------------------------------------------------------|
| `gad: warning: … isn't built; running …`                   | `bin/gad` doesn't exist: run `make gad`                                             |
| `gad: warning: … is untrusted: … isn't under delegation.trusted_dirs …` | add the repo, or a parent, to `trusted_dirs` in `~/.config/gad/config.toml`; until then only an in-repo `db.path` applies |
| `gad: config: …: unknown key …` from the installed gad      | can't happen on handover (it reads leniently); seen when the repo is untrusted or `bin/gad` isn't built, so the installed gad runs the command itself: build `bin/gad` or update the installed gad |
| `plans list` is missing plans in a worktree                | its config still sets `db.path` (it hasn't rebased past 2026-12-05, or it has an unreleased migration): rebase, or see "The database" |
| `plans list` is empty in another repo                      | it lists that repo's plans: `gad plans list --all-repos` shows every repo's       |
| `gad: config: …/.gad is now …/.config/gad`                 | the checkout's untracked files (database, logs, ports) are still in the old folder: stop any `gad serve` and run the command it prints |
| `gad: config: …: unknown key …`                            | a typo in a config file; the message names the file and lists the allowed keys      |
| `… is at version N, but this gad only knows versions up to M` | a newer gad upgraded the database: update this gad, or run `make gad` if it's this repo's build |
| `… is the shared database … Only an installed gad may do that` | the shared database doesn't exist yet (run the command with the installed gad, `GAD_DELEGATED=1 gad …`), or this checkout's build has a migration it doesn't. If it's in a release, install that (`docs/releasing.md`), then `GAD_DELEGATED=1 gad plans list`; if not, give the checkout its own database |
| `unknown key update` from a build in a checkout            | it's from before `[update]` existed: rebase the branch and run `make gad`, or take `[update]` out of `~/.config/gad/config.toml` (its defaults need no section) |
| Changes to the code don't show up                          | the handover runs `bin/gad` as last built: run `make gad`                            |
| `config show` gives `delegated_from: ""`                   | you ran `bin/gad` directly, or the installed gad didn't hand over (see its warning)   |
