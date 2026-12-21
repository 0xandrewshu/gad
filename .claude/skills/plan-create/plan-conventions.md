# Plan conventions

Reference for `/plan-create` (`SKILL.md` in this directory): the rules a plan is written by. The
template in `SKILL.md` carries the parts a plan needs to stay self-describing; this file holds the
fuller rules behind them. If the project has its own plan conventions (check AGENTS.md, CLAUDE.md,
or `plans/AGENTS.md`), they win where they differ.

## Filename and sections

A plan lives directly in the project's plans directory (`plans/` by default) as
`YYYY-MM-DD-feature-name.md`, dated when the plan was created. In a project that uses gad it has no file
("Plans in gad"): that name, without `.md`, is its slug in gad.

A plan has these sections: an objective and header (**Created**, **Origin**, **Related Plans**),
**Task Update Workflow**, **Agent Instructions**, **Task List**, **Artifacts** (the plan's files and web pages),
**Project Background**, **Task Breakdown**, **Work Log**,
**Future to-dos**, and last the two appendices, **Blockers** (what each
task waits on, and the questions and actions for the user) and **Links** (origin, related plans, where a skipped task's work went). The
appendices keep their header rows when empty; gad refuses a plan without them.

Every plan **embeds its own maintenance rules** (the `## Task Update Workflow` and
`## Future to-dos` blocks), so it stays self-describing after it moves to the archive, where no
project conventions are loaded. In gad, the Task Update Workflow isn't part of the plan's text: gad writes it, the same in
every plan. A rule for one plan goes in its **Agent Instructions** (in gad, `gad notes create <plan>` with
`## Agent Instructions` first and `--user-asked "<their words>"`, which gad requires of an agent), only when the user
asks for one, and in their words: agents follow what's there, and it never approves what only the user can. A plan has no notes section: notes are
artifacts ("Notes", under Plan artifacts).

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
  - **Highest**: rare. The user said it comes first, or work in another plan, or the user, is stuck until it's
    done. Never for a task that's only important: that's High or Medium.
  - **High**: research, mockups and migrations. They're unknowns that can change the tasks after
    them.
    - **Research** is a task whose output is an answer or decision that affects another task in
      this plan. A question that affects no task in this plan is an **exploration**, and is Low.
    - A **migration** here is a sketch, a migration that adds tables, columns or indexes, or the
      expand step of a change. A step that drops old tables or columns runs after the deploy that
      stops using them (expand/contract), so it's Medium, and so is a backfill.
  - **Low**: optional, meaning the plan's main objective doesn't need it.
  - **Lowest**: an idea kept so it isn't lost, done only if everything else is.
  - **Medium**: every other task.
  - **One the user set stays.** The user changes priorities too. Don't put one back to what this rule says: ask
    first, when it seems wrong.
- **Choosing the next task.**
  1. Finish a ⌛ In Progress task first, unless it's waiting on something or another agent has it.
  2. Then take the open tasks by priority: Highest first, from any phase, then High, Medium, Low and Lowest.
     Within a priority, take the one highest in the Task List.
  3. Skip a task that's ⏸️ Paused or 🚫 Blocked, or that's waiting on something: another open task,
     the user, a review or a date. Its Brief comments say what (`Waits on 6.4`, `Waits on B1`,
     `Waits on 2026-11-24`), and each is open in `## Blockers`.
- **Placement.**
  - In a new plan, the Highest and High tasks go in Phase 1.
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

## Starting and finishing, in a project that uses gad

Several agents may work on one plan. The rules are in what these commands print, so follow that:

```sh
gad tasks next <plan>                     # what to work on
gad tasks start <plan>:2.1                # before any work: puts it in progress, prints the task and the steps
gad tasks finish <plan>:2.1 --log "…"     # once it's checked and committed: completes it, prints the next task
gad runs start <plan>:B1                  # before you rework a question that the user sent back
```

- **A start is refused, and says to leave it:** another agent started at most 5 minutes ago. Take what `gad tasks next <plan>`
  gives, which passes over what others have.
- **It's refused, and says to ask:** another agent started longer ago and hasn't finished. It may have stopped, or still be at
  work. Stop, tell the user who has it, where and since when, and ask if you should take it over. Pass `--take-over`
  only once they said so.
- **You're told to continue a task that another session started** (a handoff, or the user names it): that's the user
  saying so, so pass `--take-over`.
- **There's nothing to unassign.** It's finished when the task is no longer ⌛, or the question has changed.

## Questions and actions

What only the user can settle is a blocker of its own, with a number (B1, B2) that never changes. It's an entry
under `## Blockers`, not a row of the Task List. So tasks can wait on it, and it's still there when the
conversation is gone. There are two kinds:

- A **question** (kind `user_question`) is a choice or an approval. The user answers it.
- An **action** (kind `user_action`) is something only they can do, such as a merge, a release or a login. The
  user does it, and says how it went.

**Write it into the plan before you ask it.** `/plan-create` and `/move-on` follow these rules
when they write one.

- **What to file.** Every choice you're asking the user to make, and every action of theirs that an open
  task waits on. Not small gaps (those get a default, noted in the Work Log), and not routine offers
  such as "shall I commit?". Never file one twice: if the plan has it, improve that entry.
- **Title.** The question itself, on one line: `Keep the old URLs?` For an action, what to do: `Cut the
  release and install it`.
- **Body.** The whole question, for a reader who can't see the conversation, in the format below, not
  squeezed into one line. No secrets or private data, since the plan is stored in gad and shown on its page. No headings, and no line
  that starts with a bold label (`**Options:**`): write the labels plain, as below. gad refuses a heading or a
  `**Relevant files**:` line in a body, since the entry's text would end there.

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

  One decision in each question, its options lettered A, B, C in order. After a bullet list in the background, write a
  line of text before the options, or markdown joins the two lists and the page shows no options.

  Keep the labels as they are, each starting its own line: the Blockers tab of `gad serve` shows each part
  in its own place, with the options to pick from. `Example:` and `See also:` are optional. Use the first
  when the options are hard to picture, and the second when the plan has background the question relies on
  (`See also: Project Background`). `gad` refuses a new one from an agent when the user couldn't
  answer it as it's written, and says how to write it. What may be fine only gets a warning.

  For an approval, name the file to review; the options are
  `- Approve: <what happens then>` and `- Request changes: <what happens then>`. For an
  action, say why it needs the user and give the exact steps, with no options or recommendation. What to look at goes
  in **Relevant files**, or is an artifact of the question: `gad` refuses an approval that can be answered and
  has neither. Save the artifact first.
- **What it holds up.** Every task that can't be done, or might have to be redone, without the answer, and
  no others. That includes the task you're working on: it shows as 🚫 until the answer comes. Other tasks
  that only wait on that task aren't named.
- **What it waits on.** Only what has to be done before the user can answer or act, such as the mockup they
  approve: tasks, or other questions and actions. Until then it isn't their turn. Leave it out otherwise.
- **Try it first.** The words can't be changed once it's filed. `gad blockers create --dry-run` gives the same refusals and
  warnings, and saves nothing: put right what it says, then file it.
- **Reviewed first.** With a `gad serve` running, gad has a second agent read a new one before the user sees it, and may
  reword it once; its Conversation and `gad changes list` say so. gad prints that when you file it, and until it's done
  its `status` is `not_ready` and its `step` `checking`, 10 minutes at most. Don't wait for it, and don't file it again.
  Tell the user that it's being reviewed, not that it's waiting for them, and read it again (`gad blockers get
  <plan>:B1`) before you quote it.
- **Number.** gad gives it, so leave it out of a new entry. Without gad, use the plan's next free B number. Some
  older questions have a task's number (1.2), and keep it.
- **Answer.** The user's answer goes in its **State**, on one line and in words, not just a letter: `resolved
  2026-12-04: A: Keep them, as redirects`. In gad that's its `outcome`. Add nothing they didn't say. Never answer
  one yourself, and don't go ahead on a guess, even when it's easy to undo.
- **Review.** A reply doesn't close it: only a review does, and until then what it holds up stays 🚫. When the user
  answers you in the chat, record, review and close it in one call, with one line on what you checked:
  `{"outcome": "A: …", "review": "…"}`. One that was answered elsewhere and is in review comes to you from
  `gad tasks next`, in `question`. Run `gad runs start <plan>:B1`, check it against the code and the plan. Close it only when
  what it was raised for is met: a question decided, or every step of an action done. Answering what they asked, or
  part of it being done, doesn't meet it. To close, send `{"review": "what you checked", "updated_at": "<as read>"}`.
  Otherwise send `{"outcome": null, "review": "what's wrong or missing", "updated_at": "<as read>"}`, which asks them
  again. If either is refused because it changed, read it again and check the new answer. A reply whose `status` is
  `ready` isn't sent yet: leave it. Without gad there's no review step: write the `resolved` State once you've checked the answer.
- **It stays as asked.** gad refuses a new title, body or kind for a question or action, from a command or a
  pushed file: what the user is asked is what the answer is judged against. When they ask about it, or you have more to
  add, write in its thread: `gad comments create '{"blocker_id": "<its id>", "body": "…"}'`.
- **No longer right.** Don't work around it. Say why in its thread, say what a new one would ask, and ask the user
  whether to replace it. Once they agree:
  `gad blockers create '{"kind": "user_question", "replaces": "<plan>:B1", "why": "…", "title": "…", "body": "…",
  "user_asked": "<their words>"}'`. The new one takes over what the old one holds up and waits on, and the old one closes
  as `Dropped: replaced by B2: …`. `user_asked` isn't needed when they sent it back with `Request changes:`
  themselves (on the page, or their own shell), or haven't replied or commented on it.
- **Not needed anymore.** Resolve it with `Dropped: <why>`, and only when the plan has changed so that nobody needs the
  answer. Once the user has replied or commented on it, ask them first, and send their words as `user_asked`; the same
  goes for taking a task out of its `holds`. gad doesn't let an agent delete one.
- **Sent back.** An outcome that starts with `Clarify:` or `Request changes:` isn't an answer. The user wants
  something explained, or the thing under review changed, first. The question stays open (`open: Clarify: …`),
  what it holds up stays 🚫, and `gad tasks next` gives it to you in `question`. Run `gad runs start <plan>:B1`
  first, and leave the question alone if that's refused ("Starting and finishing"). Then do what the outcome asks:
  - **`Clarify:`** Answer in the question's thread, where `gad tasks next` says: under the comment they sent it
    back with, `gad comments create '{"parent_id": "<its id>", "body": "…"}'`, or, when it was sent back with no
    comment (`gad blockers update`, a push), on the question itself, `{"blocker_id": "<its id>", "body": "…"}`. Write
    it for someone who hasn't seen the code. Read the thread first, and don't repeat an earlier reply. If their
    question shows that this one is no longer right, or that its own words were the problem, say so in the reply and
    ask whether to replace it. An agent that `gad serve` starts for a `Clarify:` needn't ask: it replaces a question
    whose words were unclear at once, with the reply on the new one.
  - **`Request changes:`** Make the changes to what it's about, such as a mockup. If the question itself has to change,
    replace it (**No longer right**, above), and stop there.

  Then empty the outcome, which puts the question back to the user. Don't resolve it. One that still waits on
  something can be sent back too. The user can also have `gad serve` answer a `Clarify:` one, so read it again
  just before you save, and leave it alone if its outcome is empty by then, or it was replaced (`Dropped: replaced by B2: …`).
- **From a review.** An agent that `gad serve` started may file a question about something that an answer
  left open. Treat it like any other.

In markdown, each is an entry after the table in `## Blockers`:

```markdown
### Keep the old URLs?

**Kind**: user_question
**State**: open
**Holds up**: 2.2, 2.3

The pages move to new addresses in Task 2.2 (move the pages). …

**Relevant files**: `src/routes.ts`
```

A `**Waits on**: 2.1` line goes after **Holds up**. gad gives the entry its number, and the tasks it holds up
show `Waits on B1` in their Brief comments. The table has no row for it, except in another plan, whose task waits on
it as `plan-a:B1`.

In a project that uses gad, add one to a stored plan with:

```sh
jq -n --arg title "Keep the old URLs?" --rawfile body "<file>" \
  '{kind: "user_question", title: $title, body: $body, relevant_files: "`src/routes.ts`",
    holds: ["2026-12-01-demo:2.2", "2026-12-01-demo:2.3"]}' |
  gad blockers create
```

An action is the same with `kind: "user_action"`. Several go in one call as `{"blockers": [<item>, …]}`. A new task
that one holds up is created first. To answer one, or say that an action is done:

```sh
jq -n --arg answer "A: Keep them, as redirects" --arg checked "The router can redirect" '{outcome: $answer, review: $checked}' |
  gad blockers update 2026-12-01-demo:B1
```

To put one back to the user after they sent it back, once you've done what they asked, send the `updated_at` from when
you last read it. gad refuses it without (the output of `gad tasks next`, and of `gad blockers get` and `update`, has
it):

```sh
jq -n --arg at "<updated_at>" '{outcome: null, updated_at: $at}' |
  gad blockers update 2026-12-01-demo:B1
```

It fails, changing nothing, if the user wrote or answered something in the meantime. Then read the question
again: act on the new outcome, or leave it if it's answered now.

## Stopping for the user

The Task Update Workflow tells the agent to work through the plan without asking, and to stop
only when the next task is blocked or needs a decision or action only the user can take. If the
project's AGENTS.md or CLAUDE.md lists those, use its list. Otherwise they are: a product or UX
choice with no approved mockup, real spend, a push, merge or deploy, production access, an
infrastructure change, and anything destructive or hard to reverse. Small gaps in a task's spec
get a sensible default, noted in the Work Log.

## Plans in gad

In a project that uses gad (a `gad` binary on PATH or in the repo, a `gad.db`, or a
`.config/gad/config.toml`), the plan is in gad's database. Write it there, not in a file: there's no file to edit, push or
commit. Use `bin/gad` when gad isn't on PATH. If neither runs, ask the user where the binary is (or to build it,
for example with `make gad`); don't write a file instead. Use the database gad picks from where it runs (`gad config
show` names it): don't pass `--db` or set `GAD_DB` to another checkout's database, and don't ask which one to use,
unless the project's AGENTS.md or CLAUDE.md says so. Without gad, skip this section: the skills write and commit the plan's file.

**Reading.** `gad plans list` names the plans. Read one whole with `gad plans render <plan>`, or only a part:
`--section "Work Log"`, `gad tasks get <task> --markdown`, `gad plans search <plan> "<text>"`.

**Writing.** Send markdown on stdin, from a heredoc with a quoted marker (`<<'EOF'`) so that the shell leaves it alone, or from a scratch file
outside the repo. `gad help markdown` has the format, and every command takes `--dry-run`.

| To                            | Run                                                                           |
|-------------------------------|-------------------------------------------------------------------------------|
| Store a new plan              | `gad plans create --slug YYYY-MM-DD-<name> < plan.md`                         |
| Add a phase                   | `gad phases create '{"plan_id": "<plan>", "title": "…"}'`                     |
| Add tasks to it               | `gad tasks create <plan>:<phase> < tasks.md`                                  |
| Change tasks                  | `gad tasks get <task>… --markdown`, edit, `gad tasks update < tasks.md`       |
| Add to a section              | `gad notes create <plan> < text.md`, with the section's heading first         |
| Make a note                   | `gad artifacts create` with kind `note` and its `text` ("Notes", below)       |
| Change a section              | `gad plans render <plan> --section "<title>"`, edit, `gad notes update < section.md` |
| Change a few words            | `gad plans replace <plan> '{"old": "…", "new": "…"}'`                         |
| File a question or an action  | `gad blockers create` ("Questions and actions")                               |

- **A new plan starts with a question.** It's stored at once, so that the user can read it on the page of `gad serve`,
  and it isn't started before they say so. Put this entry in its `## Blockers`, under the table:

  ```markdown
  ### Is this plan ready to start?

  **Kind**: user_question
  **State**: open
  **Holds up**: <each task that waits on no other task, including one that waits only on a question or an action, so that answering those doesn't start it before the approval>

  <The goal, the phases, and what's worth a look, in a few sentences.>

  - Approve: agents start on <the first task, with its name>.
  - Request changes: say what. An agent changes the plan and asks you again.

  **Relevant files**: this plan
  ```

  Leave it out when the user already told you to do the work as well. When they approve in the conversation, save that as the
  answer (`Approve`). When they ask for changes there, make them in gad, and leave the question open.
