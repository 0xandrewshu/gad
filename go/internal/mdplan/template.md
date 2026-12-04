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

## Work Log

Task-keyed log. Append an entry each time a task's status changes.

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
