---
name: update-tasks
description: Record work that has drifted from the active plan as tracked tasks. Collects the actions this conversation proposed or agreed that the plan doesn't track, both new work and changes to an existing task's specification, plus a fix-the-cause task for each problem it worked around on the spot that will recur, and finds the active plan (offers /plan-create if there is none, asks with a recommendation if there are several). It checks each item against the current Task List, reports every item it considered (including the ones it doesn't track, with the reason), then adds the uncovered ones by the plan's priority and placement rule (High for research, mockups and migrations, Low when optional, Medium otherwise; a new phase at the end, or an inserted phase such as 2B when an open task needs it first, and that task waits on it), with Task Breakdown and Work Log entries. Finally it reviews whether the new tasks can really run where they land in the implementation and rollout order, and raises any that can't. Use when the user types /update-tasks, or says "add these to the plan", "track this in the plan", "update the tasks", "that's not in the plan", or "we've drifted from the plan".
allowed-tools: Bash, Read, Edit, Glob, Grep, AskUserQuestion, Skill
---

# Update Tasks

While working a plan, the agent sometimes proposes work the plan doesn't track. It might be a
**new task** nobody wrote down, or a **spec change**: work close to an existing task, but the
conversation changed what that task should do. Either way the plan stops matching the work, and
the next session, which goes by the plan, loses it.

This skill puts that work back in the plan. It adds tasks; it doesn't implement them.

Plans live in the project's plans directory: use the one its AGENTS.md or CLAUDE.md names, else
`plans/`. The examples below use `plans/`. **In a project that uses gad**, the plan is in gad's database and is changed there, not in a file:
see "Plans in gad" in `/plan-create`'s `plan-conventions.md`. Where a step below says to edit the plan, use those commands. If the project has plan conventions (check AGENTS.md,
CLAUDE.md, or `plans/AGENTS.md`), follow them, and let them win where they disagree with this
skill. Otherwise the rules inlined here are enough. If the project's AGENTS.md or CLAUDE.md names a
style guide for agent messages, follow it for the report.

## Called from another skill

`/plan-review`, or another skill such as a code review, may hand its **Update Tasks** choice to
this skill, with arguments like `plan=<path> source="PR review" items: 1. … 2. …`. Then:

- **Step 1**: record only the listed items, with no conversation sweep. Each item is new work
  unless Step 3 finds otherwise. The caller already showed them to the user, so don't ask
  whether to track them.
- **Step 2**: use the `plan=` path. With `plan=none` (the caller found no plan), don't look for
  one in the conversation or the branch: go straight to **No active plan** below. Without
  `plan=`, find the plan as usual.
- **Steps 3 to 6**: run as usual. Start each Brief comment and Work Log entry with the source:
  `From PR review: Before merge row 2 (timeout test)`. In Step 6, also check the merge boundary
  for items from a code review: a Before merge item must not sit after a task that merges or
  deploys that change, and an after-merge item must not sit before it.
- **Step 7**: report only the `Plan:`, `Status:` and `Needs from you:` lines, the outcome table and
  any out-of-scope and sequencing decisions, each with its options and recommendation. Leave out
  Your Choices. The calling skill then shows its own table again with the new IDs and carries on from there.

## Step 1: Collect the candidate work

List what this skill should record, from these sources, in this order:

1. **The arguments**, if the user passed any (`/update-tasks add a timeout test and the
   popularity backfill`). With arguments, record only those items and skip sources 2 and 3,
   unless the user also says "and the rest".