- **A plan that's under way is changed at once,** without asking first: statuses, log entries, new tasks, and what the user agreed
  to. Redesign a task in the live plan, where every agent reads it. Never make a copy of a plan to try something, unless the user asks for one.
- **Others write to it too.** What you send back is compared with the version you read, so what others changed stays. If you both
  changed the same thing, nothing is saved, and the error has the text as it is now. Make your change in that, and send it again. Ask
  the user only when both changes were made on purpose and can't both stand.
- **A change that turns out wrong** can be taken back, and later work stays: `gad changes undo <change-id>`, or `--of-session <id>` for a whole
  session's. Undo another session's only when the user asks.
- **Supporting files** (research, long designs, logs) are still files, linked with `gad artifacts create` ("Plan artifacts").

**When the plan also has a file** (`<plans dir>/<plan>.md`, in a project that still commits them), gad's version counts, and the file is a copy
for git. Don't edit it. After you changed the plan, write it again with `gad sync pull <plan>`, and commit it with your work. If the
pull says that the file has edits gad doesn't have, someone edited it: store those with `gad sync push <file>`. A conflict there is a
field that both changed; stderr shows both values. Keep gad's, unless the edit in the file is newer and on purpose, put the one to keep in the file, push with
`--resolve=file`, and report what you kept.

