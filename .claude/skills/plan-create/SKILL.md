---
name: plan-create
description: Create a structured markdown implementation plan in the project's plans directory (often plans/) from the standard template, after researching the task. The plan carries its own maintenance rules (task statuses, verification before done, a Work Log, how to pick the next task), so it stays self-describing. Use when asked to create, draft, or scaffold a plan for multi-step work, instead of built-in planning mode.
allowed-tools: Bash, Read, Write, Edit, Glob, Grep
---

# Plan Create

Creates a new implementation plan from the standard template. Use this whenever the user asks to
create, draft or scaffold a plan. Prefer it over built-in planning mode, so the plan lands as a
structured, self-describing markdown file the next agent can pick up.

Plans live in the project's plans directory: the one its AGENTS.md or CLAUDE.md names, else
`plans/` (create it if needed). Read `plan-conventions.md` in this skill's directory before
writing: it holds the status legend, the task priority and placement rule, the artifact folders and
naming, and the size limit. If the project has its own plan conventions (check AGENTS.md,
CLAUDE.md, or `plans/AGENTS.md`), follow them where they differ. To close a plan when it's done,
use `/plan-complete`.

---

## PHASE 1: RESEARCH AND SCOPE

A plan's value is its **Task Breakdown**: a design document, not a stub. Before writing:

1. **Understand the task.** Read the relevant code, docs and any referenced plans, and find the
   real surface area.
2. **Surface unknowns and blockers.** Open questions, risky areas, dependencies, and the files an
   implementer will touch.
3. **Shape the phases.** Group the work into numbered phases (for example Backend, Frontend,
   Verify) with hierarchical task numbers (1.1, 1.2, 2.1). Give each task a priority: **High** for
   research, mockups and migrations (unknowns that can change the tasks after them), **Low** when
   optional (the plan's main objective doesn't need it), and **Medium** otherwise. Put the High
   tasks in Phase 1.
4. **Define verification per task.** How each task is confirmed done: a test, a CLI command, a
   browser check. This is required, because the Task Update Workflow gates ✅ on it.

5. **Find the questions up front.** Go through every task and ask what the user would have to decide
   before or while it's built: a product or UX choice, a trade-off, an approval, something only they
   can do. Write each one as a **decision**, a row of the Task List that holds up only the tasks that
   need the answer, with its Design in the full format under "Decisions" in `plan-conventions.md`, so the user can answer them in one sitting
   and the rest of the work isn't held up. In a new plan, a decision goes just before the first task it
   holds up, with the next ordinary number.

If the task is underspecified, don't stop to ask before writing. Write the plan with the questions in it
as decisions. A gap too small to be worth asking about gets a sensible default, recorded as an
assumption under **Unknowns / risks**. Ask first only when different readings would produce very
different plans.

In your reply, list the decisions by number and question, with your recommendation for each. The plan
holds the full text, so don't ask anything there that isn't in it.

---

## PHASE 2: WRITE THE PLAN FILE

1. **Filename**: `<plans dir>/YYYY-MM-DD-feature-name.md` (creation date, kebab-case name).
2. **Location**: directly in the plans directory. Active plans live there; `/plan-complete` later
   moves finished ones to the archive folder (`plans/archive/`).
3. **Fill the template below literally.** The structure and formatting matter and must stay
   consistent. Keep every section even when empty: some (Project Background, Additional Notes,
   Future to-dos) are blank until there's something to record, and `## Blockers` and `## Links`
   keep their header rows. Those two tables come last: gad refuses a plan without them. Put
   nothing in them but the table.
4. **Copy the `## Task Update Workflow` and `## Future to-dos` blocks verbatim.** They're the plan's
   embedded maintenance rules, so it stays self-describing after it's archived, where no project
   conventions are loaded. If the project's AGENTS.md or CLAUDE.md lists the decisions and actions
   only the user can take, you may replace the list in the Workflow's last paragraph with it.
5. **Store it in gad once the user says it's ready for next, when the project uses gad** (a `gad`
   binary on PATH or in the repo, a `gad.db`, or a `.config/gad/config.toml`). The file is a draft until then: follow "Plans in
   gad: draft, ready for next, push" in `plan-conventions.md`. Show the draft's shape and what `gad
   sync push <plans dir>/<file>.md --dry-run` would store, and ask Ready for next or Revise. On
   Ready for next, run `gad sync push <plans dir>/<file>.md` (`bin/gad sync push …` when gad isn't on
   PATH but the repo has the binary). The first push stores the plan and rewrites the file with an
   ID comment (`<!-- gad:<type>:<id> -->`) on each row; keep them. Fix what it reports and push
   again: warnings name lines whose text gad ignores, and exit 4 means the `## Blockers` or `##
   Links` table is missing (stderr has a draft of both). When another skill (`/plan-spinoff`,
   `/plan-consolidate`) runs this one, that skill asks once whether every plan it drafts, and pushes
   them; stop after writing the draft. Skip this step when the project doesn't use gad.

---

## PLAN TEMPLATE

```markdown
# <Plan Title>

<1–2 sentence objective.>

- **Created**: YYYY-MM-DD
- **Origin**: <parent plan path, or (none); the same as its origin row in ## Links>
- **Related Plans**: <comma-separated child / sibling plan paths, or (none); its related rows in ## Links>

## Task Update Workflow

When you start, make progress on, or finish a task, update its status below. Status is one of:
⬜ TODO · ⌛ In Progress · ✅ Completed · ⏩ Skipped · ⏸️ Paused · 🚫 Blocked.

Only mark a task ✅ Completed once its **Verification** (defined in the Task Breakdown) has been
run and passes. A task isn't done until its verification passes.