2. **The conversation**: actions you or the user proposed that aren't in the plan. Look for next
   steps you recommended, "we should also…", follow-ups to an error or a review finding, and
   points where the user changed what a task should do ("actually, rank by popularity, not
   alphabetically").
3. **Problems hit and fixed during this conversation**: errors, manual reruns, restarts, config
   file repairs, re-logins, and any other workaround applied on the spot. For each one, ask
   whether it will happen again. If it will, the candidate is the work that removes the cause,
   not the workaround already done: "find what removes `SEARCH_API_URL` from the local `.env`",
   not "rerun `./scripts/dev-up`". If it won't, it's still a candidate, and Step 3 records it as
   Not tracked.

A **candidate** is every item you considered from these sources, including the ones you decide
not to track. Don't filter before the report: Step 3 gives each one an outcome, and Step 7
shows each one as a row, so the user can see what you dropped and why.

For each candidate, write down:

- **What**: the work, in a sentence.
- **Kind**: new work, or a spec change to a named existing task.
- **Why**: what prompted it (an error, a review, the user's request), quoted briefly.
- **Agreed?**: the user asked for it or accepted it, or only you proposed it.
- **Recurs?** (problems from source 3 only): yes, and why you think so ("something removes the
  line, and only the setup script puts it back"), or no ("expected: a restart after the app's
  config file changed").

If the user rejected a candidate, its outcome is `Not tracked: you rejected it`; don't ask
about it again. If the user deferred something ("later", "not in this plan"), it goes under
the plan's **Future to-dos**, not the Task List; say so in the report.
If it's unclear whether the user wants a candidate tracked at all, ask in one AskUserQuestion
(multiSelect) listing all the unclear ones, instead of one question each.

If there are no candidates at all, say so and stop. If every candidate ends up Not tracked,
skip Steps 4 to 6 and report the table.

## Step 2: Find the active plan

Active plans are the top-level `plans/*.md` files, not a conventions file such as
`plans/AGENTS.md` and not the subfolders. With gad, they're what `gad plans list --status active` prints, and
rule 3 is the plans that `gad changes list --session <yours>` and `gad tasks list --status in_progress` name, and those
whose `branch` in `gad plans list --status active` is the current one (not the default branch). A branch name can be
reused, so when only the branch points to a plan, confirm it with the user (AskUserQuestion) before adding to it. Stop at the first rule that
gives an answer:

1. **The user named one** in the arguments: use it (match a partial name against `plans/*.md`).
2. **This conversation worked on plans**, by reading, editing or citing them: if it was exactly
   one, use it. If it was several, go to the question below.
3. **This branch touched plans**: list the plans changed since the branch left the project's
   default branch, plus any with uncommitted changes:

   ```bash
   default=$(git symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null)
   [ -n "$default" ] || for b in origin/main origin/master main master; do
     git rev-parse -q --verify "$b^{commit}" >/dev/null && default=$b && break
   done
   echo "default branch: ${default:-NOT FOUND}"
   base=$(git merge-base HEAD "$default")
   { git -c core.quotePath=false diff --name-only "$base" HEAD -- 'plans/*.md'
     git -c core.quotePath=false diff --name-only HEAD -- 'plans/*.md'      # uncommitted changes
     git -c core.quotePath=false ls-files --others --exclude-standard -- 'plans/*.md'; } \
     | grep -E '^plans/[^/]+\.md$' | grep -v '^plans/AGENTS.md$' | sort -u \
     | while IFS= read -r f; do [ -f "$f" ] && printf '%s\n' "$f"; done
   ```

   If it prints `NOT FOUND`, ask the user for the default branch instead of guessing. Git's
   `plans/*.md` also matches subfolders, so the first `grep` keeps top-level plans only. The last
   line drops plans the branch deleted. Each command prints one path per line, unquoted, so
   filenames with spaces survive.

   If exactly one plan comes back, use it.
4. **None**: no plan is active.

**Several candidates.** Ask with AskUserQuestion: "Which plan should these tasks go in?" Put the
plan you think fits first, marked `(Recommended)`, and say why in its description: the
conversation worked in it, the candidates touch its files, it has open tasks on the same
feature. List up to three more. Don't ask if one plan is clearly the parent of the others and
the candidates belong to a child; pick the child and say so.

**No active plan.** Offer to create one, with AskUserQuestion:

- `Create a new plan (Recommended)`: run `/plan-create` with the candidates from Step 1 as its
  scope, leaving out the deferred, not-tracked and out-of-scope ones. `/plan-create` writes the
  plan, so the new tasks become its phases. Then add the deferred ones to its **Future
  to-dos** (Step 4.5), skip Steps 3 to 5 otherwise, run Step 6 on the new plan, and report.
- `Pick an existing plan`: list the three most recently modified `plans/*.md` as the next
  question.
- `Don't record them`: stop, and list the candidates in your reply so they aren't lost.

Name the chosen plan by its full path in every message after this.

## Step 3: Read the plan, then check what it already covers

Read the plan in full (with gad, `gad plans render <plan>`): the Task List, the Task Breakdown and the Work Log. Don't work from your
memory of it; a previous session may have renumbered, merged or dropped tasks. Then put each
candidate in one of these buckets:

| Bucket          | Means                                                                    | Action                                                          |
|-----------------|--------------------------------------------------------------------------|-----------------------------------------------------------------|
| Covered         | An existing task already does this, as the conversation now specifies it | None; cite the task                                             |
| Partly covered  | An existing task does some of it                                         | Add a task for the rest only                                    |
| Spec change     | An existing task does similar work, but the specification has changed    | Add a task that states the change; link the old task (Step 4.4) |
| Not covered     | No task does this                                                        | Add a task                                                      |
| Future to-do    | The user deferred it                                                     | Add a checklist item to **Future to-dos**                       |
| Not tracked     | Fixed on the spot and won't recur, expected behavior, or user-rejected   | None; it still gets a `Not tracked: <reason>` row (Step 7)      |
| Out of scope    | The work lands outside what the plan covers                              | Don't add it yet; ask where to track it (below)                 |

Judge coverage by what a task's Design and Verification say, not by its title alone. "Return
suggestions" doesn't cover "rank suggestions by popularity" if its Design says alphabetical. When
the plan's Work Log or a recorded decision says the opposite of a candidate, it is a spec change,
and the conversation's version wins only if the user agreed to it; otherwise ask.

A root-cause candidate from Step 1 source 3 goes in whichever bucket fits the fix, like any
other. Its Brief comment names the workaround: `New: SEARCH_API_URL keeps disappearing from
.env; fixed by hand by rerunning ./scripts/dev-up on 2026-11-18`.

**Out of scope.** Treat the paths, components and layers a plan names as its scope boundary: an
adjacent issue gets logged, not fixed (if the project's AGENTS.md or CLAUDE.md defines scope
rules, use those). That decides where a candidate is tracked, not whether it is. A candidate is
out of scope when its work would touch files or layers the plan doesn't name in its scope or
Relevant files, for example a fix to the local dev scripts found while verifying a frontend plan.
Raise each one as a numbered decision in Step 7, with these options and a recommendation:

- A: a **Future to-do** in this plan.
- B: a task in **another plan** that owns that code (name it), or a new plan via
  `/plan-spinoff`.
- C: a task in **this plan**, which widens its scope.

Don't write it anywhere until the user picks.

## Step 4: Add the tasks

Prioritize, place and number the tasks by the plan conventions' Task priority and placement rule
if the project has one. Otherwise use this rule:

- **Priority.** High for research, mockups and migrations, since they're unknowns that can change
  the tasks after them (a migration that drops old tables or columns, or a backfill, is Medium).
  Low when optional, meaning the plan's main objective doesn't need it. Medium otherwise. Highest (the user said
  it comes first, or the user or another plan is stuck until it's done) and Lowest (an idea kept so it isn't lost)
  are rare. Leave a priority that the user set.
- **Placement.** New tasks go in a new phase at the end, unless an open task, merge or rollout
  step needs them first. When an open task needs them, put them in an inserted phase right before
  the first phase with an open task that needs them; their Brief comments name that task
  (`Before 3.1`), and that task's Brief comments get `Waits on 2B.1`. When only a merge or rollout
  step that isn't in the Task List needs them, they go in the new phase at the end with
  `Before merge` or `Before rollout` in their Brief comments. Step 6 checks the order.
- **Numbering.** Never renumber existing phases or tasks. An inserted phase gets a label that
  sorts between its neighbours: after Phase 2 it's 2B (tasks 2B.1, 2B.2), the next after that is
  2C; between Phase 2 and 2B it's 2A; before Phase 1 it's Phase 0; between 2B and 2C it's 2BB.
  Between Phase 2 and 2A no label fits, so add the task to Phase 2A and order it with `Waits on`.

Use a different phase only when the user says so in the arguments ("put them in phase 3"), and
write that reason in each task's Brief comments. A phase whose tasks are all ✅ or ⏩ can't take
new tasks: place them by the rule instead, and say why the phase they named couldn't take them.

If a phase that was itself added for new tasks already sits where the rule puts a task, and it
still has open tasks, add the task to it instead of making another.

**In a project that uses gad**, make the phase (`gad phases create`), then send all its tasks in one `gad tasks create
<plan>:<phase>`, as `### <title>` with **Priority**, **Waits on**, **Blocks** (the open tasks that need it), **Brief comments** and the
Task Breakdown fields below. gad numbers them, and writes the rows, the `Waits on` of the others and `## Blockers`. Then add the Work Log
entries with `gad notes create`, and the spec changes' comments with `gad tasks update`. Run each with `--dry-run` first
(the tasks' once their phase exists), and fix what it refuses or warns of. A Future to-do is a gad to-do: `gad tasks create
'{"kind": "todo", "plan_id": "<plan>", "title": "…"}'`. What each part says is the same:

1. **Task List.** Add a phase header where the rule puts it: after the last row with the next
   phase number (`**Phase 4: …**`, tasks `4.1`, `4.2`), or as an inserted phase labelled by the
   Numbering rule (`**Phase 2B: …**`, tasks `2B.1`, `2B.2`). Name the phase for what the tasks
   do, not where they came from (`**Phase 4: Popularity ranking and fetch retries**`, not
   `**Phase 4: Follow-ups**`). Number the tasks in the order they should be done. Each row gets
   status `⬜ TODO`, its priority by the rule, and a brief comment saying why it was added:
   `New: the suggestions fetch timed out under load`, or `Spec change to Task 2.1 (suggestions
   endpoint): rank by popularity, not alphabetically`. A task in an inserted phase also names the
   task it must precede (`Before 3.1`), and that task's Brief comments get
   `Waits on <new task ID>`. Keep the table's columns aligned and its header format unchanged.
   Don't renumber or reorder existing tasks.
2. **Task Breakdown.** Add a `### Task 4.1 — <title>` entry for each, in Task List order, with
   **Design**, **Relevant files**, **Unknowns / risks** and **Verification**. Write the spec
   as the conversation settled it, so a fresh session can implement it without this
   conversation. For a spec change, say what it replaces: "Task 2.1's Design sorts suggestions
   alphabetically; this ranks them by search count and breaks ties alphabetically." Verification
   is required, because the plan's Task Update Workflow won't mark a task ✅ without it. If a
   Design runs past about 30 lines, move it to `plans/tasks/<plan-stem>-task-4.1-<topic>.md` and
   link it.
3. **Work Log.** Add a `### Task 4.1` entry for each with today's date and where it came from:
   "Added by /update-tasks on 2026-11-17: proposed after the suggestions fetch failed with
   `504 Gateway Timeout` in the load test."
4. **Spec changes: link the old task.** Append `Spec changed: see Task 4.2` to the existing
   task's Brief comments. Don't change its status, its Design or its Verification; ask the user
   first (Step 7 offers it).
5. **Future to-dos.** Add each deferred item as a `- [ ]` checklist item with a one-line reason.

## Step 5: Re-read what you wrote

Re-read the edited Task List and the new Breakdown entries (with gad, what `gad tasks get … --markdown` prints). Check that every new ID in the
Task List has a Breakdown and a Work Log entry, that no existing row changed apart from Step
4.4's comment and any `Waits on` the rule added, and that the table still renders (same column
count on every row).

## Step 6: Check the implementation and rollout order

Check whether each new task can really be done where it landed, in both the order of the work
and the order it ships. For each new task, ask:

- **Does an open task need it first?** For example a database migration or an API field that an
  earlier task's code reads, a fix to code an earlier task builds on, or a helper an earlier task
  calls.
- **Does it change a task that's in progress or done?** A spec change to a ⌛ task means work
  under way follows the old spec. A spec change to a ✅ task means shipped code needs rework.
- **Must it ship before a rollout step?** A production deploy, a release, an infrastructure
  change, a backfill run or a feature-flag flip earlier in the plan might ship without it.
  Expand/contract migrations need their steps in order across deploys.
- **Does it need a task that doesn't exist?** Something outside this plan, another plan's task,
  or a decision nobody has made.
- **Are the new tasks in the right order among themselves?**

If every new task can run where it landed, say so in one line in the report. Otherwise, raise
each problem as a numbered decision: a highlighted question label, then Background, Options,
Recommendation, Affects (the full form in "Questions and actions" of `plan-conventions.md`). When a decision goes in the plan, it's a question under `## Blockers`:
write it as "Questions and actions" in `/plan-create`'s `plan-conventions.md` says. Typical options:

- A: move the new task right before the dependent task's phase, into an inserted phase labelled
  by the Numbering rule (Phase 3B before Phase 4), so it runs first, and name the task it
  precedes in its Brief comments (`Before 4.1`), and add `Waits on <new task ID>` to that task's.
- B: keep it where it is, and mark the task that depends on it 🚫 Blocked, citing it.
- C: fold the change into the existing task (rewrite its Design and Verification).

Don't move a task or change an existing one until the user picks.

## Step 7: Report

Format labels in inline code and tables with aligned columns. Open with these lines:

- `Plan:` the full path.
- `Status:` how many candidates you found and what happened to them: "Added 2 tasks as Phase 4
  (popularity ranking and fetch retries); 1 was already covered by Task 2.2 (debounce the input);
  2 not tracked (one-off fixes); 1 out of scope, needs your call."
- `Needs from you:` the out-of-scope decisions from Step 3 and the sequencing decisions from
  Step 6, or "nothing; your choices are at the end".

Then one table, every candidate a row, including the ones you didn't track (invented example):

| Candidate                             | Outcome                                      | Task ID | Task name                 |
|---------------------------------------|----------------------------------------------|---------|---------------------------|
| Retry the suggestions fetch on 504    | Added                                        | 4.1     | Retry timed-out fetches   |
| Rank suggestions by popularity        | Spec change to 2.1                           | 4.2     | Popularity ranking        |
| Debounce the input                    | Already covered                              | 2.2     | Debounce the input        |
| Show recent searches                  | Future to-do                                 | —       | —                         |
| Log in again                          | Not tracked: one-off, the session expired    | —       | —                         |
| Restart the dev server                | Not tracked: expected after a config change  | —       | —                         |
| Stop `.env` losing `SEARCH_API_URL`   | Out of scope: dev scripts; see decision 1    | —       | —                         |

Then the decisions (out of scope first, then sequencing), if any, and end with Your Choices,
for example:

- `Scope` (only with out-of-scope candidates): one option per decision.
- `Sequencing` (only with Step 6 findings): one option per decision.
- `Amend`: rewrite an existing task in place instead of the new one, for a spec change to a task
  that hasn't started.
- `Implementation`: start the first new task.

**In a project that uses gad, the plan is changed at once**, since it's under way and other agents read it. Don't ask first
for the rows this skill adds. In `Status:`, say that they're in gad, and that `gad changes undo <change-id>` takes them back.
A decision that's still open is filed as a question that holds up the tasks it's about.

**Without gad**, commit the change once it's settled, without asking. Follow the project's commit style, with the plan name and what changed in the message, and give the short
SHA in `Status:`. If the project says not to commit without asking, leave the change uncommitted
and say so in `Status:` instead. A later `Amend` or decision answer is a new commit, never a git amend or rebase. With gad
there's nothing to commit, unless the project still keeps a file of each plan ("When the plan also has a file" in the conventions).

## Rules

- **Add, don't rewrite.** Existing tasks keep their numbers, statuses, Designs and Work Log
  entries. The only changes to an existing task without asking are Step 4.4's comment and a
  `Waits on` from the placement rule.
- **Name tasks with ID and short name**, copied from the Task List: "Task 2.1 (suggestions
  endpoint)".
- **Don't invent work.** Record what the conversation proposed, not what you think the plan
  ought to have. If you see a gap, list it in the report and ask. A root-cause follow-up to a
  problem hit in this conversation isn't invented: working around it proposed it.
- **A Work Log line isn't tracking.** Only Task List rows and Future to-dos count. A problem
  written up in the Work Log is history; the next session works from the Task List and won't
  pick it up.
- **Stay faithful to the conversation's spec.** If you're not sure what the user settled on,
  ask rather than writing your best guess into a Design.
- **Never put secrets or a real user's text** in the plan; paraphrase.
