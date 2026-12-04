# Plan conventions

Reference for `/plan-create` (`SKILL.md` in this directory): the rules a plan is written by. The
template in `SKILL.md` carries the parts a plan needs to stay self-describing; this file holds the
fuller rules behind them. If the project has its own plan conventions (check AGENTS.md, CLAUDE.md,
or `plans/AGENTS.md`), they win where they differ.

## Filename and sections

A plan lives directly in the project's plans directory (`plans/` by default) as
`YYYY-MM-DD-feature-name.md`, dated when the plan was created.

A plan has these sections: an objective and header (**Created**, **Origin**, **Related Plans**),
**Task Update Workflow**, **Task List**, **Artifacts** (the plan's files and web pages),
**Project Background**, **Task Breakdown**, **Work Log**,
**Additional Notes**, **Future to-dos**, and last the two appendix tables, **Blockers** (what each
task waits on) and **Links** (origin, related plans, where a skipped task's work went). The
appendices keep their header rows when empty; gad refuses a plan without them.

Every plan **embeds its own maintenance rules** (the `## Task Update Workflow` and
`## Future to-dos` blocks), so it stays self-describing after it moves to the archive, where no
project conventions are loaded.

## Status legend

| Emoji | Task meaning |
|-------|--------------|
| ⬜ | TODO: not started |
| ⌛ | In Progress: currently being worked |
| ✅ | Completed: finished **and verified** |
| ⏩ | Skipped: intentionally not done (note why), or moved to another plan (`Moved to <plan> Task N`) |
| ⏸️ | Paused: on hold by choice, or waiting out a period (a soak, a deadline, a deferred decision) |
| 🚫 | Blocked: can't start until another task, PR or outside dependency finishes |

## Task priority and placement

This is the one rule for prioritizing, placing and numbering tasks, and for choosing the next one.
`/plan-create`, `/update-tasks`, `/plan-review` and the plan's own Task Update Workflow all follow
it.

- **Priority.** Every task gets one in the Task List's Priority column:
  - **High**: research, mockups and migrations. They're unknowns that can change the tasks after
    them.
    - **Research** is a task whose output is an answer or decision that affects another task in
      this plan. A question that affects no task in this plan is an **exploration**, and is Low.
    - A **migration** here is a sketch, a migration that adds tables, columns or indexes, or the
      expand step of a change. A step that drops old tables or columns runs after the deploy that
      stops using them (expand/contract), so it's Medium, and so is a backfill.
  - **Low**: optional, meaning the plan's main objective doesn't need it.
  - **Medium**: every other task.
- **Choosing the next task.**
  1. Finish a ⌛ In Progress task first, unless it's waiting on something.
  2. Then take the open tasks by priority: High first, from any phase, then Medium, then Low.
     Within a priority, take the one highest in the Task List.
  3. Skip a task that's ⏸️ Paused or 🚫 Blocked, or that's waiting on something: another open task,
     the user, a review or a date. Its Brief comments say what (`Waits on 6.4`, `Waits on user:
     review`, `Waits on 2026-11-24`), and each has an open row in `## Blockers`.
- **Placement.**
  - In a new plan, the High tasks go in Phase 1.
  - In a plan under way, a new task goes in a new phase at the end, unless an open task, merge or
    rollout step needs it done first (research, mockups and migrations always do).
  - When an open task needs it, put it in a new phase right before the first phase with an open
    task that needs it. Its Brief comments name that task (`Before 3.1`), and that task's Brief
    comments name the new one (`Waits on 2B.1`, with a `## Blockers` row), since priority, not
    phase, decides the order.
  - When only a merge or rollout step that isn't in the Task List needs it, it goes in the new
    phase at the end, with `Before merge` or `Before rollout` in its Brief comments.
  - If a phase that was itself added for new tasks already sits at that spot and still has open
    tasks, add the task to it instead of making another.
  - Place a task anywhere else only when the user says so, and write the reason in its Brief
    comments. Never add a task to a phase whose tasks are all ✅ or ⏩.
- **Numbering.** Hierarchical numbers (1.1, 1.2, 2.1) keep tasks easy to cite ("do 1.1–1.3, skip
  1.4"). Never renumber existing phases or tasks. Give an inserted phase a label that sorts
  between its neighbours: after Phase 2 it's Phase 2B (tasks 2B.1, 2B.2), and the next one after
  that is 2C; between Phase 2 and 2B it's 2A; before Phase 1 it's Phase 0. Between two lettered
  phases, add a letter: between 2B and 2C it's 2BB, which leaves 2BA free. Between Phase 2 and 2A
  no label fits, so add the task to Phase 2A and order it with `Waits on` (and its `## Blockers`
  row).

## Decisions

A **decision** is a question for the user: a choice, an approval, or something only they can do. It's a
row of the Task List, so it has a number, other tasks can wait on it, and it's still there when the
conversation is gone. **Write it into the plan before you ask it.** `/plan-create` and `/move-on` follow these rules
when they write one.

- **What to file.** Every choice you're asking the user to make, and every action of theirs that an open
  task waits on. Not small gaps (those get a default, noted in the Work Log), and not routine offers
  such as "shall I commit?". Never file a question twice: if the plan has it, improve that row.
- **Title.** The question itself, on one line: `**Decision:** Keep the old URLs?`
- **Design.** The whole question, for a reader who can't see the conversation, in the format below, not
  squeezed into one line. No secrets or private data, since the plan is stored in gad and shown on its page. No headings, and no line
  that starts with a bold label (`**Options:**`): gad would take it for another Task Breakdown field, so
  `gad tasks create` and `update` refuse it.

  ```markdown
  <Background, in a few sentences. Name every task and term in full.>

  - A: <option>. <What it means.> Cost: <what it costs or risks>
  - B: <option>. <What it means.> Cost: <what it costs or risks>

  Example: <a concrete situation, in a sentence>

  - A: <what happens then>
  - B: <what happens then>

  Recommendation: <which, and why>

  Can it be undone: <what changing your mind later would cost>

  See also: <headings in this plan that explain more, split by ";">
  ```

  Keep the labels as they are, each starting its own line: the Blockers tab of `gad serve` shows each part
  in its own place, with the options to pick from. `Example:` and `See also:` are optional. Use the first
  when the options are hard to picture, and the second when the plan has background the question relies on
  (`See also: Project Background`). `gad` warns when an open decision isn't in this format, and saves it
  anyway: fix the Design when you see that.

  For an approval, name the file to review; the options are
  `- Approve: <what happens then>` and `- Request changes: <what happens then>`. For an
  action, say why it needs the user and give the exact steps, with no recommendation. What to look at goes
  in **Relevant files**, or is an artifact of the decision: `gad` warns when an approval that can be answered
  has neither.
- **Priority.** High, as research is: its answer affects other tasks.
- **What it holds up.** Every task that can't be done, or might have to be redone, without the answer, and
  no others. That includes the task you're working on: it gets a `## Blockers` row and shows as 🚫 until
  the answer comes. Other tasks that only wait on that task don't need a row of their own.
- **Brief comments.** Empty until the question is answered. What waits on what goes in `## Blockers`, not
  here or in the waiting task's comments.
- **Placement.** This replaces the placement rule above for decisions.
  - **Right after the task you're working on**, in its phase: after 2.1 it's 2.1B, then 2.1C and 2.1D.
    After a lettered task, use the next free letter (after 2.1B, 2.1C), or add one if that's taken
    (2.1BB).
  - **Somewhere better, when there is one.** If it only holds up tasks in a later phase, put it just
    before the first of them: before 3.2 it's 3.1B, and before 3.1 it's 3.0. With no task in progress, put
    it just before the first task it holds up.
  - In a new plan nothing is numbered yet, so it takes the next ordinary number, just before the first
    task it holds up.
- **Answer.** The user's answer goes in Brief comments, on one line and in words, not just a letter. Add
  nothing they didn't say. Then mark the decision ✅, which frees the tasks it held up. Never answer one
  yourself, and don't go ahead on a guess, even when it's easy to undo.
- **Sent back.** Comments that start with `Clarify:` or `Request changes:` aren't an answer. The user wants
  the question rewritten, or the thing under review changed, first. The decision stays ⬜, what it holds up
  stays 🚫, and `gad tasks next` offers it as work. Do what the comments ask: for `Clarify:`, rewrite the
  Design so that it answers what they asked, for someone who hasn't seen the code. For `Request changes:`,
  make the changes. Then say in the Work Log what changed, and empty the comments, which puts the question
  back to the user. Don't mark it ✅. One that's 🚫 can be sent back too: rework it now, and leave it 🚫. The user can also have `gad serve` rewrite a `Clarify:` one, so read it
  again just before you save, and leave it alone if its comments are empty by then.
- **From a review.** An agent that `gad serve` started may file a decision right after one that the user
  answered (1.5B after 1.5), about something the answer left open. Treat it like any other.

In markdown, a decision is a row, its Task Breakdown entry, and a `## Blockers` row for each task it holds
up:

```markdown
| 2.1B | **Decision:** Keep the old URLs? | ⬜ TODO | High | |

### Task 2.1B — Keep the old URLs?

**Design**: The pages move to new addresses in Task 2.2 (move the pages). …

| 2.2 | 2.1B | task | | open |
```

In a project that uses gad, a plan that's already stored can take all of it in one call. Push the file
first (`gad sync push <file>`), and pull the plan after (`gad sync pull <plan>`):

```sh
jq -n --arg phase "2026-12-01-demo:2" --arg title "Keep the old URLs?" --rawfile design "<file>" \
  '{tasks: [{kind: "decision", phase_id: $phase, slug: "2.1B", title: $title, priority: "high",
             design: $design, relevant_files: "src/routes.ts", blocks: ["2.2", "2.3"]}]}' |
  gad tasks create
```

More questions, and any new tasks they hold up, go in the same call as more items in `tasks`. `blocks` can
name a task that the same call adds, by its `slug`. To answer one:

```sh
jq -n --arg answer "Keep them, as redirects" '{status: "completed", comments: $answer}' |
  gad tasks update 2026-12-01-demo:2.1B
```

To put one back to the user after they sent it back, once it's reworked, send the `updated_at` from when you last
read it (the output of `gad tasks next`, `get` and `update` has it):

```sh
jq -n --rawfile design "<file>" --arg at "<updated_at>" '{design: $design, comments: null, updated_at: $at}' |
  gad tasks update 2026-12-01-demo:2.1B
```

It fails, changing nothing, if the user wrote or answered something in the meantime. Then read the decision
again: rework it for the new comment, or leave it if it's answered now.

## Stopping for the user

The Task Update Workflow tells the agent to work through the plan without asking, and to stop
only when the next task is blocked or needs a decision or action only the user can take. If the
project's AGENTS.md or CLAUDE.md lists those, use its list. Otherwise they are: a product or UX
choice with no approved mockup, real spend, a push, merge or deploy, production access, an
infrastructure change, and anything destructive or hard to reverse. Small gaps in a task's spec
get a sensible default, noted in the Work Log.

## Plans in gad: draft, ready for next, push

In a project that uses gad (a `gad` binary on PATH or in the repo, a `gad.db`, or a
`.config/gad/config.toml`), SQLite is the
plan's source of truth and the markdown file is the agent's scratchpad. A lifecycle skill
(`/plan-create`, `/update-tasks`, `/plan-spinoff`, `/plan-consolidate`, `/plan-complete`) drafts its
changes in the plan's markdown and stores them in gad only once the user says the draft is ready for
next. Use `bin/gad` when gad isn't on PATH. If neither runs, ask the user where the binary is (or to
build it, for example with `make gad`); don't skip the push. Use the database gad picks from where
it runs (`gad config show` names it): don't pass `--db` or set `GAD_DB` to another checkout's
database, and don't ask which one to use, unless the project's AGENTS.md or CLAUDE.md says so.

1. **Draft in markdown.** Write and edit the plan file as the skill describes. Don't push and
   don't commit it yet. Until then, the draft is an uncommitted file, which
   `/plans-clean` treats as active.
2. **Ask if it's ready for next.** Run `gad sync push <plan> --dry-run` and show the user:
   - **Shape**: the phases, and the tasks grouped as closed (✅ ⏩), in progress (⌛ ⏸️ 🚫) and open
     (⬜), with what this run added, changed or removed marked, plus the open questions.
   - **What gad will change**: the dry run's created, updated and deleted counts, each row it
     will delete, and any conflict it reports (with how you'll settle it, as in step 4).
   - **Your choices**: Ready for next, or Revise (say what to change).

   "Ready for next" means the draft's shape is right: its closed, in-progress and open items. Open
   questions and unresolved tasks don't stop it being ready for next; they're stored as they are. On
   Revise, edit the draft and ask again. When one skill run drafts several plans (a spinoff and its
   sources, a consolidation, a /plan-create run by another skill), ask once for all of them.
3. **Push when it's ready for next.** Run `gad sync push <plan>` for each file, then commit the
   files as gad rewrote them (with an ID comment on each row; their hidden `.<slug>.gad.json` and
   `.<slug>.gad.base.json` are gitignored). Fix what push reports and push again: warnings name
   lines whose text gad ignores, and exit 4 means `## Blockers` or `## Links` is missing (stderr has
   a draft of both).
4. **Reconcile conflicts yourself.** A conflict (exit 1, nothing saved) is a field the draft and
   SQLite both changed since the base. Settle each one:
   - **Keep the draft's value** when the change is part of what the user marked ready for next (a
     task this run added, renamed, reprioritized, moved, skipped or closed).
   - **Keep SQLite's value** when the draft's difference isn't part of that change: a
     stale value carried in the file, an incidental edit, or, in a file with no base, a row or
     field the run didn't touch. Edit the file to SQLite's value (stderr shows both).
   - **Ask the user** only when both sides changed the same field on purpose to different values
     (another session moved the task while this run reworked it). Name both values and say which
     you recommend.

   Then run `gad sync push <plan> --resolve=file --dry-run`, check that it saves what you chose,
   and push with `--resolve=file`. Report each conflict and the value you kept. SQLite's losing
   values stay in its change history (`gad changes list <plan>`).

   Known limitation: pushing a plan file whose title has no version (one last pushed by an older gad) from
   a fresh clone or a new worktree, or one from another database, is noisy: every difference from SQLite
   (tasks another session moved, log entries it added) is a conflict, even when this run changed
   one row. Expect the list, settle it by the rules above,
   and report it; it's not a sign that something went wrong.

Work on a plan already marked ready for next doesn't wait to be asked: the Task Update Workflow's
status changes and Work Log entries push right away (`gad sync push <plan>` after each update), and
a conflict there is settled as in step 4. Without gad, skip all of this: the skills commit the plan
file as they write it.

## Moving tasks between plans in gad

In a project that uses gad, `gad tasks move` moves an existing task to another plan. Don't copy its
row by hand. In one change it copies the task's title, status, priority and four Task Breakdown
fields into the target phase, marks the original ⏩ with a `replaced_by` link (rendered `Moved to
<plan>:<n>`), carries its open blockers, makes every blocker that waited on the original wait on the
copy, and adds a Work Log entry to both plans. It refuses ✅ and ⏩ tasks. The order is:

1. **Draft** the new plan with its phases, context and new tasks, but **without rows for the moved
   tasks** (a phase may be empty), and the sources' Related Plans
   (a `## Links` row) and Work Log edits. Leave the
   sources' moved rows as they are. New tasks take numbers the moved ones won't use.
2. **Ask if it's ready for next**, as above, with a table of the moves beside the dry runs: source
   ID, short name, new ID, status and what it waits on.
3. **Push** the new plan, then each source.
4. **Move**, in one body, giving each copy's number. Check it with `--dry-run` first:
   ```bash
   gad tasks move <<'JSON'
   {"tasks": [{"id": "<source-slug>:3.2", "phase_id": "<new-slug>:1", "slug": "1.1"},
              {"id": "<source-slug>:3.4", "phase_id": "<new-slug>:1", "slug": "1.2"}]}
   JSON
   ```
5. **Pull** every plan it changed: the new plan, the sources, and any other plan stderr names as
   having repointed blockers (`gad sync pull <plan>`).
6. **Finish in markdown and push again**: the copy's Brief comment is only `Moved from
   <plan>:<n>`, so add back what the original's said that still matters; copy a free-text Task
   Breakdown entry, which stays with the original (the move warns); update task numbers inside the
   copied text; add blockers between new and moved tasks; and link the files and web pages the moved
   tasks need to the new plan ("Linking files and web pages in gad", below). Then commit.

## Work Log discipline

- Append an entry, keyed by task number, each time a task's status changes.
- **A fix that fails and gets reverted goes in as a named non-fix** ("Tried X: reverted, does not
  work, do not retry"), not silently discarded. Repeating a fix that already failed is the
  clearest sign of an agent not tracking its own history.
- **When resuming a plan, re-read the Task List and Work Log in full before acting.** A prior
  session may have removed, merged or renumbered tasks.

## Plan artifacts

The plan stays the single entry point. When a section outgrows the plan, or an artifact isn't prose
that belongs in it, move the detail to the matching folder under the plans directory. Only plans
(and a conventions file such as `AGENTS.md`) sit directly in `plans/`.

| Folder            | Overflow from       | Holds                                                       | Suffix                                                             |
|-------------------|---------------------|-------------------------------------------------------------|--------------------------------------------------------------------|
| `plans/research/` | Project Background  | Research write-ups, comparisons, evidence gathered up front | `-research-<topic>`                                                |
| `plans/tasks/`    | Task Breakdown      | Long task designs, decision records, manual playbooks       | `-task-<number>-<topic>`, `-decision-<topic>`, `-playbook-<topic>` |
| `plans/logs/`     | Work Log            | Long execution logs, run logs, captured command output      | `-log-<topic>`, or a skill's fixed suffix (`-run`)                 |
| `plans/notes/`    | Additional Notes    | Findings and evidence surfaced during the work              | `-notes-<topic>`                                                   |
| `plans/todos/`    | Future to-dos       | Deferred work too long for a checklist item                 | `-todos-<topic>`                                                   |
| `plans/mocks/`    | Task Breakdown (UI) | HTML mockups of UI changes                                  | `-mock-<topic>`                                                    |

**A mockup of a UI change is a standalone HTML page** in `plans/mocks/`: one page per surface, with static sample
data, openable in a browser. Link it from the task it's for.

### Naming

An artifact's filename starts with its plan's **exact filename stem**, the plan's filename without
`.md`, including the plan's date. Don't substitute the artifact's own date or shorten the name.
Then add the suffix from the table.

For the plan `plans/2026-11-03-search-autocomplete.md`:

```text
plans/research/2026-11-03-search-autocomplete-research-suggestion-sources.md
plans/tasks/2026-11-03-search-autocomplete-task-2.1-suggest-endpoint.md
plans/tasks/2026-11-03-search-autocomplete-decision-debounce-interval.md
plans/tasks/2026-11-03-search-autocomplete-playbook-flag-rollout.md
plans/logs/2026-11-03-search-autocomplete-log-load-test.md
plans/mocks/2026-11-03-search-autocomplete-mock-dropdown.html
```

This makes everything for one plan findable with `ls plans/*/2026-11-03-search-autocomplete-*`.

- **No plan yet**: pick the plan's filename stem first, and create the plan under that stem.
- **No plan at all** (for example a skill's run log): use `YYYY-MM-DD-<topic>-<suffix>`, dated when
  the artifact was created.

### Linking files and web pages in gad

In a project that uses gad, link each file to the plan as soon as you write it, and each web page that
matters to it too (a Claude artifact, a design, a PR). Name the tasks it matters to, or leave `task_ids`
out when it's for the whole plan. Push the plan first, so gad has the tasks you name:

```bash
gad artifacts create '{"plan_id": "<plan>", "title": "What two worktrees do", "target": "notes/<file>", "task_ids": ["1.1", "1.2"]}'
gad artifacts create '{"plan_id": "<plan>", "title": "Dropdown mockup", "target": "mocks/<file>.html", "kind": "mock", "task_ids": ["2.1"]}'
gad sync pull <plan>
```

- **gad gives the label** (Note 1, Mock 2). The pull adds a row to `## Artifacts` and the short links to
  the end of those tasks' Brief comments. Don't type either by hand. To change a title, target or tasks,
  edit the row and push, or use `gad artifacts update`.
- **The target is relative to the plan's file** (`notes/x.md`, not `plans/notes/x.md`), so it still works
  in the archive if the file keeps its folder.
- **When you rename a file**, change its row's target too. When tasks move to another plan, link the files
  they need to that plan as well: a file can belong to several.
- **A push warns about files no plan links.** Research each one: read it, find its plan and tasks, and link
  it. Only notes and research may belong to no plan. If none fits, put `gad:no-plan` in the file's first
  five lines (`<!-- gad:no-plan -->`). Ask the user before you delete one.

### Discipline

- **Link every artifact from the matching plan section** with a one-line summary of what it says.
  In a project that uses gad, link it with `gad artifacts create` too (above): a file that isn't is an
  orphan, even when the plan's text mentions it.
- **Keep the outcome in the plan.** A task's status, the decision taken and any error that changed
  the approach stay in the plan; the artifact holds the supporting detail.
- **Record decisions when they're made**: what was chosen, the alternatives and why.
- **Write playbooks so a human can run them**: exact commands, the target environment, expected
  output, and how to stop or roll back. A playbook that outlives its plan moves to the project's
  docs or becomes a skill.
- **Put documentation you write during a plan in `plans/notes/` by default.** Only the few notes
  that stay useful long after the plan closes belong in the project's docs.
- **Never store secrets** in an artifact. Check captured output before saving it.
- **Give each folder a `.gitkeep`** so git keeps it when empty.

## Plan size

Keep a plan under about 100 KB, so an agent can read it whole. Some projects enforce a limit like
this with a pre-commit check; never get around one with `--no-verify` or by moving the plan to Git
LFS. Moving long Work Log entries or task designs into `plans/logs/` and `plans/tasks/` helps, but
a plan that keeps growing needs a replacement made with `/plan-spinoff replace`.
