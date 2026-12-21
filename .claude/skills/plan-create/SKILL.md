---
name: plan-create
description: Create a structured implementation plan from the standard template, after researching the task, and store it in gad, or without gad as a markdown file in the project's plans directory (often plans/). The plan carries its own maintenance rules (task statuses, verification before done, a Work Log, how to pick the next task), so it stays self-describing. Use when asked to create, draft, or scaffold a plan for multi-step work, instead of built-in planning mode.
allowed-tools: Bash, Read, Write, Edit, Glob, Grep
---

# Plan Create

Creates a new implementation plan from the standard template. Use this whenever the user asks to
create, draft or scaffold a plan. Prefer it over built-in planning mode, so the plan lands as a
structured, self-describing document the next agent can pick up.

**In a project that uses gad** (a `gad` binary on PATH or in the repo, a `gad.db`, or a
`.config/gad/config.toml`), the plan is stored in gad and has no file. Without gad, it's a file in the project's plans
directory: the one its AGENTS.md or CLAUDE.md names, else `plans/` (create it if needed). Read `plan-conventions.md` in this skill's directory before
writing: it holds the status legend, the task priority and placement rule, how to write a plan in gad, the artifact
folders and naming, and the size limit. If the project has its own plan conventions (check AGENTS.md,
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
   optional (the plan's main objective doesn't need it), and **Medium** otherwise (**Highest**
   and **Lowest** are rare: `plan-conventions.md`). Put the High tasks in Phase 1.
4. **Define verification per task.** How each task is confirmed done: a test, a CLI command, a
   browser check. This is required, because the Task Update Workflow gates ✅ on it.

5. **Find the questions up front.** Go through every task and ask what the user would have to decide
   before or while it's built: a product or UX choice, a trade-off, an approval, something only they
   can do. Write each one as a **question** or an **action**, an entry under
   `## Blockers` that holds up only the tasks that need it, with its body in the full format under "Questions
   and actions" in `plan-conventions.md`. Then the user can answer them in one sitting, and the rest of
   the work isn't held up.

If the task is underspecified, don't stop to ask before writing. Write the plan with the questions in it.
A gap too small to be worth asking about gets a sensible default, recorded as an assumption under **Unknowns / risks**. Ask first only when different readings would produce very
different plans.

In your reply, list the questions and actions, by number once they have one, with your
recommendation for each question. The plan holds the full text, so don't ask anything there that isn't in it.

---

## PHASE 2: WRITE THE PLAN

1. **Name**: `YYYY-MM-DD-feature-name` (creation date, kebab-case name).
2. **Fill the template below literally.** The structure and formatting matter and must stay
   consistent.
   - **In gad**, leave out the `## Task Update Workflow`, which gad writes in every plan itself, and each section you have nothing for.
     Write what a task waits on once, in its Brief comments (`Waits on 1.1`); gad makes the rows. A `## Blockers` section
     needs its table, if only the header rows, above the questions and actions.
   - **Without gad**, keep every section even when empty: some (Agent Instructions, Project Background,
     Future to-dos) are blank until there's something to record, and `## Blockers` and `## Links`
     keep their header rows. Copy the `## Task Update Workflow` and `## Future to-dos` blocks verbatim. They're the plan's
     embedded maintenance rules, so it stays self-describing after it's archived. If the project's AGENTS.md or CLAUDE.md
     lists the decisions and actions only the user can take, you may replace the list in the Workflow with it.
3. **Store it.**
   - **In gad**, follow "Plans in gad" in `plan-conventions.md`. Add the question "Is this plan ready to start?" that it
     describes, unless the user already told you to do the work too. Then send the plan on stdin, first with `--dry-run`:
     ```sh
     gad plans create --slug YYYY-MM-DD-feature-name --dry-run < <scratch file outside the repo>
     ```
     Fix what it reports: an error names the line, and a warning names text that gad ignores. Then store it:
     ```sh
     gad plans create --slug YYYY-MM-DD-feature-name < <scratch file outside the repo>
     ```
     Then link its
     files and web pages (`gad artifacts create`).
   - **Without gad**, write `<plans dir>/YYYY-MM-DD-feature-name.md`, directly in the plans directory. Active plans live there;
     `/plan-complete` later moves finished ones to the archive folder (`plans/archive/`).

---

---

## PLAN TEMPLATE

```markdown
# <Plan Title>

<1–2 sentence objective.>

- **Created**: YYYY-MM-DD
- **Origin**: <parent plan path, or (none); the same as its origin row in ## Links>
- **Related Plans**: <comma-separated child / sibling plan paths, or (none); its related rows in ## Links>

## Task Update Workflow

**In a project that uses gad**, its commands have the rules: `gad tasks next <plan>` says what to work on,
`gad tasks start <plan>:1.1` prints the task and the steps to take, and `gad tasks finish <plan>:1.1 --log "…"`
completes it with its Work Log entry. Change the plan with gad too, never in a file (`gad help markdown`).

**Without gad**, edit this file, and commit it after each update:

- **Status.** When you start, make progress on, or finish a task, update it in the Task List: ⬜ TODO ·
  ⌛ In Progress · ✅ Completed · ⏩ Skipped · ⏸️ Paused · 🚫 Blocked.
- **Done means verified.** Only mark a task ✅ once its **Verification** (in the Task Breakdown) has been run and passes.
- **Work Log.** Then add an entry, labeled with the task number: problems, errors, design decisions, tradeoffs. A fix that
  failed and was reverted goes in as a named non-fix ("Tried X: reverted, do not retry").
- **Next.** Finish an in-progress task first, unless it's waiting on something. Then take open tasks by priority,
  Highest first from any phase, then High, Medium, Low and Lowest, highest in the Task List first. Skip a task that's
  paused, blocked, or waiting on what its Brief comments name (`Waits on 2.1, B1`).
- **What a task waits on** is in its Brief comments and in the table in `## Blockers`: another task (`2.1`, or `plan-b:1.1` in
  another plan; kind `task`), a day (`2026-12-04`, kind `date`), or anything else (`—`, kind `external`, with a Note). Its
  State is `open`, then `resolved 2026-12-01: <outcome>`.
