---
name: plan-consolidate
description: Carry a plan's remaining work into a fresh plan, in two modes. Replace starts a sequel to one plan when a design change resequenced its tasks. Merge folds the open tasks of several related plans into one themed plan. Picks the carried tasks, brings over only the context they need, renumbers them in the new order, names the file so it sorts beside its predecessors, links old and new plans both ways, and optionally archives the sources. Use when asked to resequence, consolidate or merge plans, or to "write a new plan for the remaining work in a new order". Not for a plan that's too big (near about 100 KB): to carry a plan on unchanged in a fresh file, use /plan-spinoff replace.
allowed-tools: Bash, Read, Write, Edit, Glob, Grep, AskUserQuestion, Skill
---

# Plan Consolidate Skill

Plans change course. A design change reorders the remaining tasks, or several plans turn out to
share one theme. Patching such a plan in place costs more than starting a clean one. This
skill writes the clean one and leaves a trail between old and new.

Two modes:

| Mode | Sources | New plan's name | Typical ask |
|------|---------|-----------------|-------------|
| **Replace** | one plan (or one family of sequels) | shares the source's date and first words, plus a step number | "Build a new replacement plan for the remaining work and new sequence of steps" |
| **Merge** | several plans on different topics | fresh themed name, today's date | "Create a new plan for closing out these old plans" |

Plans live in the project's plans directory (often `plans/`; use the one the project's AGENTS.md
or CLAUDE.md names). If the project has plan conventions (check AGENTS.md, CLAUDE.md, or
`plans/AGENTS.md`), follow them, and let them win where they disagree with this skill. Otherwise
the rules inlined below are enough. The plan template lives in `/plan-create`. Archiving is
`/plan-complete`'s job.

**In a project that uses gad**, the plans are in gad's database, and are written there, not in files: see "Plans in
gad" in `/plan-create`'s `plan-conventions.md`. Where a phase below says to edit a plan, use those commands. A plan's filename is its slug there.

Status legend used below: ⬜ TODO, ⌛ In Progress, ✅ Completed (and verified), ⏩ Skipped (or
moved to another plan), ⏸️ Paused, 🚫 Blocked.

`/plans-clean plans` calls this skill in Merge mode for the plans you mark **Consolidate**,
passing the sources and themes. Skip the questions it already answered.

---

## PHASE 1: READ AND RECONCILE

1. **Identify the sources** and the mode. If the user named one plan, it's Replace. If they named
   several unrelated ones, it's Merge. If unsure, ask.
2. **Check for uncommitted edits** to the sources (`git status --porcelain -- <source plans>`)
   before changing anything (with gad, `gad runs list <plan> --unfinished`). Another session may be working on one; if so, stop and ask. Do this
   first: from step 4 on, this skill edits the sources itself, and a later check would mistake
   those edits for someone else's.
3. **Re-read each source in full**: Task List, Task Breakdown and Work Log. Don't rely on memory
   of the plan; a prior session may have renumbered or merged tasks.
4. **Reconcile statuses with git and the code host.** Statuses go stale. Skip this check when
   the caller passes statuses it already confirmed. Otherwise use whatever evidence the
   repository has:
   - **With a remote** (`git remote` lists one, usually `origin`): fetch it, with a time limit
     where one is available (`timeout 60 git fetch origin`; stock macOS has no `timeout`, so run
     plain `git fetch origin` there), and look on the project's base and default branches (for
     example `origin/main`).
   - **Without one**: look on the local base and default branches.
   - **With GitHub** (`gh repo view` works): also use `gh pr list` / `gh pr view`, in other repos
     the plan touches too.

   Mark tasks that are done but not marked, and add a Work Log entry citing the evidence. When a
   source is missing (no remote, no network, `gh` absent or not signed in), mark each status that
   depended on it **unconfirmed** and name the missing source in the Work Log entry. Stay
   read-only: don't check live infrastructure or production systems. Call anything that depends
   on them **unconfirmed** too.

## PHASE 2: CHOOSE THE CARRIED TASKS

1. List every task that isn't ✅ or ⏩: ⬜, ⌛, ⏸️ and 🚫.
2. Decide which to carry. Default: all of them. Drop a task only when it's obsolete after the
   design change; say why in the source's row (⏩ with the reason).
