# AGENTS.md

Gad lets one person direct many agents. Their judgement is the scarce resource, so prefer designs
that let them answer or review without opening an agent's terminal.

## Code layout and conventions

- All Go code is in `go/` (the module root: `go -C go test ./...`, or the `make` targets), and the
  web page `gad serve` shows is in `ui/` (TypeScript and React). `go/api` is the API's port and `go/web` the
  page's: keep them apart. `make ui` builds it into
  `go/web/dist`, which is gitignored and embedded by the next `make gad`.
- Tables and page layout in `ui/` follow `docs/frontend.md`.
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
  `docs/cli.md` and the command's `--help`, and developer commands in `docs/local_gad.md`.

## Git, hooks and CI

- Check at three sizes. During a task, run the tests of the packages it changes
  (`go -C go test ./internal/store -run X`). Before a commit, `make check` (under a minute: every
  check but `-race`, migrations and the module checks). `make ci` (about 4 minutes) runs once at
  the end of a phase and before a push; the pre-push hook also runs what the pushed files need.
- History is linear: a branch that conflicts with `main` is rebased onto it, never merged.
- Git hooks live in `utils/git_hooks/` (`make tools hooks` installs them). A plan over the
  100 KB size limit is split with `/plan-spinoff replace`.
- CI lives in `.github/workflows/` and follows `.github/agents.md` (actions pinned by commit SHA,
  read-only permissions, no `${{ }}` inside `run:`). `make ci` runs the same checks locally.

## Local setup and worktrees

- gad's config is layered: global `~/.config/gad/config.toml` and this repo's committed
  `.config/gad/config.toml`, which points gad at `bin/gad` (`make gad`). The database is the shared
  `~/.config/gad/gad.db`.
  `gad config show` prints what's in effect; `docs/local_gad.md` explains how the pieces connect.
- A tool's project config goes in `.config/<tool>/` when the tool can read it there, not in a new
  dotfile or dot folder in the root.
- Each worktree has its own 10 ports, in `.config/gad/env`: `bin/gad serve` shows the page on
  the first, with gad's API on the second. `bin/wt ports` prints them; don't hard-code a port or take
  another worktree's.

## Plans and skills

- Plans go in the database gad picks: the shared `~/.config/gad/gad.db`, which every checkout and
  worktree uses, so all of them see the same plans. Only an installed gad may create or upgrade it:
  when `bin/gad` refuses, do what it says. A branch with a migration that isn't released gives its
  checkout its own database (`docs/local_gad.md`, "The database") and takes that out before it merges.
- This repo's own plans are kept in gad, not in files (git ignores `plans/`): `gad plans list`,
  `gad tasks next <plan>`, `gad tasks start <plan>:<number>`, and
  `gad tasks finish <plan>:<number> --log "…"`. These are the lines gad gives other repos
  (`go/internal/config/agents.md`); `TestAgentLines` checks that both files name them.
- Project skills live in `.claude/skills/` (index: `.claude/skills/readme.md`). How the plan
  skills fit together: `docs/plan-skills.md`.
