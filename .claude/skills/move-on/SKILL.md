---
name: move-on
description: File the questions you're waiting on the user for, then go back to unblocked work instead of waiting. Adds each question to the plan in gad as a decision (background, options, recommendation) that holds up only the tasks that need the answer, and starts the next task. The user answers later on the plan's Blockers page. Use when the user types /move-on, or says "move on", "park that question", "file that and keep going", or "work on something else while I think".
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

- Add a Work Log entry to the plan for the task: what's done, where it stopped, and what's uncommitted.
- If the next task touches the same files, commit the unfinished work as `wip: …`, as long as the
  project's hooks pass. Otherwise leave it. Never throw it away, and don't use `git stash`.

## Step 3: File each question as a decision

A question is a row of the Task List with the kind `decision`. It holds up the tasks that wait on it, and
`gad tasks next` never picks it as work.

Follow "Decisions" in `/plan-create`'s `plan-conventions.md`. It has the format, where the
decision goes (right after the task you're working on, unless there's a better place), and the commands.
Explain it for someone with no context: the background, each option with its cost, your recommendation, what it
holds up, what happens if nobody answers, and whether it can be undone.

1. **Check the plan for the question first.** If an earlier run already filed it, make sure
   its row has the full question and the right tasks waiting on it, and don't add another. The user may be
   reading it in another session right now, so don't change the options of one you filed earlier: file what's
   new as a question of its own, and name the first one in it.
2. **Push the plan** (`gad sync push plans/<plan>.md`), so that gad has your edits.
3. **File all the new questions in one `gad tasks create` call**, each with its `slug` and `blocks`.
4. **Pull the plan** (`gad sync pull <plan>`) to bring them into the markdown, and commit it.

## Step 4: Pick up the next task

Run `gad tasks next <plan>`.

- **It names a task:** report as below, then start it in the same turn. Don't wait for a reply.
- **It names a decision:** the user sent that question back. Rework it as "Sent back" under "Decisions" in
  `plan-conventions.md` says, then run `gad tasks next` again.
- **It names none:** report, say which questions everything is waiting on, and stop. Don't poll for
  answers, start work in another plan, or invent work.

```markdown
`Filed:` <n> questions. Answer them in the plan's Blockers tab in `gad serve`.
- Decision 2.1B (<question>) holds up Task 2.1 (<name>) and Task 2.2 (<name>)

`Next:` Task 2.4 (<name>), or "nothing: every open task waits on an answer"
```

## Answers, between tasks

Each time you finish a task, run `gad sync push plans/<plan>.md`, which also brings the user's answers
into the file, and then `gad tasks next <plan>`. A task whose questions are all answered shows up there
again, in its usual order of priority. Don't drop the current task halfway when an answer arrives.

Before you start a task that was blocked, read the decision it waited on. Its `comments` is the answer,
and its `design` is the question:

```sh
gad tasks get <plan>:2.1B
```

Do what the answer says, even where it differs from your recommendation. If the answer raises a new
question, file that one too.
