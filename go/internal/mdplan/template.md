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

## Work Log

Task-keyed log. Append an entry each time a task's status changes.

## Future to-dos

When the user tells you to save a task for later (not in scope of this plan), add it here as a
checklist item.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