## Moving tasks between plans in gad

In a project that uses gad, `gad tasks move` moves an existing task to another plan. Don't copy its
text by hand. In one change it copies the task's title, status, priority and four Task Breakdown
fields into the target phase, marks the original ⏩ with a `replaced_by` link (rendered `Moved to
<plan>:<n>`), carries its open blockers, makes every blocker that waited on the original wait on the
copy, and adds a Work Log entry to both plans. It refuses ✅ and ⏩ tasks. The order is:

1. **Store the new plan** with its phases, context and new tasks, but **without the moved ones** (a phase may be
   empty). New tasks take numbers the moved ones won't use.
2. **Move**, in one body, giving each copy's number. Check it with `--dry-run` first:
   ```bash
   gad tasks move <<'JSON'
   {"tasks": [{"id": "<source-slug>:3.2", "phase_id": "<new-slug>:1", "slug": "1.1"},
              {"id": "<source-slug>:3.4", "phase_id": "<new-slug>:1", "slug": "1.2"}]}
   JSON
   ```
3. **Finish the copies** (`gad tasks get … --markdown`, then `gad tasks update`): the copy's Brief comment is only
   `Moved from <plan>:<n>`, so add back what the original's said that still matters; copy a free-text Task
   Breakdown entry, which stays with the original (the move warns); update task numbers inside the
   copied text; add waits between new and moved tasks; and link the files and web pages the moved
   tasks need to the new plan ("Linking files and web pages in gad", below).