3. Add tasks the user surfaced in conversation that aren't in any plan yet.
4. **Resequence.** Order the carried tasks the way the work will actually run now. Group them into
   phases by what they are about and what they wait on, not by source plan. Each reason for the
   new order becomes a decision (Phase 5, step 5).

## PHASE 3: DECIDE EACH SOURCE PLAN'S FATE

Ask about each source with `AskUserQuestion` (up to 4 questions per call). Name the plan, its
done count and how many tasks move, because the summary may be off screen. The options are:

- **Keep and update**: the source stays in the plans directory. Its carried rows point to the new
  plan, and it stays as the record of what was done.
- **Archive**: after the new plan is written, run `/plan-complete` on the source to move it to the
  archive folder.

Skip this question when the caller already answered it (`/plans-clean plans`'s Consolidate
means Archive).

The archive folder is `plans/archive/` in the plans directory, flat, with filenames unchanged,
unless the project's conventions name another place. If it's missing, say so and offer only Keep
and update.

## PHASE 4: NAME THE NEW PLAN

The filename is what keeps a plan's history readable. Listing the plans directory must show
related plans side by side, in order.

### Replace mode: shared prefix plus a step number

The **family prefix** is the original plan's date plus its first few words (usually 2–3, enough
to be distinctive). The rest of each filename is the plan's own unique name. Step numbers are two
digits; the original plan is step `01`.

```text
<YYYY-MM-DD>-<first-words>-<NN>-<unique-name>.md
```

- The date is the **original plan's** date, not today's. The new plan's real creation date goes
  in its **Created** header.
- **Find the family**: every plan in the plans directory and in `plans/archive/` whose name holds
  the same first words and either the same date or an `-NN-` step. Confirm membership through the
  **Origin** / **Related Plans** links.
- **Step number**: one more than the highest step in the family, counting the original as `01`.
  Never reuse a number, even one whose plan is archived.

**Two plans in the family** (the first sequel): the original keeps its name, and only the new
plan gets a step.

```text
plans/
  2026-11-03-search-autocomplete.md                  <- original, unchanged
  2026-11-03-search-autocomplete-02-flag-rollout.md  <- new
```

**Three or more plans**: every family plan still in the plans directory must carry the prefix and
a step. Rename any that don't: the original becomes `-01-` (add a short unique name if it had
none beyond the prefix). Plans already archived keep their names.

```text
plans/
  2026-11-03-search-autocomplete-01-dropdown.md
  2026-11-03-search-autocomplete-02-flag-rollout.md
  2026-11-03-search-autocomplete-03-old-box-removal.md
```

With gad, a plan's name can't be changed, so leave the others as they are: the new plan alone carries the prefix and the step. Without
gad, to rename a plan in the plans directory:

1. `git mv` it.
2. Rename its artifacts in the plans directory's subfolders (such as `plans/tasks/`,
   `plans/logs/`) too, because their filenames start with the plan's exact filename stem.
3. `git grep` the old filename across the repo (code, config, docs, `AGENTS.md`, `CLAUDE.md`,
   `.claude/`, other plans) and update every reference.

### Merge mode: a fresh themed name

Use today's date and a theme, such as `plans/2026-11-20-search-quality.md`. When
the sources fall into more than one theme, write one plan per theme. A source alone in its theme
gets its own plan.

### Either mode

If the target filename already exists, don't overwrite it. Ask whether to merge into that plan or
pick another name.

## PHASE 5: WRITE THE NEW PLAN

**In a project that uses gad, `gad tasks move` carries the open tasks**, in PHASE 6B (see "Moving tasks between plans in gad" in `/plan-create`'s
`plan-conventions.md`). Write the phases, context and the old-to-new ID map here, but no
carried tasks. The steps below that rewrite a carried task's text, Brief comment or references
happen after the move.

Read the template in the `/plan-create` skill and fill it the way that skill says, copying the
`## Task Update Workflow` and `## Future to-dos` blocks verbatim (in gad, leave out the Workflow: gad writes it). Then apply
these rules.

1. **Objective: one short paragraph, 2–4 sentences.** One or two sentences on the overall
   project's goal, then one or two on this plan's own objective, kept separate. Don't spend long
   on it.