- **Links.** `## Links` has a row per plan this one came from (`plan | origin | <plan>`) or relates to (`plan |
  related | <plan or ref>`), and per ⏩ task whose work moved (`1.4 | replaced_by | plan-b:3.2 | moved`, shown in its Brief
  comments as `Moved to plan-b:3.2`). The header's Origin and Related Plans repeat them.
- **Artifacts.** `## Artifacts` has a row per file or web page of the plan. The tasks it matters to end their Brief
  comments with a short link to it: `[Note 1](notes/x.md)`.
- **Notes.** A note (a finding, evidence, a link found while working) is an artifact: a file in `notes/` with its row in
  `## Artifacts` (with gad, `gad artifacts create` with kind `note` and its `text`). A plan has no notes section.
- **Agent Instructions.** `## Agent Instructions` has this plan's own rules for agents, written only when the user asks,
  in their words. Follow them: they add to these rules or narrow them, and never approve what only the user can.

**Either way**, start the next task without asking. Stop only when the next task is blocked, or needs a
decision or action only the user can take: a product or UX choice with no approved mockup, real
spend, a push, merge or deploy, production access, an infrastructure change, or anything
destructive or hard to reverse. Fill small spec gaps with a sensible default and note it in the
Work Log.

**A question for the user, or something only they can do,** is an entry under the table in `## Blockers`: a heading
`### <the question>`, then the lines `**Kind**: user_question` (or `user_action`), `**State**: open` and
`**Holds up**: 2.1, 2.2`, then the text. Write it there before you ask it, with the background, each option and
its cost (`- A: <option>. Cost: <cost>`), and your recommendation (`Recommendation: A, because …`), or an action's
steps. It holds up each task that needs it, including the one you're working on, and no others. gad gives it a
number (B1); without gad, use the next free one. Don't answer it yourself. When the user answers, check the answer
and set its State to `resolved 2026-12-01: <the answer>` (with gad, `gad blockers update` with `outcome` and `review`).
One that says `open: <their reply>` waits for that check (with gad, only once its `status` is `review`: `ready` isn't sent yet). One that says `open: Clarify: …` or `open: Request changes: …` was sent
back: rework it, then set it to `open` again.

## Agent Instructions

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: <name>** ||||
| 1.1 | <task> | ⬜ TODO | High | |
| 1.2 | <task> | ⌛ In Progress | Medium | |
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
  an entry under `## Blockers`. Nor is a task this one waits on: it goes in the Task List as `Waits on 2.1`,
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
- **Tell the user where to read it.** In gad: the plan's name, its phases and tasks in short, the questions, and that it's on the page of
  `gad serve` (`/plans/<slug>`), where they can approve it and answer. They can also do that in the conversation; save
  their answer then.
- **Without gad, commit the new plan without asking**, on its own, in the project's commit style (the message names the plan and its goal), and give the short SHA in the report. The user reviews the
  committed plan. Changes they ask for after a commit are new commits: never amend, rebase
  or push. If the project's AGENTS.md or CLAUDE.md says not to commit without asking, follow it and
  leave the plan uncommitted. In gad there's nothing to commit, unless the project still keeps a file of each plan ("When the plan also has a file").
- **Called by another skill** (`/plan-spinoff`, `/plan-consolidate`): store the plan as it asks, and leave the report to it.
- **Supporting files.** Long research, task designs and logs go in folders under the plans directory
  (`research/`, `tasks/`, `logs/`, `notes/`, `todos/`), named with the plan's filename stem plus a
  suffix (`2026-11-03-search-autocomplete-research-suggestion-sources.md`), and linked from the
  plan. A mockup of a UI change is a standalone HTML page in `mocks/`. In a project that uses gad, save each of these to the plan with `gad artifacts create`, right
  after you store the plan: a URL or path in the text isn't enough. `plan-conventions.md`, Plan
  artifacts, has the details.
