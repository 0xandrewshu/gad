---
name: plan-spinoff
description: Spin off a brand-new plan, written with /plan-create, for work that should be pursued independently of the current plan, while keeping the old plan intact. Takes optional source plans and a set of tasks; by default it takes the new projects or tasks proposed in the agent's last response. The new plan names its source plans as its Origin, and each source lists it under Related Plans. Only when the user asks does it move existing tasks from one or more source plans into the new one, marking each one it makes redundant ⏩ Skipped with the new plan's path for the latest status. Replacement mode (`/plan-spinoff replace`) instead copies a plan's remaining work into a new plan that replaces it, and never writes to the old plan; it's how a plan that has grown too big (about 100 KB) is continued. Use when the user types /plan-spinoff, or asks to "spin this off into its own plan", "make that a separate plan", "start a new plan for that", or "move these tasks into a new plan", or says a plan is too big or blocked by a size check, or asks to continue a plan in a fresh file.
allowed-tools: Bash, Read, Edit, Glob, Grep, AskUserQuestion, Skill
---

# Plan Spinoff

While working a plan, the agent sometimes proposes work that's really its own project: a new
feature, a cleanup, a follow-on investigation. Folding it into the current plan would bloat
that plan and tie the two together. This skill writes the new work up as its own plan, so both
plans can be pursued independently.

The old plan stays intact. Its tasks don't change unless the user asks to move some into the
new plan.

| Skill                   | Use it when                                                             |
|-------------------------|-------------------------------------------------------------------------|
| `/plan-spinoff`         | New work becomes its own plan; the old plan carries on                  |
| `/plan-spinoff replace` | A new plan takes over a plan's remaining work; the old one is frozen    |
| `/update-tasks`         | New work belongs in the current plan                                    |
| `/plan-consolidate`     | All remaining work moves to a sequel, or several plans combine into one |

## Conventions

Plans live in the project's plans directory (often `plans/`; use the one its AGENTS.md or
CLAUDE.md names). If the project has plan conventions (check AGENTS.md, CLAUDE.md, or
`plans/AGENTS.md`), follow them, and let them win where they disagree with this skill.
Otherwise use these. **In a project that uses gad**, the plans are in gad's database, and are written there, not in files: see "Plans in
gad" in `/plan-create`'s `plan-conventions.md`. Where a step below says to edit a plan, use those commands, and where it
looks at git for someone else's edits, `gad runs list <plan> --unfinished` says who is working on one.

- **Status legend**: ⬜ TODO, ⌛ In Progress, ✅ Completed (and verified), ⏩ Skipped (or moved
  to another plan), ⏸️ Paused (on hold by choice, or waiting out a period), 🚫 Blocked (waiting
  on another task, PR or outside dependency).
- **Parent and child links**: a spun-off plan sets **Origin** to its source plans' paths; each
  source lists the new plan under **Related Plans**.
- **Plan size**: keep a plan under about 100 KB, so an agent can read it whole. Some projects
  enforce a limit with a pre-commit check; never get around one with `--no-verify` or Git LFS.
- **Replacement names**: a replacement keeps the old plan's date and first words plus a
  two-digit step number (`2026-11-03-search-autocomplete-02-flag-rollout.md`).
- **Never renumber** existing phases or tasks.

The template and the research before writing belong to `/plan-create`. If the project's
AGENTS.md or CLAUDE.md names a style guide for agent messages, follow it in the report.

### Replacement mode

Run with `replace` (`/plan-spinoff replace <plan>`), or when a plan is too big to keep working in:
it's near the 100 KB size limit, a size check refused a commit, or the user asks for a fresh plan
to carry on in. The new plan **replaces** the old one, by copying:

- **The old plan is never written to.** No Related Plans link, no Work Log entry, no ⏩ rows, no
  pointers: it stays exactly as it was, a frozen record. Step 4 is skipped. The trail runs one
  way, from the new plan's Origin and its opening note back to the old plan.
- **Copy, don't summarize, what's still live**: every ⬜, ⌛, ⏸️ and 🚫 task with its Task List
  row (same ID, status and Brief comment), its full Task Breakdown entry, and its Work Log
  entries; the Agent Instructions, Project Background and Future to-dos that still apply, and the note artifacts those
  tasks need (link them to the new plan too).
- **Leave finished work behind.** ✅ and ⏩ tasks, their Breakdown entries and their logs stay in
  the old plan. The new plan's Project Background lists them in one line each, with any
  decision the remaining work depends on, so it works without opening the old plan.
- **Write it from `/plan-create`'s template, filled by copying** (Step 3). Pass the copied
  content along and don't re-research or reword it: the text is already reviewed.
- **Copy open questions and actions word for word**, with the same heading. In a project that uses gad, the old
  plan's page finds the new plan by its Origin, and the same question there by its heading.
- **Look for answers given meanwhile.** The user may answer on the old plan's page while you write. In a project
  that uses gad, store the new plan before the old one is archived. Once it is archived, its page takes no more
  answers: run `gad blockers list <old plan>` then, and carry over each answer that the new plan doesn't have.