After updating a task's status, append an entry to the **Work Log**, labeled with the task number,
capturing key learnings: problems, errors encountered, design decisions, tradeoffs made. A fix that
failed and was reverted goes in as a named non-fix ("Tried X: reverted, do not retry").

In a project that uses gad, push the plan after each update (`gad sync push <plan>`); status
changes and Work Log entries don't wait for the user to say they're ready for next. If the push
reports a conflict, keep SQLite's value for each field you didn't mean to change, keep yours for
the ones you did, and push with `--resolve=file`; ask only when both sides changed the same field
on purpose. Then commit
and start the next task without asking. Finish an in-progress task first, unless it's
waiting on something. Then take open tasks by priority, High first from any phase, then Medium,
then Low, highest in the Task List first. Skip a task that's paused, blocked, or waiting on what
its Brief comments name (`Waits on 2.1`, an open row in `## Blockers`). Stop only when the next task is blocked, or needs a
decision or action only the user can take: a product or UX choice with no approved mockup, real
spend, a push, merge or deploy, production access, an infrastructure change, or anything
destructive or hard to reverse. Fill small spec gaps with a sensible default and note it in the
Work Log.

The plan ends with two tables, kept even when empty. `## Blockers` has one row per thing a task
waits on: another task (`2.1`, or `plan-b:1.1` in another plan; kind `task`), the user (`user`,
kind `user`, with a Note), a day (`2026-12-04`, kind `date`), or anything else (`—`, kind
`external`, with a Note). Its State is `open`, until it's cleared: `cleared 2026-12-01: <outcome>`.
The task's Brief comments say the same (`Waits on 2.1, user: <note>`). `## Links` has one row per
plan this one came from (`plan | origin | <plan>`) or relates to (`plan | related | <plan or
ref>`), and per ⏩ task whose work moved (`1.4 | replaced_by | plan-b:3.2 | moved`, shown in its
Brief comments as `Moved to plan-b:3.2`); the header's Origin and Related Plans repeat them.

`## Artifacts`, right under the Task List and also kept when empty, has one row per file or web page of the plan (notes, research, mockups, URLs), and the
tasks it matters to show it as a short link at the end of their Brief comments: `[Note 1](notes/x.md)`.
In a project that uses gad, add one with `gad artifacts create`, not by hand: it gives the label.

A question for the user is a row of the Task List too: `**Decision:** <the question>`. Write it there
before you ask it, with the background, each option and its cost, and your recommendation in its
**Design**, and a `## Blockers` row for each task that needs the answer, including the one you're
working on. Put it right after the task you're working on
(after 2.1 it's 2.1B, then 2.1C), unless it belongs somewhere better, such as just before the task
that needs it. Don't work on a decision or answer it yourself. When the user answers, put the answer in
its Brief comments and mark it ✅ Completed.

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: <name>** ||||
| 1.1 | <task> | ⬜ TODO | High | |
| 1.2 | **Decision:** <question for the user> | ⬜ TODO | High | |
| 1.3 | <task> | ⌛ In Progress | Medium | |
|| **Phase 2: <name>** ||||
| 2.1 | <task> | ✅ Completed | High | |
| 2.2 | <task> | ⏩ Skipped | Low | reason for skip |

## Artifacts

| Artifact | Title | Tasks |
|----------|-------|-------|

## Project Background

Context known *before* any work begins: background, links, and constraints provided up front.
Leave it blank if there is none yet.

## Task Breakdown

Implementation design doc, one entry per task (or per phase). For each, capture:

- **Design**: the approach taken, with decisions and tradeoffs.
- **Relevant files**: paths an implementer will touch or read.
- **Unknowns / risks**: risks, and assumptions made. A question for the user isn't written here: it's
  a `**Decision:**` row. Nor is a task this one waits on: it goes in the Task List as `Waits on 2.1`,
  with its row in `## Blockers`.
- **Verification**: how to confirm the task is done (a test, CLI command, or browser check).

### Task 1.1 — <title>

**Design**: …
**Relevant files**: …
**Unknowns / risks**: …
**Verification**: …

## Work Log

Task-keyed log. Append an entry each time a task's status changes.

### Task 1.1
- <what happened: errors hit, decisions made, tradeoffs>

## Additional Notes

Notes discovered *during* the work that don't fit elsewhere: additional evidence, links, or
findings surfaced while implementing. (Up-front context belongs in **Project Background**.)

## Future to-dos

When the user tells you to save a task for later (not in scope of this plan), add it here as a
checklist item.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
```

---

## NOTES

- **Stop after writing the plan.** This skill produces the plan; implementation happens afterward,
  driven by the plan's own Task Update Workflow.
- **Commit the new plan without asking**, on its own, in the project's commit style (the message names the plan and its goal), and give the short SHA in the report.
  In a project that uses gad, commit only after the user marks the draft ready for next and it's
  pushed, and commit the file as gad rewrote it; its hidden `.<slug>.gad.json` and
  `.<slug>.gad.base.json` are gitignored. Without gad, the user reviews the committed plan. Changes
  the user asks for after a commit are new commits (and, with gad, a new push): never amend, rebase
  or push. If the project's AGENTS.md or CLAUDE.md says not to commit without asking, follow it and
  leave the plan uncommitted.
- **Supporting files.** Long research, task designs and logs go in folders under the plans directory
  (`research/`, `tasks/`, `logs/`, `notes/`, `todos/`), named with the plan's filename stem plus a
  suffix (`2026-11-03-search-autocomplete-research-suggestion-sources.md`), and linked from the
  plan. A mockup of a UI change is a standalone HTML page in `mocks/`. `plan-conventions.md`, Plan artifacts, has the details.
