# Basic Plan <!-- gad:plan:00000000-0000-7000-8000-000000000001 -->

Build a small thing, with `inline code` and a [link](https://example.com).

- **Created**: 2026-11-01 <!-- gad:note:00000000-0000-7000-8000-000000000008 -->
- **Origin**: (none)
- **Related Plans**: (none)

## Task Update Workflow

How to work on this plan. gad writes this section, the same in every plan; change the rest with gad's commands
(`gad help markdown`).

- **Next.** `gad tasks next <plan>` says what to work on.
- **Start.** Run `gad tasks start <plan>:1.1` before any work. It prints the task and the steps to take. If it's refused,
  do what it says: another agent may have the task.
- **Done means verified.** Finish a task only once its **Verification** has been run and passes, and the work is committed.
- **Finish.** `gad tasks finish <plan>:1.1 --log "…"` completes it with its Work Log entry: what changed, problems, design
  decisions, tradeoffs, and what was tried and failed ("Tried X: reverted, do not retry").
- **Keep going.** Start the next task without asking. Stop only when nothing is ready, or the next step needs a decision
  or action only the user can take: a product or UX choice with no approved mockup, real spend, a push, merge or deploy,
  production access, an infrastructure change, or anything destructive or hard to reverse. Fill small spec gaps with a
  sensible default, and say so in the Work Log.
- **Questions for the user,** and things only they can do, are blockers. File one before you ask
  (`gad blockers create --help`), holding up only the tasks that need it, and go on with the rest. Never answer one
  yourself.
- **This plan's Agent Instructions,** when it has them, come right after this section, and `gad tasks start` prints them
  too. Follow them: they add to these rules and the project's, or narrow them. They never approve what only the user can
  decide or do. Change them only when the user asks, sending their words with `--user-asked`.

## Project Background <!-- gad:note:00000000-0000-7000-8000-000000000009 -->

<!-- gad:note:00000000-0000-7000-8000-00000000000a -->
| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
| 9.9 | Not a Task List row | ⬜ TODO | High | Ignored: outside the Task List section |

## Task List <!-- gad:note:00000000-0000-7000-8000-00000000000b -->

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Contract** <!-- gad:phase:00000000-0000-7000-8000-000000000002 --> ||||
| 1.1 | Write the schema | ✅ Completed | High | Done in `schema/` <!-- gad:task:00000000-0000-7000-8000-000000000003 --> |
| 1.2 | Review it | ⌛ In Progress | Medium | <!-- gad:task:00000000-0000-7000-8000-000000000004 --> |
|| **Phase 2B: Inserted phase** <!-- gad:phase:00000000-0000-7000-8000-000000000005 --> ||||
| 2B.1 | Handle a \| pipe | ⬜ TODO | Low | Cell with an escaped pipe <!-- gad:task:00000000-0000-7000-8000-000000000006 --> |
| 2B.1B | Inserted task | ⏩ Skipped | High | Superseded <!-- gad:task:00000000-0000-7000-8000-000000000007 --> |

## Artifacts

| Artifact | Title | Tasks |
|----------|-------|-------|

## Task Breakdown <!-- gad:note:00000000-0000-7000-8000-00000000000c -->

<!-- gad:note:00000000-0000-7000-8000-00000000000d -->
Implementation design doc, one entry per task (or per phase). For each, capture:

- **Design**: the approach taken, with decisions and tradeoffs. <!-- gad:note:00000000-0000-7000-8000-00000000000e -->
- **Relevant files**: paths an implementer will touch or read. <!-- gad:note:00000000-0000-7000-8000-00000000000f -->
- **Unknowns / risks**: open questions and risks. A task this one waits on isn't written here: it <!-- gad:note:00000000-0000-7000-8000-000000000010 -->
  goes in the Task List as `Waits on 2.1`, with its row in `## Blockers`.
- **Verification**: how to confirm the task is done (a test, CLI command, or browser check). <!-- gad:note:00000000-0000-7000-8000-000000000011 -->

### Task 1.1 — Write the schema <!-- gad:note:00000000-0000-7000-8000-000000000012 -->

| # | Other table | Status | Priority | Notes |
|---|-------------|--------|----------|-------|
| 5.5 | Also ignored | ⬜ TODO | Low | |

## Work Log <!-- gad:note:00000000-0000-7000-8000-000000000013 -->

<!-- gad:note:00000000-0000-7000-8000-000000000014 -->
Task-keyed log. Append an entry each time a task's status changes.

## Future to-dos <!-- gad:note:00000000-0000-7000-8000-000000000015 -->

<!-- gad:note:00000000-0000-7000-8000-000000000016 -->
When the user tells you to save a task for later (not in scope of this plan), add it here as a
checklist item.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
