---
name: move-on
description: File the questions you're waiting on the user for, then go back to unblocked work instead of waiting. Adds each question to the plan in gad as a blocker (background, options, recommendation) that holds up only the tasks that need the answer, and starts the next task. The user answers later on the plan's Blockers page. Use when the user types /move-on, or says "move on", "park that question", "file that and keep going", or "work on something else while I think".
allowed-tools: Bash, Read, Edit, Write, Glob, Grep
---

# Move On

You asked the user something, and they'd rather answer later. File the question so it can be answered
without you, then get back to work. The user answers in the plan's Blockers tab in `gad serve` (or with `gad blockers`), so **the filed question is all the reader gets**: they can't scroll up to this conversation.

In the commands below, use `gad`, or `bin/gad` from the repo root when it isn't on PATH. With neither,
or when the work isn't in a plan, stop and say what's missing: there's nowhere to file the question.

## Step 1: Collect the questions

List every decision, approval or action you're waiting on the user for. Drop one only if the code, the
docs or an answer the user already gave settles it, and say so in your report.

**Never drop one by guessing.** If it was worth asking, it waits, even when it's easy to undo.

For each one, work out which tasks in the plan can't be done, or might have to be redone, without the
answer. Block those and no others. A task that already waits on one of them needs no blocker of its own.

## Step 2: Leave the current task in a safe state

Skip this if the current task isn't one of the blocked ones.

- Add a Work Log entry for the task (`gad notes create <plan>`, with `## Work Log` and `### Task 2.1` above it): what's done, where it stopped, and what's uncommitted.
- If the next task touches the same files, commit the unfinished work as `wip: …`, as long as the
  project's hooks pass. Otherwise leave it. Never throw it away, and don't use `git stash`.

## Step 3: File each question as a blocker

A choice or an approval is a blocker of the kind `user_question`, and something only the user can do is one of the
kind `user_action`. Each holds up the tasks that wait on it, and isn't in the Task List.

Follow "Questions and actions" in `/plan-create`'s `plan-conventions.md`. It has the format and the commands.
Explain it for someone with no context: the background, each option with its cost, your recommendation, what it
holds up, what happens if nobody answers, and whether it can be undone.

1. **Check the plan for the question first.** If an earlier run already filed it, make sure
   its entry has the full question and the right tasks waiting on it, and don't add another. The user may be
   reading it in another session right now, so don't change the options of one you filed earlier: file what's
   new as a question of its own, and name the first one in it.
2. **File all the new ones in one `gad blockers create` call**, each with its `holds`. gad numbers them (B1, B2).
   They're in the plan at once, with nothing to push, unless the project still keeps a file of each plan ("When the plan also
   has a file" in `plan-conventions.md`). When gad says that its reviewer reads them first, don't wait for that: go on to
   Step 4, and say so in the report ("Reviewed first" in `plan-conventions.md`).

## Step 4: Pick up the next task

Run `gad tasks next <plan>`.

- **It names a task:** report as below, then start it in the same turn (`gad tasks start <plan>:<task>`). Don't wait for a
  reply. If that's refused, see "Starting and finishing" in `plan-conventions.md`.
- **`question` is set:** the user replied. If the outcome starts with `Clarify:` or `Request changes:`, they sent it
  back: rework it as "Sent back" under "Questions and actions" in `plan-conventions.md` says. Otherwise it's an answer:
  review it as "Review" there says. Then run `gad tasks next` again.
- **Both are null:** if it says that other agents have what's left, tell the user. Otherwise report, say which questions everything is waiting on, and stop. Don't poll for
  answers, start work in another plan, or invent work.

```markdown
`Filed:` <n> questions. Answer them in the plan's Blockers tab in `gad serve`.
- Question B1 (<question>) holds up Task 2.1 (<name>) and Task 2.2 (<name>). <Being reviewed: yours in 10 minutes at
  most, perhaps reworded>

`Next:` Task 2.4 (<name>), or "nothing: every open task waits on an answer"
```

## Answers, between tasks

`gad tasks finish` prints the next task, with the user's answers taken into account. A task whose questions are all answered
shows up there again, in its usual order of priority. Don't drop the current task halfway when an answer arrives.

An answer sent from the page, or recorded and not closed, holds its tasks until it's reviewed. `gad tasks next` then
gives it to you in `question`: review it as it says, and the tasks are free.

Before you start a task that was blocked, read the question it waited on. Its `outcome` is the answer,
and its `body` is the question:

```sh
gad blockers get <plan>:B1
```

Do what the answer says, even where it differs from your recommendation. If the answer raises a new
question, file that one too.