- **Keep the numbering.** Copied tasks keep their IDs, so "Task 3.2" means the same task in both
  plans and no ID map is needed.
- **Name it as a replacement**: the old plan's date and first words plus a two-digit step
  number (see Conventions).
- **Open the new plan with a note**: `Replaces plans/<old plan>.md, frozen as of <date>; all
  updates go here.` From then on, every status change, log entry and new task goes in the new
  plan.
- **No confirmation needed** to start, since the old plan doesn't change. Still stop and ask if
  the old plan has uncommitted edits (`git status -- <plan>`) you didn't make: another session
  may be working in it.
- **Your own uncommitted edits** (only without gad, and then the usual case: this session grew the plan and a size check
  refused the commit): carry them into the new plan, then put the old plan back to its committed
  version so the next commit isn't blocked and the old plan stays as last committed. Restoring
  throws those edits away, so first:
  1. Go through every hunk of `git diff HEAD -- <old plan>` and confirm it is in the new plan.
     Edits outside the open tasks (a ✅ task's log, a decision, background) go in the new plan's
     Project Background or Work Log.
  2. Save a copy of the edited file outside the plans directory, for example
     `cp <old plan> tmp/<old plan stem>-uncommitted-YYYYMMDD_HHMMSS.md` (create `tmp/` if needed,
     and don't commit it).
  3. Tell the user which edits the restore will discard and where the copy is, and ask before
     running it: `git restore --staged --worktree -- <old plan>`.

**With gad, the old plan stays active**, so `gad tasks next` can still hand out its tasks. First carry over to the new
plan what the copied tasks need: links (`gad links list <old plan>`, `gad links create`), files and web pages (`gad
artifacts list <old plan>`, `gad artifacts create`), and waits on other tasks (`gad blockers create`, kind `task`). Then
warn the user in the report, and recommend archiving the old plan (`gad plans update <old plan> '{"status":
"archived"}'`), the one change to it, made only if they say so. Before archiving, check that nothing is open or new on it
(`gad blockers list <old plan> --kind user --open`, `gad runs list <old plan> --unfinished`), bring any copied task
whose original changed since the copy up to date (`gad tasks list <old plan>`; tell the user what changed), and repoint other plans' waits on its tasks (`gad blockers list
--kind task --open`) to the copies.

This is extraction by copying, not regrouping, which is why plan size routes here and not to
`/plan-consolidate`.

## Step 1: Collect the work

The inputs, each optional:

- **Source plans**: the plans the new work spins off from, named by path or partial name.
  Without any, use the plan this conversation has been working on, if there is exactly one.
  If there are several, ask which (AskUserQuestion, your best guess first, marked
  `(Recommended)`). If none, the new plan has no Origin.
- **Tasks**: new work in words, or existing tasks to move, as `<plan> <task ID>` ("move 3.2 and
  3.4 from the autocomplete plan").

**By default, read your last response.** Without tasks in the arguments, take the new projects
or tasks your previous message proposed: recommendations, "a separate project would be…",
follow-ups you suggested taking on. With tasks in the arguments, use those, and add the last
response's proposals only if the user says so.

For each item, note what it is, whether it is new work or an existing task to move, and why it
came up. Then:

- **Nothing found**: say so, and ask what the new plan should cover.
- **Unrelated projects**: if the items fall into projects that have nothing to do with each
  other, ask whether to write one plan or one per project. Default to one.
- **Unclear items**: if it's unclear whether the user wants an item in the new plan, ask about
  all of them in one AskUserQuestion (multiSelect), not one question each.

## Step 2: Settle what moves

**Nothing moves by default.** New work goes in the new plan, and the source plans' tasks stay
where they are.

Move an existing task only when the user asks: by naming it, or with "move the related tasks".
For "the related tasks", list the ones you'd move with their ID and short name, and confirm
before touching anything. For each task to move:

1. **Re-read its source plan in full** (Task List, Task Breakdown, Work Log). A previous session
   may have renumbered or merged tasks.
2. **Check its status.**
   - ⬜, ⏸️ or 🚫: it can move.
   - ⌛ In Progress: ask first. Someone may be partway through it under the old plan.
   - ✅ or ⏩: don't move it. Cite it in the new plan's Project Background instead, if the new
     work builds on it.
3. **Check whether the new plan covers it in full.** A task only partly covered stays in its
   source. Tell the user, and offer to split it.
4. **Check what it waits on.** Note its pause end condition (⏸️) or its blocker (🚫). If it
   depends on unfinished work that stays in the source plan, it moves as 🚫 Blocked on that
   task (`<source plan stem> Task 2.1 (<short name>)`), even if it's ⬜ in the source.
5. **Check for uncommitted edits** to the source (`git status -- <plan>`). If another session may
   be editing it, stop and ask.

## Step 3: Write the new plan with /plan-create

Hand the writing to `/plan-create`, which researches the work and fills the standard template.
Pass it what it can't work out on its own:

```text
Skill(skill="plan-create", args="Spinoff from <source plan path(s)>. Origin: <source plan path(s)>.
Objective: <one or two sentences>.
New work:
1. <item>: <what it involves> (proposed because <why>)
Moved tasks (carry each one's status, Design, Relevant files, Unknowns / risks and Verification):
1. <source plan> Task 3.2 (<short name>): <path to the source plan>; <status>, <pause end condition or blocker, if any>
Context it needs from the source: <decisions, landed work, constraints the new tasks depend on>
Called from /plan-spinoff: store the plan (without gad, write its file, uncommitted), and leave the report to it.")
```

**In a project that uses gad, `gad tasks move` carries the moved tasks**, after the new plan is
stored (see "Moving tasks between plans in gad" in `/plan-create`'s `plan-conventions.md`). List
them in the prompt as context under `Tasks that will be moved in with gad (don't write rows for
them)` instead of `Moved tasks`, and skip the **Moved tasks** steps below and in Step 4. This
doesn't apply to replacement mode, which never writes to the old plan.

In replacement mode with gad, the copied text is what `gad plans render <old plan>` prints. Take the ID comments (`<!-- gad:… -->`) out of it, or
gad refuses the copy.

`/plan-create` stops once the plan is written. Then finish the new plan yourself:

- **Header**: **Origin** names every source plan by path.
- **Moved tasks**: each keeps its status from Step 2, so a ⏸️ or 🚫 task doesn't arrive as ready
  to start. Its Brief comment says where it came from and what it waits on (`was <plan stem> 3.2;
  paused until the flag soak ends`), and its **Unknowns / risks** records the same end
  condition or blocker. Its Breakdown entry carries the source's Design, Relevant files,
  Unknowns / risks and Verification. Copy only the context the task needs, so the new plan
  works without opening the old one.
- **Work Log**: a first entry, `### Plan created`, with today's date, why the work was spun off,
  and, if tasks moved, the ID map (`<plan stem> 3.2 → 1.1, <plan stem> 3.4 → 1.2`).

## Step 4: Link the source plans

Every source plan gets these changes, even when no task moved:

1. **Related Plans**: add the new plan's path with a note, such as
   `(spun off 2026-11-17: search analytics dashboard)`.
2. **Work Log**: an entry with today's date saying what was spun off and where.
3. **Moved tasks only**: set the task's status to `⏩ Skipped`, and append
   `Moved to plans/<new plan>.md Task 1.1; see there for the latest status` to its Brief comment,
   keeping what the comment already says (it may record a decision). Keep its Task
   Breakdown entry, and add one line at its top pointing to the new plan. Don't delete or
   renumber anything.

Nothing else in a source changes. Its other tasks, their statuses and their order stay as they
were.

## Step 5: Check and report

**Check:**

- The new plan's Origin names every source, and every source's Related Plans names the new plan.
- Every moved task is ⏩ in its source, with the new plan's path, and appears in the new plan
  with `was <plan stem> <ID>`. For tasks moved with gad, the source says `Moved to <plan>:<n>` and the new plan `Moved from <plan>:<n>`.
- No source has any other change (`git diff` on each source, or `gad changes list <source> --session <yours>`). In replacement mode the old plan
  has no change at all, the new plan holds every ⬜, ⌛, ⏸️ and 🚫 task with its Breakdown entry,
  and the new plan is under 100 KB (`wc -c`).
- Every Task List table has the same number of columns on every row.

**Report** with highlighted labels, each in inline code:

- `Plan:` the new plan's path, then `Spun off from:` each source plan's path.
- `Status:` what the new plan covers and how many tasks it has, and how many moved.
- `Needs from you:` the scoping questions `/plan-create` left open, a partly-covered task to
  split, or "nothing; your choices are at the end".

Then a table of the new plan's tasks (Task ID, Task name, Status, From: `new` or
`<plan stem> 3.2`). End with Your Choices, for example: review the plan with `/plan-review`,
or start its first task.

**In a project that uses gad, the new plan is stored when you report**, with the question "Is this plan ready to start?" that holds up
its first tasks, moved ones too. So nothing in it starts before the user says so, on its page or here. The sources' links are stored as well: they're
under way, and only gained a link and a log entry. Moving a task needs the user's word, which Step 2 has. In replacement mode, leave that question
out, since the work goes on as it was, and never run `gad tasks move`, which would mark the old plan's tasks ⏩.

**Without gad, commit without asking**, before you report, unless the project's AGENTS.md or CLAUDE.md says not to commit
without asking, and give the short SHA in `Status:`. Commit
the new plan and the source edits together, in the project's commit style (the message names the new plan and the source plan it was spun off from; in
replacement mode, the new plan alone). Changes the user asks for after that are new commits;
never amend, rebase or git push.

## Rules

- **The old plan stays intact.** Only Step 4's links and the ⏩ rows for tasks the user asked to
  move. In replacement mode, nothing at all.
- **Name tasks with their plan, ID and short name**, since IDs repeat across plans: "Task 3.2
  (highlight matched text) in `2026-11-03-search-autocomplete`".
- **Don't invent work.** The new plan covers what was proposed or asked for. Gaps you notice go
  in the report as questions, not into the plan as tasks.
- **Never put secrets or a real user's text** in either plan; paraphrase.