2. **Header**:
   - **Created**: today.
   - **Origin**: each source plan's path. For a source you'll archive, use its archive path
     (`plans/archive/<filename>`), and confirm it after `/plan-complete` runs.
   - **Related Plans**: the other family plans, if any.
3. **Task List**:
   - Renumber from Phase 1 in the new order, and keep the old-to-new map for the Work Log
     (step 7).
   - Rewrite every task reference in the carried content with that map: "Waits on", "Blocked
     by" and "Depends on" notes, Brief comments, Task Breakdown text and Waits and Deadlines
     rows. In Merge mode, map by plan and ID, since two sources can both have a 4.8. A reference
     to a task that wasn't carried (finished, or left in a source) names its plan and old ID
     instead: `<plan> 4.8 (done)`.
   - Re-check each carried task's priority (see Notes, Priority and placement), and put the High
     tasks in Phase 1.
   - In each Brief comment, say where the task came from: `was 4.8` in Replace mode,
     `was <plan> 4.8` in Merge mode.
   - Tag each task **(H)** human or **(A)** agent.
   - Keep statuses as they were. Use ⏸️ Paused for a task on hold by choice or waiting out a
     period (a soak, a deadline, a decision the human deferred), with
     `Paused by the human <date>, waiting on <x>` when that applies. Use 🚫 Blocked for a task that
     can't start until another task, PR or outside dependency finishes.
