# AGENTS.md

## Agent workflow

- All Go code is in `go/` (the module root: `go -C go test ./...`, or the `make` targets), and the
  web page `gad serve` shows is in `ui/` (TypeScript and React). `make ui` builds it into
  `go/api/dist`, which is gitignored and embedded by the next `make gad`.
- Database tables and JSON documents follow `docs/guidelines/schema.md` (standard columns, no
  `position`, no enum CHECKs, a comment on every table, column and index).
- CLI commands follow `docs/guidelines/cli-interface.md` (`gad <noun> <verb>`, JSON inline or on
  stdin, JSON only on stdout, `gad: ` errors naming `tasks[i] (<id>)`, exit codes 0-3).
- History is linear: a branch that conflicts with `main` is rebased onto it, never merged.
- Git hooks live in `utils/git_hooks/` (`make tools hooks` installs them). A plan over the
  100 KB size limit is split with `/plan-spinoff replace`.
- CI lives in `.github/workflows/` and follows `.github/agents.md` (actions pinned by commit SHA,
  read-only permissions, no `${{ }}` inside `run:`). `make ci` runs the same checks locally.
- gad's config is layered: global `~/.config/gad/config.toml` and this repo's committed
  `.gad/config.toml`, which points gad at `./gad` (`make gad`) and `.gad/gad.db`. `gad config
  show` prints what's in effect; `docs/local_gad.md` explains how the pieces connect.
- Plans go in the database of the checkout: `.gad/gad.db` under its root, so a
  worktree has its own, which starts empty.
- Project skills live in `.claude/skills/` (index: `.claude/skills/readme.md`). How the plan
  skills fit together: `docs/plan-skills.md`.
