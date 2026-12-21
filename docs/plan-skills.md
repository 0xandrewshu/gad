# Plan skills

How the plan skills in `.claude/skills/` fit together across a plan's life. A plan is a document an
agent writes before multi-step work, in gad or without it as a markdown file, and keeps current while doing it: a task list with statuses
and priorities, a design per task, and a work log. The plan carries its own maintenance rules, so
any agent, in any session, can pick it up and keep going.

The rules a plan is written by (sections, status legend, task priority and placement, artifact
folders, size) live with the skill that writes plans: `.claude/skills/plan-create/plan-conventions.md`.

## The lifecycle

```text
  /plan-create ──► /plan-review ──► work the plan ──► /plan-complete ──► plans/archive/
                        ▲               │    ▲
                        │               │    └── /update-tasks   (track drift)
                        └───────────────┤
                                        ├──► /plan-spinoff       (split off independent work)
                                        ├──► /plan-spinoff replace (plan too big: continue in a new file)
                                        └──► /plan-consolidate   (resequence, or merge several plans)

  /plans-clean plans: periodic sweep that finds stale plans and closes, archives or keeps them
```

| Stage | Skill | What it does |
|---|---|---|
| Create | `/plan-create` | Researches the task, then writes the plan from the standard template, and stores it in gad with the question "Is this plan ready to start?". Without gad, writes and commits `YYYY-MM-DD-<name>.md` in the plans directory (often `plans/`). Stops there. |
| Review | `/plan-review` | Briefs the user on a plan as a design doc and an implementation plan: status, what it touches, risks, a privacy audit, missing mockups or migration sketches, open questions and the recommended task order. Needs gad. |
| Work | (gad, or the plan itself) | `gad tasks start` and `finish` print the rules, and gad writes them in every plan it prints, as its Task Update Workflow. Without gad, each plan's embedded Task Update Workflow says how to update statuses, when a task counts as done (its verification passes), what goes in the Work Log, and how to pick the next task without asking. |
| Track drift | `/update-tasks` | Adds work the conversation proposed or agreed that the plan doesn't track yet, placed and prioritized by the conventions. |
| Split | `/plan-spinoff` | Starts a separate plan for work that should go on independently, linked back to its source. Moves tasks across only when asked. |
| Continue | `/plan-spinoff replace` | For a plan near the size limit: copies its open work into a new plan and leaves the old one frozen as the record. |
| Resequence or merge | `/plan-consolidate` | Starts a sequel when a design change reorders a plan's remaining work, or folds several related plans into one. |
| Close | `/plan-complete` | Extracts learnings and to-dos, summarizes into the parent plan, embeds context that code or docs depend on, then marks the plan completed (or archived) and moves it to the archive folder, `plans/archive/`. Close and Archive on the Plans page of `gad serve` run the same checks, by an agent, without the skill. |
| Sweep | `/plans-clean plans` | Finds plans with no commits in `plans.stale_after_days` days, runs `/plan-complete` on nearly finished ones, and asks about the rest. `/plans-clean branches` does the same for merged branches. |

## Choosing between the restructuring skills

- **Some of the work should go on separately** (a different goal, owner or timeline):
  `/plan-spinoff`. The original plan stays as it is.
- **The plan is too big** (near about 100 KB): `/plan-spinoff replace`. Same tasks, same IDs, new
  file; the old plan is never edited again.
- **The order of the remaining work changed**, or **several plans should become one**:
  `/plan-consolidate`. It renumbers the carried tasks and updates the old plans to point at the
  new one. Don't use it just to shed size.

## How plans link to each other

- A plan started from another sets **Origin** to its source's path, and the source lists the new
  plan under **Related Plans**. `/plan-spinoff` and `/plan-consolidate` keep both sides of the
  link current. `/plan-spinoff replace` is the exception: it links only from the new plan to the
  old one, which stays frozen and is never edited.
- A sequel or replacement keeps its predecessor's date and first words plus a two-digit step
  number (`2026-11-03-search-autocomplete-02-flag-rollout.md`), so listing the plans directory
  shows the family together. Once a family has three or more plans, every one still in the plans
  directory carries a step.
- A plan's supporting files (research, long task designs, logs, notes) go in folders under the
  plans directory and start with the plan's filename stem, so `ls <plans directory>/*/<stem>-*`
  finds them all. In a project that uses gad, they're also the plan's artifacts, with web pages that
  matter to it: the plan lists them in `## Artifacts`, and each task ends with short links to its own
  (`Note 1`, `Mock 2`).
- Mockups of UI changes are standalone HTML pages in `mocks/`, named like the other supporting files, saved to the
  plan with `gad artifacts create` for the tasks they're for (without gad, linked from those tasks).

## The archive

Finished plans, and those archived unfinished, move to `plans/archive/`, inside the plans directory,
so they're kept apart from live plans. `/plan-complete` creates the folder if it's missing.

**In a project that uses gad,** a plan has no file, so nothing moves: closing it marks it `completed`, or `archived` for
one that stopped unfinished (`gad plans update <plan> '{"status": …}'`, or a request on the Plans page), and it stays in
gad's database with its files. The archive folder below is for projects without gad.