4. **Context: only what the carried tasks need.** Go task by task and copy what that task depends
   on, and nothing else:
   - What already landed that it builds on (a table: what, where, PR or run).
   - Current state it starts from (environments, versions, resource IDs).
   - Constraints and standing rules that apply to it.
   - Decisions it relies on, with their **original IDs** so old references still resolve.
   - Its design, relevant files and verification from the source's Task Breakdown, plus the exact
     commands for any irreversible step. Archived plans may be pruned, so the new plan must work
     without opening them.

   Everything else (finished tasks' history, superseded decisions, old logs) stays in the source.
   Point to it in one line instead of copying it.
5. **New decisions get a new ID series** (e.g. D1, D2 when the source used A1…; not B1, which is a blocker's number). Record why the
   order changed as decisions: what was chosen, the alternatives, why.
6. **Waits and Deadlines**: if any task waits on time, add a `## Waits and Deadlines` section
   straight after the Task List, with:
   - a waits table: wait, started, earliest end, blocks, ends when
   - a deadlines table: date, task, why
   - the ordering rules
7. **Work Log**: the first entry, `### Plan created`, says why the plan was started. It also maps
   every old task ID to its new one (`4.8 → 1.1, 4.3 → 1.2, …`, or `<plan> 2.6 → 3.1` in Merge
   mode).
8. **Future to-dos**: carry the sources' open items that still apply. With gad, add each to the new plan once it's stored:
   `gad tasks create '{"kind": "todo", "plan_id": "<new plan>", "title": "…"}'`.
9. **Self-reference**: if the plan has a final "archive this plan" task, its done-check must
   exclude that task itself.

## PHASE 6: POINT THE SOURCES AT THE NEW PLAN

Old and new plans must reference each other.

1. In each source, mark every carried row ⏩ Skipped with `Moved to <new plan> Task N`. For a
   checkbox-style plan, add a callout at the top instead. With gad, skip this: the move in
   PHASE 6B does it.
2. Add the new plan to the source's **Related Plans** with a note, such as
   `(continued in <new plan>, every open task moved, <date>)`, and add a Work Log entry.
3. Check that the new plan's **Origin** names the source.

## PHASE 6B: STORE THE PLAN AND MOVE THE TASKS, WHEN THE PROJECT USES GAD

Skip this phase when the project doesn't use gad.

1. **Ask before moving.** Moving the carried tasks closes them in their sources, which other agents may be working from. Show the new sequence as a phase
   table (new ID, short name, owner, status, where it came from), the open decisions, and each source's fate (Keep or Archive). Choices: `Go ahead` or
   `Revise`. Open decisions don't stop it: they're questions in the new plan.
2. **Store the new plan** without the carried tasks, then move them in one `gad tasks move` body, with `slug` set from the
   old-to-new map. Apply PHASE 5's rewrites to the carried tasks, and PHASE 6's links to the sources.
3. **Add the question "Is this plan ready to start?"** to the new plan, holding up its first tasks, unless the user's `Go ahead` covered the work too.

## PHASE 7: ARCHIVE THE SOURCES MARKED ARCHIVE

Do this in the same pass, not as a task for later.

**With gad, first re-file what still waits on the user** in each source marked Archive. `gad tasks move` leaves an open
action, and a question that holds a task, in the source, and the moved copy waits on it there. Once the source is closed,
its page takes no more answers.

- List them: `gad blockers list <source> --kind user --open`. One that already has an answer: review it and close it first.
- File each one that still matters in the new plan (`gad blockers create`, `--dry-run` first). Its `holds` takes the
  copies and every task in another plan that the old one holds, so none is unblocked when the old one closes.
- Only then close the old one: `gad blockers update <source>:B<n> '{"outcome": "Dropped: moved to <new plan>:B<n>"}'`.
  If the user wrote on it, ask them first and send their words as `user_asked`.

Also check that `gad tasks list <source>` shows no task still `todo`, `in_progress`, `paused` or `blocked`.

1. **Remove live dependencies first.** `git grep` each source filename across code, config, docs,
   `AGENTS.md`, `CLAUDE.md` and `.claude/`. Repoint each call site to the new plan, or put the
   reason inline. Fix any wrong citation you find. Leave illustrative examples alone. In other
   repos, don't edit: add a task to the new plan and report it.
2. Run `/plan-complete` on the source, and skip any standalone follow-up to-do doc it offers to
   write, because the new plan holds the follow-ups. Pass `archiving agreed via /plan-consolidate`: the user settled in PHASE 3 that the source is archived, so it
   doesn't ask that again.
3. Check that the new plan's **Origin** matches the archive path `/plan-complete` reports.

## PHASE 8: VERIFY AND REPORT

1. **Verify**:
   - Listing the plans directory shows the family side by side, in step order.
   - Every renamed plan's artifacts were renamed with it.
   - No reference in the repo names an old or renamed path.
   - Every archive path the new plan names exists.
   - No source still has an open row that wasn't marked ⏩ Moved.
2. **Report**:
   - The new sequence as a phase table: new ID, short name, owner, status, and where it came from.
   - Then the files that were created, renamed or archived.
   - Then any tasks that were dropped, and why.
3. **gad, when the project uses it**: say that the new plan is stored, and that its first tasks wait for the user's answer to "Is this
   plan ready to start?".
4. **Commit without asking**, before the report, and name the short SHAs in it, unless the project's
   AGENTS.md or CLAUDE.md says not to commit without asking. Plan-only changes go in their own
   commit (with gad there are none, unless the project still keeps a file of each plan). The archived moves are committed like any other change in the repo. Changes the user asks for after that are new
   commits.

---

## NOTES

- **Replace vs patch**: if the user only wants a few rows changed, edit the plan in place. Use this
  skill when the order of the remaining work changed.
- **Too big is not a reason to consolidate.** Plans should stay under about 100 KB so an agent can
  read them whole; some projects enforce it with a pre-commit check. A plan near that size is
  continued with `/plan-spinoff replace`, which copies its open work into a new plan and never
  edits the old one.
- **Replace vs spin off**: to take some work into its own plan while the source carries on, use
  `/plan-spinoff` instead.
- **Priority and placement.** Tasks are High for research, mockups and migrations, Low when
  optional (the plan's main objective doesn't need them), and Medium otherwise. Highest and Lowest are
  rare, and a carried task keeps one that the user set. Finish in-progress
  work first, then take open tasks Highest first, from any phase. New tasks go in a new phase at the
  end, or, when an open task needs them first, in an inserted phase such as 2B right before it,
  and that task waits on them.
- **Stopping for the user.** Work through without asking, and stop only for what only the user
  can decide or do. If the project's AGENTS.md or CLAUDE.md lists those, use its list. Otherwise:
  a product or UX choice with no approved mockup, real spend, a push, merge or deploy, production
  access, an infrastructure change, and anything destructive or hard to reverse.
- **Statuses**: moved tasks are ⏩ Skipped, never deleted. ⏸️ Paused and 🚫 Blocked mean
  different things (Phase 5, step 3).
