# Local gad: this repo's own binary, config and database

When you work on gad itself, you want the gad you're changing: a fresh build, its own database,
and its own logs. Your plans for every other repo should stay on the stable, installed gad and the
global database. This doc explains how the pieces fit together to do that.

Reference for every key:
`docs/config.example.toml`. User-facing summary: README, "Config, database and logs".

## The two setups at a glance

|                 | Global setup (every other repo)        | Local setup (this repo)                                    |
|-----------------|----------------------------------------|------------------------------------------------------------|
| Binary          | the gad on your PATH, such as `~/.local/bin/gad` | `./gad`, built by `make gad` (gitignored)             |
| Config          | `~/.config/gad/config.toml`            | `.gad/config.toml` (committed), on top of the global one   |
| Database        | `~/.config/gad/gad.db`                 | `.gad/gad.db` (gitignored)                                 |
| Logs            | `~/.config/gad/logs/gad.log`           | `.gad/logs/gad.log` (gitignored)                           |
| Who decides     | built-in defaults and the global config | `.gad/config.toml`'s `binary.path` and `db.path`; the binary's location for logs |

```text
~/.config/gad/                          ~/code/gad/            (this repo)
├── config.toml   trusted_dirs ───────┐ ├── gad              ← make gad   (binary.path)
├── gad.db        other repos' plans  │ ├── .gad/
└── logs/gad.log  installed gad's log │ │   ├── config.toml  committed
                                      │ │   ├── gad.db       this repo's plans   (db.path)
                                      └─┼─▶ └── logs/gad.log  ./gad's log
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
 │      ./gad missing or not executable?         → warn "isn't built", run here
 │      ./gad is this very binary?               → run here
 │      otherwise                                → exec ./gad
 ├─ 3. (running here) strict load: ~/.config/gad/config.toml, then .gad/config.toml;
 │      an untrusted repo keeps only an in-repo db.path, with a warning
 ├─ 4. open its log, beside the binary: ~/.config/gad/logs/gad.log
 │
 └─▶ ./gad plans list             (same args, stdin/stdout/stderr, and exit code;
      │                            env adds GAD_DELEGATED=1, GAD_DELEGATED_FROM=~/.local/bin/gad)
      ├─ 1–2. GAD_DELEGATED is set → run here
      ├─ 3. strict load: same layers; unknown keys are an error here
      ├─ 4. open its log, beside *this* binary: .gad/logs/gad.log
      └─ 5. run the command against db.path = .gad/gad.db
```

Running `./gad` directly skips the handover. The config and database are the same either way,
because they depend on the working directory, not on which binary you typed.

## The pieces and how they connect

### `.gad/config.toml` (committed)

```toml
[binary]
path = "gad"          # → <repo>/gad, the make gad output

[db]
path = ".gad/gad.db"  # → <repo>/.gad/gad.db

[log]
level = "debug"
```

- **Relative paths resolve from the repo root**, the directory that holds `.gad/`, not from
  `.gad/` itself.
- **Every key is optional.** A key it leaves out comes from the global config, then from the
  built-in default. Without `db.path`, for example, this repo would use the global database.
- **It can't set `[delegation]`.** A repo can't trust itself, so gad rejects that table here.
- **gad finds it by walking up from the working directory**, stopping before `$HOME`, so it
  applies in every subdirectory of the repo. It's ignored when you work outside the repo, even
  if you run this repo's `./gad` by its full path.

### `~/.config/gad/config.toml` (yours, not in the repo)

```toml
[delegation]
trusted_dirs = ["~/code/apps"]
```

- **The only setting the local setup needs from it is `trusted_dirs`.** Without it, this repo is
  untrusted. The installed gad doesn't hand over to `./gad`; it runs itself, warns on every
  command, and applies only `.gad/config.toml`'s `db.path`, since that path is inside the repo.
  It ignores `binary.path` and `log.level`.
- **A listed directory trusts every repo and worktree under it.** Paths are compared whole
  folder by folder, with symlinks resolved, so `~/code/app` doesn't trust `~/code/apps`.
- **Why the trust check exists:** `binary.path` lives in a committed file, so without it, any
  repo you clone could make your gad run a program it ships.
- `$GAD_HOME` moves the whole global directory. `$XDG_CONFIG_HOME/gad` is used when it's set.

### The binary: `./gad`

- **Built by `make gad`**, gitignored, and rebuilt whenever you want your changes live.
- **If it's missing** (a fresh clone, or a worktree before its first `make gad`), the installed
  gad warns and runs itself against the repo's config and database. An old installed gad might
  not understand a schema that a newer `./gad` migrated. Run `make gad` before relying on it.
- **The skills** (`/plan-create`, `/update-tasks` and the others) call `gad`, or `./gad` when no
  gad is on PATH. Both end up running `./gad` here: one by handing over, the other directly.

### The database: `.gad/gad.db`

- **Used by every gad command run inside the repo,** whichever binary runs it. Only `--db` or
  `$GAD_DB` overrides it.
- **The `make db*` targets** default to `.gad/gad.db` too (`Makefile`, `DB ?=`).
- **History:** it used to be `./gad.db` and was moved here on 2026-12-01.
 

### The logs: `.gad/logs/gad.log`