```text
plans/archive/
  2026-11-03-search-autocomplete.md     archived plans, filename unchanged
  research/                             research that moved with a plan
  mocks/                                mockups that moved with a plan
  notes/, tasks/, logs/                 its other files, at the same path as in the plans directory
  todos/                                follow-up to-dos from plans with no parent
```

The archive is part of the repo, so the move is committed like any other change, and links to and
from archived files are ordinary relative links. Before a plan moves, `/plan-complete` copies
any context the repo's code or docs relied on into those files, since the archived plan may be
pruned later.

## Plans stored in gad

In a project that uses gad (a `gad` binary on PATH or in the repo, a `gad.db`, or a
`.config/gad/config.toml`), the plan is in gad's database, and the skills write it there as markdown on stdin, whole or one
part at a time. There's no file to edit, push or commit.

```text
  markdown on stdin ──► gad plans create ──► "Is this plan ready to start?" ──► gad tasks start ──► gad tasks finish
                                                │            ▲                        (an agent, task by task)
                                                └─ Request ──┘
                                                   changes
```

- **A new plan is stored at once, and waits for you.** The question "Is this plan ready to start?" holds up its first tasks. You read the plan on the
  page of `gad serve`, and approve it there or in the conversation. `Request changes` sends it back to an agent, which changes the plan and asks again. That's
  why a draft has no status of its own: to agents it's a plan where nothing can start yet. When you already told the agent to do the work, there's no question.
- **A plan that's under way is changed at once.** Every agent reads the one live plan, so a redesign belongs there too, and not in a copy. `gad changes undo`
  takes a change back.
- **Several agents can write.** When two changed the same text, the second is refused, with the text as it is now, and makes its change again.
- **A copy is the user's call.** To try something without touching the live plan, the user asks for one, and an agent makes it with
  `gad plans copy`: an ordinary plan, linked to the original. Agents don't start copies on their own. When the user keeps one, the other is archived.
- **A closed plan is done.** Once it's `completed` or `archived`, it takes no answers, and the page links to the plan that goes on from it.
- **Questions stay in gad.** The skills still ask before they move tasks between plans in bulk, or close a plan.
- **The user can also ask on the page.** Close, Archive, Combine and Spin off on the Plans page make a request. An agent
  checks it with the same steps as `/plan-complete`, asks the user what only they can settle, and gad makes the changes, all of
  which `gad changes undo --request <n>` takes back (`docs/cli.md`, "Requests").

The skills also ask gad what they would otherwise work out from the files and git:

| Question | Command | Used by |
|---|---|---|
| How far along is each plan, and which are stale? | `gad plans list [--status active] [--stale]` (`counts`, `open_blockers`, `updated_at`, `stale`) | `/plans-clean`, `/plan-review` |
| What's in progress, and what's next, in every active plan of this repo? | `gad tasks list --status in_progress`, `gad tasks next --dry-run` | `/move-on` |
| Move these tasks to another plan | `gad tasks move` (the copy, the ⏩ original, the link and the blockers, in one change) | `/plan-spinoff`, `/plan-consolidate` |
| Which supporting files does a plan have, and which belong to no plan? | `gad artifacts list <plan>`, `gad plans files [<plan>]` | `/plan-complete`, `/plans-clean` |

A checkout with a database of its own may hold only some plans, so the skills fall back to the
files and git for each plan gad doesn't have. The steps for a move are in "Moving tasks between plans in gad" in
`plan-conventions.md`.

The full procedure is "Plans in gad" in `.claude/skills/plan-create/plan-conventions.md`. It also covers a project that still commits a file of each plan,
which `gad sync pull` writes. Without gad, these steps are skipped and the skills commit the plan file as they write it.

## Answering questions later

`/move-on` files the open questions as blockers under `## Blockers`, brings task statuses up to date, opens up more
unblocked work, schedules checks for what's being waited on (where the agent has a scheduler), and goes on to the next
unblocked task. The user answers in the plan's Blockers tab in `gad serve`. Its message format is in
`docs/guidelines/agent-communication-style.md`.

## Setting them up in a project

1. Copy the skills you want into the project's or your user-level skills directory (for Claude
   Code, `.claude/skills/<name>/` or `~/.claude/skills/<name>/`). Copy each skill's whole folder,
   so `plan-create` keeps its `plan-conventions.md`. Some skills call others, so copy those too:

   | If you copy | Also copy |
   |---|---|
   | `plan-review` | `update-tasks`, `plan-create` |
   | `update-tasks` | `plan-create` |
   | `plan-spinoff` | `plan-create` |
   | `plan-consolidate` | `plan-create`, `plan-complete` |
   | `plans-clean` | `plan-complete`, `plan-consolidate`, `plan-create` |
   | `move-on` | `plan-create` |

   `plan-complete` and `audit-friction` call no other skill.
2. Optionally copy `.claude/skills/plan-create/plan-conventions.md` to `plans/AGENTS.md`. Every plan skill
   looks there (and in AGENTS.md and CLAUDE.md) for project conventions, so this is also where to
   change them for one project: a different plans directory, a different list of things only the
   user may approve, a different size limit.
3. Each skill keeps the rules it needs inline, so the skills work without step 2. Where a
   project's own rules differ, the project's rules win.