4. **Add the new plan's question** ("Is this plan ready to start?"), if it has one, last: it holds up moved tasks too.

## Work Log discipline

- Append an entry, keyed by task number, each time a task's status changes.
- **A fix that fails and gets reverted goes in as a named non-fix** ("Tried X: reverted, does not
  work, do not retry"), not silently discarded. Repeating a fix that already failed is the
  clearest sign of an agent not tracking its own history.
- **When resuming a plan, re-read the Task List and the Work Log entries of the tasks you build on before acting.** A prior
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
| `plans/notes/`    | (notes)             | Findings and evidence surfaced during the work              | `-notes-<topic>`                                                   |
| `plans/todos/`    | Future to-dos       | Deferred work too long for a checklist item                 | `-todos-<topic>`                                                   |
| `plans/mocks/`    | Task Breakdown (UI) | HTML mockups of UI changes                                  | `-mock-<topic>`                                                    |

**A mockup of a UI change is a standalone HTML page** in `plans/mocks/`: one page per surface, with static sample
data, openable in a browser. In a project that uses gad, save it to the plan with `gad artifacts create`, naming the
tasks it's for (below): a path in a task's text isn't enough. Without gad, link it from those tasks.

### Notes

When the user says to make a note in a plan, or you find something worth keeping (a finding, evidence, a link, a
measurement), it's a **note artifact**, never text in a section:

```bash
gad artifacts create '{"plan_id": "<plan>", "title": "Why the cache is per user", "target": "notes/<plan>-notes-cache.md", "kind": "note", "text": "…", "task_ids": ["2.1"]}'
```

- **Not `gad notes`.** Those commands change the plan's own sections (Project Background, the Work Log and so on).
- **One note a topic.** To add to one, update its `text` (`gad artifacts get <plan>:note-1 --text`, then
  `gad artifacts update` with the `file_version` it printed).
- **Without gad**, it's a file in `plans/notes/` with its row in `## Artifacts`.
- **A rule for agents isn't a note.** It goes in the plan's Agent Instructions, and only when the user asks.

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
out when it's for the whole plan:

```bash
gad artifacts create '{"plan_id": "<plan>", "title": "What two worktrees do", "target": "notes/<file>", "task_ids": ["1.1", "1.2"]}'
gad artifacts create '{"plan_id": "<plan>", "title": "Dropdown mockup", "target": "mocks/<file>.html", "kind": "mock", "task_ids": ["2.1"]}'
```

- **Its text can go with it**: `"text": "…"` in `gad artifacts create`. gad keeps it in its database, so every worktree
  and the page can read it (`gad artifacts get <plan>:note-1 --text`), and no file is written. To change it,
  send the new `"text"` to `gad artifacts update` with the `"file_version"` that `get --text` printed. If someone
  changed it since, the update is refused: read it again and make your change in that.
- **gad gives the label** (Note 1, Mock 2), and shows a short link to it at the end of those tasks' Brief comments. Don't
  type either by hand. To change a title, target or tasks, use `gad artifacts update`.
- **The target is relative to the plans directory** (`notes/x.md`, not `plans/notes/x.md`), so it still works
  in the archive if the file keeps its folder.
- **When you rename a file**, change its artifact's target too. When tasks move to another plan, link the files
  they need to that plan as well: a file can belong to several.
- **`gad plans files` lists the files no plan links.** Research each one: read it, find its plan and tasks, and link
  it. Only notes and research may belong to no plan. If none fits, put `gad:no-plan` in the file's first
  five lines (`<!-- gad:no-plan -->`). Ask the user before you delete one.
- **A mockup that's only in the plan's text isn't linked.** Link each one, with its tasks.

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

Keep a plan under about 100 KB, so an agent can read it whole (`gad plans render <plan> | wc -c`). Some projects enforce a limit like
this with a pre-commit check; never get around one with `--no-verify` or by moving the plan to Git
LFS. Moving long Work Log entries or task designs into `plans/logs/` and `plans/tasks/` helps, but
a plan that keeps growing needs a replacement made with `/plan-spinoff replace`.