- **Where a log goes depends on the binary's location, not on any config.** A binary inside a
  repo that has `.gad/` logs there; any other binary logs to `~/.config/gad/logs/`. So `./gad`
  logs to `.gad/logs`, and the installed gad logs globally, even while working in this repo.
- **Each command writes a `start` line and an `end` line** (JSON), plus any `gad:` warning or
  error it printed. The start and end lines name the command and the flags it parsed, never their
  values. The copied `gad:` lines are as printed (cut to 500 characters), so an error can quote
  input, such as a reference that wasn't found.
- **A handover shows in both logs:**
  - the installed gad writes any delegation warning to the global log, before it execs;
  - `./gad` records `delegated_from` on every line.
- **Rotation:** when a command starts and `gad.log` is over `log.max_size_mb` (default 5), it
  becomes `gad.log.1` and older ones shift up (`.1` → `.2`). Anything past `log.max_backups`
  (default 3) is deleted, so the most a log dir holds is about `max_size_mb × (max_backups + 1)`.
  `max_backups = 0` deletes a full log instead.

## Env vars

| Var                  | Effect                                                                    |
|----------------------|---------------------------------------------------------------------------|
| `GAD_DB`             | overrides `db.path` (relative to the cwd)                                  |
| `GAD_ACTOR`          | overrides `identity.actor`                                                |
| `GAD_LOG_LEVEL`      | overrides `log.level`                                                     |
| `GAD_HOME`           | moves the global dir (config, global db, global logs)                      |
| `GAD_DELEGATED`      | set by a handover to stop a second one; set it yourself to run exactly the binary you typed |
| `GAD_DELEGATED_FROM` | set by a handover: the binary that handed over (shown by `config show` and in logs) |

Flags (`--db`, `--actor`) beat env vars. Env vars beat the repo config, the repo config beats the
global config, and the global config beats the built-in defaults.

## Worktrees

`bin/wt` creates worktrees either next to the repo (`~/code/gad-<branch>`) or under
`.claude/worktrees/`. Each worktree checks out its own `.gad/config.toml`, so each one has its own
setup:

- **Binary:** `<worktree>/gad`. Run `make gad` in each worktree.
- **Database:** `<worktree>/.gad/gad.db`. **It starts empty**, because the database is gitignored
  and `bin/wt` doesn't copy it.
- **Logs:** `<worktree>/.gad/logs/`.
- **Trust:** a worktree is covered as long as it sits under a `trusted_dirs` entry, which
  `~/code/apps` is for both kinds.

This is by design (decided 2026-12-01): each worktree's plans stay in that worktree's database,
apart from the main checkout's. Agents always use the database of the checkout they run in, and
don't ask (AGENTS.md). A person who wants the main checkout's database for a single command can
run it with `GAD_DB=~/code/gad/.gad/gad.db`, or copy the database in to start a worktree
from the main checkout's plans.

## Tests and CI

- **Unit tests** build an `Env` without a config, so they never read your config files.
- **The end-to-end tests** run the built binary (`go/e2e_test.go` `gadEnv`) with:
  - `GAD_HOME` and `GAD_DB` pointing into a temp dir;
  - `GAD_DELEGATED=1`;
  - `XDG_CONFIG_HOME` cleared.

  They never read `~/.config/gad`, never hand over to `./gad`, and never touch `.gad/gad.db`.
- **CI** builds gad into `$RUNNER_TEMP` and runs it in the repo, where `./gad` isn't built. Each
  run prints one `isn't built` warning, which is expected.

## Common tasks

```sh
make gad                         # rebuild the local binary
make install                     # install a global gad (→ ~/.local/bin/gad) that hands over here
gad config show                  # what's in effect: values, sources, exe, delegated_from, log_dir
gad config logs -n 20            # this binary's recent log lines
GAD_DELEGATED=1 gad plans list   # run the installed gad itself, without handing over
gad config init                  # write ~/.config/gad/config.example.toml (and config.toml if missing)
gad config init --repo           # start a .gad/config.toml in another repo
```

## Troubleshooting

| Symptom                                                    | Cause and fix                                                                     |
|------------------------------------------------------------|-----------------------------------------------------------------------------------|
| `gad: warning: … isn't built; running …`                   | `./gad` doesn't exist: run `make gad`                                             |
| `gad: warning: … is untrusted: … isn't under delegation.trusted_dirs …` | add the repo, or a parent, to `trusted_dirs` in `~/.config/gad/config.toml`; until then only an in-repo `db.path` applies |
| `gad: config: …: unknown key …` from the installed gad      | can't happen on handover (it reads leniently); seen when the repo is untrusted or `./gad` isn't built, so the installed gad runs the command itself: build `./gad` or update the installed gad |
| `plans list` is empty in a worktree                        | by design, each worktree has its own `.gad/gad.db`, which starts empty; see Worktrees |
| `plans list` is empty in another repo                      | other repos use `~/.config/gad/gad.db`, not a `./gad.db` beside them              |
| `gad: config: …: unknown key …`                            | a typo in a config file; the message names the file and lists the allowed keys      |
| Changes to the code don't show up                          | the handover runs `./gad` as last built: run `make gad`                            |
| `config show` gives `delegated_from: ""`                   | you ran `./gad` directly, or the installed gad didn't hand over (see its warning)   |
