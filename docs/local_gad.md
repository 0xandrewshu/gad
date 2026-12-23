# Local gad: this repo's own binary, config and database

When you work on gad itself, you want the gad you're changing: a fresh build, its own logs, and a database
of its own that its migrations can't spoil for anyone else. The plans of every other repo stay in the database they all
share, which only the stable, installed gad may create or upgrade. This doc explains how the pieces fit together to do that.

Reference for every key:
`docs/config.example.toml`. User-facing summary: `docs/cli.md`, "Config, database and logs".

## The two setups at a glance

|                 | Global setup (every other repo)        | Local setup (this repo)                                    |
|-----------------|----------------------------------------|------------------------------------------------------------|
| Binary          | the gad on your PATH, such as `~/.local/bin/gad` | `bin/gad`, built by `make gad` (gitignored)             |
| Config          | `~/.config/gad/config.toml`            | `.config/gad/config.toml` (this checkout's own, gitignored), on top of the global one |
| Database        | `~/.config/gad/gad.db`, shared         | `.config/gad/gad.db` (gitignored), which starts as a copy of the shared one |
| Logs            | `~/.config/gad/logs/gad.log`           | `.config/gad/logs/gad.log` (gitignored)                           |
| Who decides     | built-in defaults and the global config | `.config/gad/config.toml`'s `binary.path`; the binary's location for logs and the database |

```text
~/.config/gad/                          ~/code/gad/                      (this repo)
├── config.toml   trusted_dirs ───────┐ ├── bin/gad          ← make gad   (binary.path)
├── gad.db        every repo's plans  │ ├── .config/gad/
└── logs/gad.log  installed gad's log │ │   ├── config.example.toml  committed template
                                      │ │   ├── config.toml  this checkout's own
                                      │ │   ├── gad.db       bin/gad's database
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
 │      an untrusted repo keeps only an in-repo db.path or db.use, with a warning
 ├─ 4. open its log, beside the binary: ~/.config/gad/logs/gad.log
 │
 └─▶ bin/gad plans list           (same args, stdin/stdout/stderr, and exit code;
      │                            env adds GAD_DELEGATED=1, GAD_DELEGATED_FROM=~/.local/bin/gad)
      ├─ 1–2. GAD_DELEGATED is set → run here
      ├─ 3. strict load: same layers; unknown keys are an error here
      ├─ 4. open its log, beside *this* binary: .config/gad/logs/gad.log
      └─ 5. run the command against this checkout's .config/gad/gad.db, which it makes as a copy
            of ~/.config/gad/gad.db if it's missing
```

Running `bin/gad` directly skips the handover. The config and database are the same either way: the database
follows the build that runs the command, not what you typed.

## The pieces and how they connect

### `.config/gad/config.toml` (this checkout's own)

It's every setting of this checkout, and git ignores it. `bin/wt` writes it from the committed
`.config/gad/config.example.toml` when it gives the checkout its ports (`bin/wt add`, `bin/wt ports`, `make dev`), then
leaves it to you:

```toml
[binary]
path = "bin/gad"             # → <repo>/bin/gad, the make gad output

[log]
level = "debug"

[serve]
port = 8040                  # this checkout's ports, from bin/wt
api_port = 8041
# agents = true              # this checkout's server runs agents; off when left out
```

- **It's the one place for this checkout's settings.** A setting doesn't come from an env file, and the env vars that
  override settings are deprecated: each one set prints a warning ("Env vars", below).
- **Relative paths resolve from the repo root**, the directory that holds `.config/gad/`, not from
  `.config/gad/` itself.
- **Every key is optional.** A key it leaves out comes from the global config, then from the
  built-in default, except `serve.agents`, which is off when it's left out. It leaves out `[db]`, so the build decides the
  database (see "Which database gad uses").
- **It can't set `delegation.trusted_dirs`.** A repo can't trust itself, so gad rejects that key here.
- **gad finds it by walking up from the working directory**, stopping before `$HOME`, so it
  applies in every subdirectory of the repo. It's ignored when you work outside the repo, except that this repo's
  `bin/gad`, run there by its full path, still uses this checkout's database, or the one that `[db]` or `[server]` here picks.

### `~/.config/gad/config.toml` (yours, not in the repo)

```toml
[delegation]
trusted_dirs = ["~/code"]
```

- **The only setting the local setup needs from it is `trusted_dirs`.** Without it, this repo is
  untrusted. The installed gad doesn't hand over to `bin/gad`; it runs itself, warns on every
  command, and applies only `[db]` from `.config/gad/config.toml`: `use`, or a `path` inside the repo.
  It ignores `binary.path` and `log.level`.
- **A listed directory trusts every repo and worktree under it.** Paths are compared whole
  folder by folder, with symlinks resolved, so `~/code` doesn't trust `~/code-old`. A repo inside
  another git repo there isn't trusted, so a clone in this checkout's `tmp/` can't run its own
  build, but this checkout's worktrees are, even in `.claude/worktrees/`.
- **Why the trust check exists:** a repo can commit its `config.toml` (this one doesn't), so without it, any
  repo you clone could make your gad run a program it ships.
- `$GAD_HOME` moves the whole global directory. `$XDG_CONFIG_HOME/gad` is used when it's set.

### The binary: `bin/gad`

- **Built by `make gad`**, gitignored, and rebuilt whenever you want your changes live.
- **It never updates itself.** `gad update` in this repo updates the installed gad, and so does the
  automatic update, which the installed gad starts before it hands the command over.
- **If it's missing** (a fresh clone, or a worktree before its first `make gad`), the installed
  gad warns and runs itself against the repo's config and the shared database. Run `make gad` before relying on it.
- **The skills** (`/plan-create`, `/update-tasks` and the others) call `gad`, or `bin/gad` when no
  gad is on PATH. Both end up running `bin/gad` here: one by handing over, the other directly.

### The databases: this checkout's own, and the shared one

A gad built here uses this checkout's own database by default, and the installed gad uses the one every checkout and repo
shares ("Which database gad uses", below, has every case).

**This checkout's own, `.config/gad/gad.db`** (gitignored):

- **It starts as a copy of the shared one,** made by the first command that needs it, also one that only reads. From then
  on `bin/gad` migrates it when the checkout has a new migration, so one that isn't released never touches the shared one.
- **What you store in it stays in it.** Plans, tasks, questions and answers made with `bin/gad` don't show on the page of the
  installed gad, and are deleted with the worktree.
- **`/gad-respond` here listens to it too,** and so does the session `bin/gad respond` opens, which runs `bin/gad`. It hears
  what you send on this checkout's page (`bin/gad serve`), not on the installed gad's.
  Claude Code runs your own copy of the skill, in `~/.claude/skills`, before this repo's, so `bin/gad respond` refuses
  when that copy isn't this build's (or start it anyway with `--any-skill`).
- **`bin/gad serve` brings it up to date first** when the shared one has writes it lacks: it backs up the copy, then replaces
  what's in it. It leaves it alone, with a warning, when another gad has it open, or when it has writes of its own. A
  few small things, such as a request's priority, don't count as a write: only the backup has those.
  Nor does an update of a request here when the shared one has a later update of the same request.
- **No other machine can use a server on the copy** until it joins that one: the copy leaves out the tokens and the unused
  invites of the shared server. `gad machines invite` with `bin/gad` makes a code for it.
- **What was waiting for an agent when the copy was made stays with the shared one's agents.** The copy marks it, and then
  `bin/gad serve`, a session that listens here and `bin/gad tasks next` all leave it alone, and the page says that it waits in
  the shared gad. That's a reply you sent to an agent, a question that's checked before you see it, a request and a message on
  one. Change it on this checkout's page (another answer, a new message) and it's this one's. The shared gad still does its
  own copy of the work too.
- **Its server's agents have a setting of their own.** `bin/gad serve` starts agents only with `agents = true` under
  `[serve]` in this checkout's `.config/gad/config.toml`, whatever `serve.agents` says in the global config. That one is for
  the installed gad's server, which doesn't read this checkout's. A checkout pointed at the shared database (below) goes by
  the global one, so two servers never both run agents on the same work. Restart the server after a change.
- **To replace it yourself,** stop what uses it and run `gad db copy-global --force`, which drops what was saved only in it.
  `gad db clear-repo` deletes it, and the next command makes a new copy.

**The shared one, `~/.config/gad/gad.db`:**

- **To use it from here:** `--db global` for one command (`bin/gad serve --db global`), or `gad db set-config global` for all
  of them, which writes `use = "global"` under `[db]` in `.config/gad/config.toml`. `gad db set-config default` takes that
  out again. `GAD_DELEGATED=1 gad … --db global` does it with the installed gad, which
  uses the shared one by itself only while this repo's config doesn't say `use = "repo"`.
- **Only an installed gad may create or upgrade it**: a checkout's
  migration may never be merged, and every other gad would then refuse the database. A checkout's
  `bin/gad` refuses to, and so do `make db`, `make db-down` and `make db-redo` (`Makefile`, `not-shared`).
  Install the release first (`docs/releasing.md`). To create it, store a plan with the installed gad
  (`GAD_DELEGATED=1 gad sync push <file> --db global`), or restore a backup (`gad db backup-restore`); a command that only
  reads, such as `plans list`, creates nothing. To bring it up to a new release: `GAD_DELEGATED=1 gad plans list --db global`.
  `--db global` matters when this checkout's config says `use = "repo"`, which the installed gad follows too.

**Both:**

- `gad plans list` and `gad blockers list` show the repo you run them in, and `--all-repos` every repo's, while `gad serve`
  shows every repo's.
- **Upgrades** back a database up first, to `gad.db.bak-migration-<day>-v<old version>`, and the first write of each day
  to `gad.db.bak-day-<date>`, beside it. Only the shared one's go to `db.backup_folder`, when that's set. `gad db backup`
  makes one when you ask (`docs/cli.md`, "Backups").

### Which database gad uses

The first of these that is set decides:

1. `--db global`, `--db repo` or `--db <path>`, then `GAD_DB` (deprecated).
2. `[db]` in the checkout's `.config/gad/config.toml`: `path`, or `use = "global"` or `"repo"`.
3. The build: a local build uses the local database, an installed gad the global one.

Whether a local database exists never changes which one is used, only whether gad has to create it first. `gad config show`
prints the one in effect as `db.path`, with what decided it (`build` for the third), and both paths under `runtime`.

- **Local build:** a gad built in a checkout, also when `gad` hands over to it. **Installed:** any other gad.
- **Local database:** the checkout's `.config/gad/gad.db`. **Global:** the shared `~/.config/gad/gad.db`. A path to anywhere
  else (`db.path`, `GAD_DB` or `--db`) is used as it is: gad never copies to it or refreshes it.
- **Same as #:** the first row with the same three outputs. A dash marks the first of its group.

| #  | In: Local build? | In: `--db global`? | In: Config | In: Has local DB? | Out: Use DB | Out: Copy global? | Out: Migrate? | Same as # |
|----|------------------|--------------------|------------|-------------------|-------------|-------------------|---------------|-----------|
| 1  | Yes              | Yes                | Default    | Yes               | Global      | No                | Never         | –         |
| 2  | Yes              | Yes                | Default    | No                | Global      | No                | Never         | 1         |
| 3  | Yes              | Yes                | Local      | Yes               | Global      | No                | Never         | 1         |
| 4  | Yes              | Yes                | Local      | No                | Global      | No                | Never         | 1         |
| 5  | Yes              | Yes                | Global     | Yes               | Global      | No                | Never         | 1         |
| 6  | Yes              | Yes                | Global     | No                | Global      | No                | Never         | 1         |
| 7  | Yes              | No                 | Default    | Yes               | **Local**   | No                | If needed     | –         |
| 8  | Yes              | No                 | Default    | No                | **Local**   | **Yes**           | If needed     | –         |
| 9  | Yes              | No                 | Local      | Yes               | **Local**   | No                | If needed     | 7         |
| 10 | Yes              | No                 | Local      | No                | **Local**   | **Yes**           | If needed     | 8         |
| 11 | Yes              | No                 | Global     | Yes               | Global      | No                | Never         | 1         |
| 12 | Yes              | No                 | Global     | No                | Global      | No                | Never         | 1         |
| 13 | No               | Yes                | Default    | Yes               | Global      | No                | If needed     | –         |
| 14 | No               | Yes                | Default    | No                | Global      | No                | If needed     | 13        |
| 15 | No               | Yes                | Local      | Yes               | Global      | No                | If needed     | 13        |
| 16 | No               | Yes                | Local      | No                | Global      | No                | If needed     | 13        |
| 17 | No               | Yes                | Global     | Yes               | Global      | No                | If needed     | 13        |
| 18 | No               | Yes                | Global     | No                | Global      | No                | If needed     | 13        |
| 19 | No               | No                 | Default    | Yes               | Global      | No                | If needed     | 13        |
| 20 | No               | No                 | Default    | No                | Global      | No                | If needed     | 13        |
| 21 | No               | No                 | Local      | Yes               | **Local**   | No                | If needed     | 7         |
| 22 | No               | No                 | Local      | No                | **Local**   | **Yes**           | If needed     | 8         |
| 23 | No               | No                 | Global     | Yes               | Global      | No                | If needed     | 13        |
| 24 | No               | No                 | Global     | No                | Global      | No                | If needed     | 13        |

That leaves four results:

| Group | Rows         | Count | Result                               |
|-------|--------------|-------|--------------------------------------|
| 1     | 1–6, 11–12   | 8     | Use global, never migrate it         |
| 7     | 7, 9, 21     | 3     | Use local                            |
| 8     | 8, 10, 22    | 3     | Copy global to local, then use local |
| 13    | 13–20, 23–24 | 10    | Use global, migrate it if needed     |

Edge cases, by the rows they can happen in:

| Rows         | Edge case                                      | Behavior                                                                              |
|--------------|------------------------------------------------|---------------------------------------------------------------------------------------|
| 1–6, 11–12   | Global is older than this build                | Refuse: only an installed gad may migrate it (as now)                                 |
| 1–6, 11–12   | Global is newer than this build                | Refuse; say to rebase                                                                 |
| 7, 9         | Local is newer than this build                 | Refuse, and print the command that replaces it                                        |
| 7, 9         | Local has fallen behind global                 | `bin/gad serve` refreshes it at startup, unless it's in use or has changes of its own |
| 8, 10, 22    | There's no global DB to copy                   | Start with an empty local DB                                                          |
| 8, 10, 22    | Global is newer than this build                | Don't copy; say to rebase, or in row 22 to update gad                                 |
| 7–10         | `bin/gad` is run from another project's folder | Use the local DB of the checkout it was built in, never one in that project           |
| 7–10         | The global config picks a gad server           | Local wins over the server; `GAD_SERVER`, `--server` or the checkout's own config beat it |
| 13–20, 23–24 | The installed gad is a prerelease              | Refuse instead of migrating global (as now)                                           |
| 22           | The repo isn't a gad checkout                  | Don't copy: the first write creates an empty one (as now)                             |

**Why row 22 copies only in a gad checkout:** the global database holds every repo's plans, and a copy in another project's
folder could be committed by accident. gad also honors a `db.path` inside a repo that isn't trusted, so running it in a
cloned repo would be enough to make the copy. A gad checkout here is a trusted repo whose config sets `binary.path`;
`trusted_dirs` alone doesn't tell, since it often covers every project in a folder.

**Why global is `use = "global"` and not a path:** an installed gad from before that key refuses the config, which says what's
wrong. It would take `path = "global"` for a file of that name, and quietly start an empty database.

### With a gad server on another machine

- **An installed gad uses the server its global config picks** (`[server] name`, with `[servers.<name>] url`), or one set
  with `GAD_SERVER`, after the machine has joined it (`docs/servers.md`). Commands
  then go to the server's database, not `~/.config/gad/gad.db`, and `gad config show` says so under
  `server.name` and `runtime.server_url`.
- **A gad built in a checkout doesn't follow the global choice:** it uses the checkout's own database. To send it to the
  server, set `GAD_SERVER` or pass `--server`. Of `db.path` and `server.name`, the one set closer to the command wins
  (the build counts as closer than the global config), and one layer may not set both.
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

### The ports: `[serve]` in `.config/gad/config.toml`

Each worktree has 10 ports of its own, so several can serve at once and each keeps its address:

| Checkout          | Ports     | Web page (`bin/gad serve`)   | API               |
|-------------------|-----------|------------------------------|-------------------|
| The main checkout | 8000-8009 | 8000                         | 8001              |
| First worktree    | 8010-8019 | 8010                         | 8011              |
| Second worktree   | 8020-8029 | 8020                         | 8021              |

- **`bin/wt add` picks them:** the lowest 10 no other worktree has, up to 8999. A worktree made
  another way gets its own on its first `bin/gad serve` or `bin/wt ports`.
- **They're kept as `port` and `api_port` under `[serve]`** in the checkout's `.config/gad/config.toml`, which gad reads
  as it does any setting. `port` is the first of the 10. Until you take them out they don't change. Removing the
  worktree frees them. In dev mode, Vite has the page's port and gad the API's (`docs/web-page.md`).
- **`bin/wt list` shows every worktree's,** and `bin/wt ports` prints this one's `[serve]` lines.
- **A checkout set up before they moved there** has them in `.config/gad/env`, which gad no longer reads: it warns, and
  `bin/wt ports` moves them, with a `GAD_SERVE_AGENTS` line as `agents`, then deletes the file. A branch from before
  the move still commits its `config.toml`, so there `bin/wt` keeps writing the env file, which that branch's gad reads.
- **Another clone of the repo** doesn't know about this one's worktrees, and starts at 8000 too.
- **The range is set in `bin/wt`** (`PORT_FIRST`, `PORT_LAST`).

## Env vars

Settings go in a `config.toml`. The env vars that override one still work, but are deprecated: each one set prints a
warning naming the flag or key to use, and a later release won't read them. An agent that `gad serve` starts gets none:
its server sets `GAD_DB`, `GAD_SERVER` and `GAD_ACTOR` for it, to keep it on that server's database.

| Var                  | Effect                                                                    |
|----------------------|---------------------------------------------------------------------------|
| `GAD_DB`             | deprecated: overrides `db.path` (relative to the cwd); use `--db`          |
| `GAD_SERVER`         | deprecated: overrides `server.name`                                       |
| `GAD_ACTOR`          | deprecated: overrides `identity.actor`; use `--actor`                     |
| `GAD_LOG_LEVEL`      | deprecated: overrides `log.level`                                         |
| `GAD_UI_PORT`        | deprecated: overrides `serve.port` (the page); use `--port`               |
| `GAD_API_PORT`       | deprecated: overrides `serve.api_port`; use `--api-port`                  |
| `GAD_SERVE_PLAIN`    | `bin/gad serve` without dev mode: the page as last built                  |
| `GAD_HOME`           | moves the global dir (config, global db, global logs)                      |
| `GAD_DELEGATED`      | set by a handover to stop a second one; set it yourself to run exactly the binary you typed |
| `GAD_DELEGATED_FROM` | set by a handover: the binary that handed over (shown by `config show` and in logs) |

Flags (`--db`, `--actor`) beat env vars. Env vars beat the repo config, the repo config beats the
global config, and the global config beats the built-in defaults.

## Worktrees

`bin/wt` creates worktrees either next to the repo (`~/code/gad-<branch>`) or under
`.claude/worktrees/`. Each worktree has its own `.config/gad/config.toml`, written from the template, so each one has
its own setup:

- **Binary:** `<worktree>/bin/gad`, built by `make dev` or `make gad`.
- **Database:** `<worktree>/.config/gad/gad.db`. It starts as a copy of the shared one, so a new worktree sees every plan,
  and what its gad stores stays there.
- **Logs:** `<worktree>/.config/gad/logs/`.
- **Ports:** `[serve]` in `<worktree>/.config/gad/config.toml`, 10 for each worktree (see "The ports" above).
- **Trust:** a worktree is covered as long as it sits under a `trusted_dirs` entry, which
  `~/code` is for both kinds.

To set one up:

```sh
bin/wt add feat/my-thing && cd ../gad-featMyThing
make dev                        # build gad, then load plans into the checkout's own database
```

- **Which database:** the checkout's own `.config/gad/gad.db` (see "The databases"), whatever `GAD_DB` and the config say.
  See its page with `bin/gad serve`.
- **Which plans:** each `plans/*.md` in the checkout; this repo commits none, so there's usually nothing to
  load. To name some: `make dev PLAN="plans/a.md plans/b.md"`. A plan file it loads stays as it is, except one
  with edits that aren't committed, or with no version in its title line yet; those get a new version there,
  to commit with your work.
- **Running it again** rebuilds gad and loads only the plans the database doesn't have.

`make dev-shared` does the same on the shared database, once the checkout's migrations are released. A plan
named is pushed even when it's already there, which brings that file up to date with the database. It stops
if the shared database doesn't exist yet: only an installed gad may create it.

Agents use the database gad picks from where they run, and don't ask (AGENTS.md, Local setup and worktrees).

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
gad config show                  # what's in effect: settings and their sources; runtime: mode (local or global), exe, built_in, delegated_from, shared_db, local_db, log_dir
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
| `gad: warning: … is untrusted: … isn't under delegation.trusted_dirs …` | add the repo, or a parent, to `trusted_dirs` in `~/.config/gad/config.toml`; until then only an in-repo `db.path`, or `db.use`, applies |
| `gad: config: …: unknown key …` from the installed gad      | can't happen on handover (it reads leniently); seen when the repo is untrusted or `bin/gad` isn't built, so the installed gad runs the command itself: build `bin/gad` or update the installed gad |
| `plans list` is missing plans in this repo                 | `bin/gad` uses this checkout's own database, a copy that has fallen behind: run `bin/gad serve`, or `gad db copy-global --force` to drop what's only in it. To look in the shared one: `--db global` |
| A plan you stored here isn't on the usual page             | it's in this checkout's own database: run `bin/gad serve`, or store it with `--db global` |
| `… is behind the shared one, and stays so because …`       | `bin/gad serve` couldn't bring this checkout's database up to date. The message says why, and what to run |
| `plans list` is empty in another repo                      | it lists that repo's plans: `gad plans list --all-repos` shows every repo's       |
| `gad: config: …/.gad is now …/.config/gad`                 | the checkout's untracked files (database, logs, ports) are still in the old folder: stop any `gad serve` and run the command it prints |
| `gad: config: …: unknown key …`                            | a typo in a config file; the message names the file and lists the allowed keys      |
| `… is at version N, but this gad only knows versions up to M` | a newer gad upgraded the database: update this gad. This repo's build says instead to rebase (the shared one) or to copy again (the checkout's own, after a build of another branch) |
| `… is the shared database … Only an installed gad may do that` | the shared database doesn't exist yet (run the command with the installed gad, `GAD_DELEGATED=1 gad …`), or this checkout's build has a migration it doesn't. If it's in a release, install that (`docs/releasing.md`), then `GAD_DELEGATED=1 gad plans list --db global`; if not, use the checkout's own database, the default |
| `unknown key update` from a build in a checkout            | it's from before `[update]` existed: rebase the branch and run `make gad`, or take `[update]` out of `~/.config/gad/config.toml` (its defaults need no section) |
| Changes to the code don't show up                          | the handover runs `bin/gad` as last built: run `make gad`                            |
| `config show` gives `delegated_from: ""`                   | you ran `bin/gad` directly, or the installed gad didn't hand over (see its warning)   |
