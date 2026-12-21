# AGENTS.md

Gad lets one person direct many agents. Their judgement is the scarce resource, so prefer designs
that let them answer or review without opening an agent's terminal.

## This repo is public

Anyone can read this repository and its whole history, so nothing in it may be personal to one person. Don't
commit:

- personal information: names, emails, accounts, machines, hostnames, home paths, tokens or keys;
- plans, research or notes: plans live in gad, outside git (`plans/` is gitignored), and a comment, doc or commit
  message never cites a plan, a task or a question number;
- one person's tooling or habits: preferred tools, services, agent setups, skills, or numbers measured on one
  person's use. Examples and test fixtures use invented names (`acme/shop`, `~/code/shop`).

Check a diff for these before every commit. A commit that is already pushed can't be taken back.

## Code layout and conventions

- All Go code is in `go/` (the module root: `go -C go test ./...`, or the `make` targets), and the
  web page `gad serve` shows is in `ui/` (TypeScript and React). `go/api` is the API's port and `go/web` the
  page's: keep them apart. `make ui` builds it into
  `go/web/dist`, which is gitignored and embedded by the next `make gad`.
- Tables and page layout in `ui/` follow `docs/frontend.md`, and colors, type, spacing and corners `docs/design.md`.
- Shell scripts: commands a person runs go in `bin/` (`wt`, `release_cli.sh`, and the built
  `gad`), and the ones make, the hooks and CI run go in `utils/` (`checks/`, `git_hooks/`,
  `release/`, and `make/` for the ones only a make target runs, such as `dev-setup.sh`).
- Database tables and JSON documents follow `docs/guidelines/schema.md` (standard columns, no
  `position`, no enum CHECKs, a comment on every table, column and index).
- CLI commands follow `docs/guidelines/cli-interface.md` (`gad <noun> <verb>`, JSON inline or on
  stdin, JSON only on stdout, `gad: ` errors naming `tasks[i] (<id>)`, exit codes 0-3).
- After changing SQL in `go/internal/store` (migrations or queries), run `make generate`. Keep
  `queries/*.sql` ASCII: other characters, even in a comment, break sqlc's output.
- The README stays short: the problem, the pieces and the workflows. Command details go in
  `docs/cli.md` (history, runs, requests and undo in `docs/history.md`, which it links) and the command's `--help`,
  and developer commands in `docs/local_gad.md`.

## Checks, hooks and CI

- **Three sizes of check:** while changing a package, its tests (`go -C go test ./internal/store -run X`);
  before a commit or push, `make check` (under a minute: every check but `-race`, migrations and the
  module checks); at the end of a larger change, `make ci` (10 minutes or more, mostly `-race`, which
  a PR's checks leave out).
- **Git hooks** live in `utils/git_hooks/` (`make tools hooks` installs them). A plan over the 100 KB
  size limit is split with `/plan-spinoff replace`.
- **CI** lives in `.github/workflows/` and follows `.github/agents.md`. `make ci` runs the same checks
  locally.
- **History is linear:** a branch that conflicts with `main` is rebased onto it, never merged.

## Local setup and worktrees

- gad's config is layered: global `~/.config/gad/config.toml` and this checkout's own
  `.config/gad/config.toml` (gitignored; `bin/wt` writes it from the committed `config.example.toml`), which points
  gad at `bin/gad` (`make gad`). It's the one place for this checkout's settings. `gad config show` prints
  what's in effect; `docs/local_gad.md` explains how the pieces connect.
- **The database** of a gad built here is the checkout's own `.config/gad/gad.db`, which starts as a copy of the
  shared `~/.config/gad/gad.db`. So this repo's plans are local to each checkout, and go with the worktree.
  Only an installed gad may create or upgrade the shared one: when `bin/gad` refuses, do what it says
  (`docs/local_gad.md`, "The databases").
- Each worktree has its own 10 ports, as `port` and `api_port` under `[serve]` in its `.config/gad/config.toml`:
  `bin/gad serve` shows the page on the first, with gad's API on the second. `bin/wt ports` prints them.

## Plans and skills

- This repo's own plans are kept in gad, not in files (git ignores `plans/`): `gad plans list`,
  `gad tasks next <plan>`, `gad tasks start <plan>:<number>`, and
  `gad tasks finish <plan>:<number> --log "…"`. These are the lines gad gives other repos
  (`go/internal/config/agents.md`); `TestAgentLines` checks that both files name them.
- **Project skills** live in `.claude/skills/` (index: `.claude/skills/readme.md`). How the plan
  skills fit together: `docs/plan-skills.md`.
