# Skills

Each skill lives in `.claude/skills/<name>/SKILL.md`. To use them elsewhere, `gad skills install --yes` writes them to
`~/.claude/skills/` (or a repo's, with `--scope repo`); for another agent, copy the folders into its skills directory.
gad embeds a copy, `go/internal/skills/files`: run `make generate` after changing a skill.

The plan skills call one another (for example, `plans-clean` runs `plan-complete`), so install the
whole Plans group together. If you only want some of them, the table in `docs/plan-skills.md`
under "Setting them up in a project" lists what each one needs.

## Plans

How these work together: `docs/plan-skills.md`.

### Basic lifecycle

| Skill | What it does |
|---|---|
| [`plan-create`](plan-create/SKILL.md) | Research a task and write a structured implementation plan from the standard template. |
| [`plan-complete`](plan-complete/SKILL.md) | Close a plan: extract its learnings, then move it to `plans/archive/`. |

### Organization

| Skill | What it does |
|---|---|
| [`plan-spinoff`](plan-spinoff/SKILL.md) | Split work off into its own plan, or continue a plan that got too big in a fresh file. |
| [`plan-consolidate`](plan-consolidate/SKILL.md) | Resequence a plan's remaining work into a sequel, or merge several plans into one. |

### Utilities

| Skill | What it does |
|---|---|
| [`plan-review`](plan-review/SKILL.md) | Brief the user on a plan: status, what it touches, risks, and the open questions. |
| [`update-tasks`](update-tasks/SKILL.md) | Add work the conversation agreed on that the plan doesn't track yet. |
| [`plans-clean`](plans-clean/SKILL.md) | Sweep stale plans (`/plans-clean plans`) or delete merged, idle branches (`/plans-clean branches`). |

## Answering questions later

Agents file their questions in gad, as blockers of the kind `user_question`, and keep working, and the
user answers on the plan's Blockers page.

| Skill | What it does |
|---|---|
| [`move-on`](move-on/SKILL.md) | File the questions the agent is waiting on, open up more unblocked work, schedule checks for waits, then start the next task. |
| [`gad-respond`](gad-respond/SKILL.md) | Listen in the user's own session for their replies and messages on the page (`gad inbox wait`, renewed every 50 minutes; `gad respond` opens a session that runs it), and handle each with the command line. |

## Improving how agents work with the user

| Skill | What it does |
|---|---|
| [`audit-friction`](audit-friction/SKILL.md) | Find what the user had to send back, drop or answer twice since the last audit, why, and what to fix. Reports are kept in `~/.config/gad/friction/`. |

