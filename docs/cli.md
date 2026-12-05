# gad CLI reference

The commands, and the rules behind them: how a push merges, how blockers move a task's status, what
each field holds. For what gad is and how to start, see `README.md`. For one command,
`gad <noun> <verb> --help` is the quicker way in.
The examples say `gad`. Inside a checkout of gad itself, the binary you build with `make gad` is `bin/gad`.

## Commands

SQLite is the source of truth, and a plan's markdown file is how people and agents create and
edit it: write or edit `plans/<slug>.md`, then `gad sync push` it (below). The other commands
move plans and their parts through the CLI as JSON, for scripts.

Commands are `gad <noun> <verb>`. Each noun has `list`, `get`, `create`, `update` and `delete`;
`plans` also has `convert`, `render` and `validate`, and `tasks` has `next`. `sync` is the one noun that
isn't something gad stores: its `push` and `pull` move a plan between its markdown file and
SQLite.

| Command                                              | Does                                                            |
|------------------------------------------------------|-----------------------------------------------------------------|
| `gad plans list [--status s] [--stale] [--stale-days N]` | Lists stored plans (headers only), oldest `created_at` first, with `repo`, `branch`, `worktree`, `updated_at`, task counts, `open_blockers` and `stale`; in a git repo, only its plans (`--all-repos` for every repo's) |
| `gad plans get <plan-id>`                            | Prints a stored plan as JSON                                    |
| `gad plans create [json]`                            | Starts a plan from a title, or stores a plan document           |
| `gad plans update <plan-id> [json]`                  | Re-imports a whole document, or changes the header fields given |
| `gad plans delete <plan-id>…`                        | Deletes plans with their phases and tasks, all or none          |
| `gad plans convert [--slug s] [file]`                | Reads a markdown plan (file or stdin) and prints it as JSON     |
| `gad plans render <plan-id> \| [json]`               | Prints a stored plan, or a plan document, as markdown           |
| `gad plans validate <file.md>…`                      | Checks that markdown plans convert, store and round-trip, in memory; writes nothing (CI runs it on every plan) |
| `gad plans files [<plan-id>] [--dir plans]`          | Lists the plan's supporting files (`plans/*/<slug>-*`), whether each is one of the plan's artifacts, and its links to files that are missing; with no plan, every plan in the directory and the orphans, files that aren't an artifact of any plan (warnings, exit 0). Reads the disk, stores nothing |
| `gad sync push <dir>/<slug>.md`                      | Creates the plan from a new file, or merges the file's edits; rewrites the file |
| `gad sync push --all [dir]`                          | Pushes every plan file in the directory (default `plans`), all or none |
| `gad sync pull <plan-id> [--dir plans]`              | Writes the plan's markdown file from SQLite                     |
| `gad sync pull --all [dir]`                          | Writes the file of every active plan of the repo you're in, all or none |
| `gad serve [--port N]`                               | Shows the plans in a web page, at http://127.0.0.1:4321, until Ctrl-C |
| `gad daemon start` / `stop` / `status`               | Keeps `gad serve` running in the background, also after a login ("Running it in the background", below) |
| `gad phases list <plan-id>`                          | Lists a plan's phases, in Task List order                       |
| `gad phases get` / `create` / `update` / `delete`    | As for tasks; a new slug renumbers the phase's tasks; `delete --force` takes its tasks too |
| `gad notes list <plan-id> [--kind k] [--task id]`    | Lists a plan's notes (every section's text), in plan order      |
| `gad notes get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"notes": […]}`), `--dry-run`    |
| `gad blockers list [<plan-id>] [--kind k] [--open]`  | Lists blockers, every plan's of the repo you're in without an ID (`--all-repos`); `--kind user --open` is what waits on you |
| `gad blockers get` / `create` / `update` / `delete`  | As for tasks; `update` with an `outcome` clears a blocker       |
| `gad links list <plan-id> [--kind k] [--task id]`    | Lists a plan's links, and related links to it from other plans  |
| `gad links get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"links": […]}`), `--dry-run`    |
| `gad artifacts list <plan-id> [--kind k] [--task id]` | Lists a plan's files and web pages, in label order             |
| `gad artifacts get` / `create` / `update` / `delete` | As for tasks: single or bulk (`{"artifacts": […]}`), `--dry-run`. `create` gives the label (`note-1`, shown as Note 1); `--dir` is where files are looked for |
| `gad comments list <plan-id> [--task id]`            | Lists what you and agents wrote on a plan's questions and blockers, oldest first |
| `gad comments get` / `create` / `update` / `delete`  | As for tasks: single or bulk (`{"comments": […]}`), `--dry-run`; a comment is named by its ID |
| `gad changes list <plan-id>`                         | Lists every change to a plan: who, where, which command, rows   |
| `gad tasks list [<plan-id>] [--phase id] [--status s]` | Lists a plan's tasks in plan order (`--kind todo` or `all`; `--blocked`, `--ready`); with no plan, every active plan's of the repo you're in (`--plan-status` and `--all-repos` for others) |
| `gad tasks next [<plan-id>]`                         | The task to work on next, and the ones passed over with their blockers; with no plan, one pick per active plan of the repo you're in (`--all-repos`), leaving out plans with no open tasks |
| `gad tasks get <task-id>…`                           | Prints one task as JSON, or several as a task list              |
| `gad tasks create [json]`                            | Adds a task, or every task in a bulk body                       |
| `gad tasks update <task-id> [json]`                  | Changes the task fields given                                   |
| `gad tasks update [body]`                            | Changes several tasks; each item has its `id`                   |
| `gad tasks delete <task-id>…`                        | Deletes tasks; or a bulk body on stdin, such as `list` output   |
| `gad tasks move <task-id> {"phase_id": …}`           | Moves an open task to a phase of another plan: copies it there, marks the original ⏩ and links the two (`replaced_by`), in one change; its open blockers go with it, and blockers waiting on it are repointed. A `{"tasks": […]}` body moves several, all or none |

Rows are named by ID or by reference: a plan by its slug (`gad plans get 2026-12-01-demo`),
anything in a plan as `<plan-slug>:<slug>` (`gad tasks get 2026-12-01-demo:1.2`). In a body,
or with `--task` and `--phase` on a command that names the plan, a bare slug (`"phase_id":
"2B"`) means a row in that plan; `"blocking_task_id": "plan-b:1.1"` names a task in another.
Output always carries IDs. Note, blocker and link slugs say what the row is (`log_task_1.2`,
`task_1.2_1.1`, `related_plan_plan-b`); gad derives them at every save, so they change when a
task is renumbered, and a script that keeps a row should keep its ID. `[json]` is inline JSON (anything starting with `{`), or
stdin when it's left out or `-`. gad doesn't open files: redirect one with `< file.json`.
`create` and `update` print the result as `get` does (and `plans create`/`update` also print a
one-line summary to stderr). Flags can go before or after the arguments. Help comes in levels: `gad` lists the
nouns and their verbs, `gad <noun> --help` each verb's arguments, `gad <noun> <verb> --help`
everything about one command, and `gad help <topic>` a shared rule (refs, json-input, bulk,
session, concurrency, exit-codes). `gad schema task` (or plan, phase, note, blocker, link, artifact,
comment, change, change_item, all) lists an object's fields with their types and a one-line description;
`--json` gives the JSON Schema. `docs/guidelines/cli-interface.md` has the rules every command
follows.

- `plans create` takes a header object, `{"title": …}` plus optional `objective` and `slug`,
  and starts the plan from the `/plan-create` template: every section with its intro text, an
  empty Task List, and empty `## Blockers` and `## Links`. The slug defaults to
  `YYYY-MM-DD-<title in kebab case>` (today, UTC). It only stores the plan; its stderr summary
  ends with the command that writes the file, `gad sync pull <id>`. The template is
  `go/internal/mdplan/template.md`, a copy of the skill's that a test keeps in step.
- `plans create` also takes a full plan document (anything with a `plan` key). It may leave
  out the IDs of the plan and its items, `plan_id`, the plan's `created_at` (today) and any of
  the lists: gad fills them in, keeping the IDs that are given. An item may name another one in
  the document by slug (`"phase_id": "1"`, `"blocking_task_id": "1.1"`). Either way, a plan whose ID or slug is already stored is an error that points to
  `plans update`. `--dry-run` prints the result and saves nothing.
- `plans update` takes either a full plan document (anything with a `plan` key), which
  replaces the plan's phases and tasks, or a partial object of header fields: `slug`, `title`,
  `objective` (`null` clears it).
- `tasks create` takes `phase_id` and `title`, plus optional `id` (generated if left out),
  `plan_id`, `slug` (default: the phase's next number), `status` (default `todo`), `priority`
  (default `medium`), `comments` and the Task Breakdown fields (below). A Future to-do is a task
  with `"kind": "todo"`: it has no
  phase, so it takes `plan_id` and `title`, and its slug defaults to the next `todo-<n>`.
  `tasks update` with `"kind"` turns a to-do into a task (give `phase_id` too) or back.
- `tasks update` takes any of `phase_id`, `slug`, `title`, `kind`, `status`, `priority`,
  `comments` and the four Task Breakdown fields (`null` clears comments or a field), or
  `tasks get` output as it is.
- `delete` prints what it deleted, as `get` would; give that to `create` to restore it, IDs and
  all. There's no prompt, and deleting a plan deletes its phases and tasks.
- `update` can't change `id`, a task's `plan_id`, or `created_at`. They may be left out, or sent
  with their stored value so that `get` output can be edited and sent back; any other value is an
  error.
- Task output ends with `created_at` and `updated_at`; plan documents have neither. Send
  `updated_at` back on `update` or `delete` and the command fails, changing nothing, if the task
  changed since you read it (the stale-write check). `create` ignores both; gad sets them.
- `--dry-run` on `tasks create`, `update`, `delete` and `plans delete` runs every check and
  prints what a real run would, then saves nothing (`dry run: nothing saved` on stderr).
- Exit codes: 0 done; 1 failed, nothing saved; 2 usage error; **3 saved, but the output couldn't
  be written** (a full disk, or a reader that closed the pipe early, as `| head` does). Don't
  retry on 3: stderr says how to see the result (`gad tasks get …`, `gad plans get …`). A delete's
  output can't be printed again, so to keep a copy, redirect it to a file or run `--dry-run`
  first. **4: fix the plan and retry**: `convert` got a markdown plan without its `## Blockers`
  and `## Links` appendices (below).

When `convert` reads stdin, pass `--slug`.

Convert a plan and store it, read it back, then work on its tasks:

```sh
gad plans convert go/testdata/plans/basic.md | gad plans create   # prints the plan, with its id
gad plans get <plan-id>
gad plans list
gad tasks list <plan-id> --status todo
gad tasks create '{"phase_id": "<phase-id>", "title": "Write docs", "priority": "high"}'
gad tasks update <task-id> '{"status": "in_progress"}'
gad tasks get <task-id> | sed 's/in_progress/completed/' | gad tasks update <task-id>
```

Warnings (such as a `✅ Done` status, which is read as `completed`) go to stderr with their line
numbers and don't stop the conversion. A row that can't be read is an error, and nothing is
printed.

A markdown plan ends with two tables, `## Blockers` and `## Links` (below); a plan with none
keeps their header rows alone. `convert` refuses a plan without them: it exits 4, prints nothing,
and puts a draft of both on stderr, guessed from the Task List's Brief comments and the header,
for you to check, complete and append.

`convert` reads every section, not just the Task List: the rest becomes notes (Background
paragraphs, Task Breakdown entries, Work Log entries, and so on) and Future to-dos become tasks
of kind `todo`, so no text is lost. A Task Breakdown entry for one task that holds only the four
labelled fields becomes that task's fields instead (below). Markdown that `render` wrote carries each item's ID in an
HTML comment naming its type (`<!-- gad:task:<id> -->`, invisible when viewed), and `convert`
keeps those IDs. The type is the row's: `plan` (the title), `phase`, `task`, `todo` (a Future
to-do), `blocker`, `link`, or `note` for everything else. A comment whose type doesn't fit its
row is an error naming the line; to move a to-do into the Task List, move its line and retype
its comment `gad:task:` (and the reverse). The older untyped form, `<!-- gad:<id> -->`, is an
error too: re-render such a file from the database with `gad sync pull <plan> --discard`. That
replaces the file, so first push its edits with a gad built before typed comments, or retype the
comments by hand as the error says.
Hand-written markdown has none, so its first `convert` makes new ones. To re-import edited
markdown, pass it to `plans update` with the stored plan's ID. It keeps that ID, matches phases
and tasks by ID, then by slug, and notes by ID, then by content, keeping their stored IDs too.
Rows the markdown no longer has, including tasks added with `tasks create`, are deleted:

```sh
gad plans convert go/testdata/plans/basic.md | gad plans update <plan-id> >/dev/null
# saved basic (<plan-id>): 2 phases, 4 tasks (12 existing IDs kept) (no changes)
```

## Creating and editing a plan: sync push

Write the plan's markdown (the `/plan-create` template has every section), then push it. The
first push stores it as a new plan; after that, edit the file and push again.

```sh
gad sync push plans/2026-12-01-demo.md            # stores the plan; rewrites the file with ID comments
# edit plans/2026-12-01-demo.md: change a row, add a task, remove one, add a Blockers row
gad sync push plans/2026-12-01-demo.md --dry-run  # what would change, saving nothing
gad sync push plans/2026-12-01-demo.md            # save, then rewrite the file
gad sync pull <plan-id> --dir plans               # write the file from SQLite (a fresh checkout)
```

Each push rewrites the file from what it saved, with each row's ID in an `<!-- gad:<type>:<id> -->`
comment, and keeps two hidden, gitignored files beside it that nobody edits:
`plans/.<slug>.gad.json` (the file as a plan document) and `plans/.<slug>.gad.base.json` (the
plan as last pushed or pulled).

- **Add a row** without an ID comment: gad makes one. A new row may be named by its number in
  the same push, as in a `## Blockers` row for a task you just added.
- **Remove a row** to delete it; push names each deletion on stderr. A row whose ID comment was
  lost keeps its stored ID if it's a phase or task, matched by number.
- **Text gad writes from the tables** (a Brief comment's `Waits on 2.1`, the header's Origin and
  Related Plans) is ignored when edited; `convert`'s warnings say so. Edit the table rows.

`push` is a three-way merge of the base (the plan as last pushed or pulled), the file and SQLite
now, field by field: a field only the file changed takes the file's value, one only SQLite
changed (with `tasks update`, say) keeps SQLite's and reaches the file, and one both changed to
different values is a conflict. Any conflict saves nothing and writes nothing: stderr names each
one with both values, and pushing again refuses again. Settle them all one way with
`--resolve=file` (the file's values) or `--resolve=db` (SQLite's); either way every other change
on both sides still lands, and `--dry-run` previews it. To mix, edit the file to the values you
want from SQLite, then `--resolve=file`.

The file's title says which version of the plan it was written from, the plan's `updated_at`:
`<!-- gad:plan:<id> 2026-12-03T04:40:28.517343Z -->`. When git swaps in another version of the file (you
switch branches, or check out an older commit), or there's no base (a fresh clone, another worktree), push
rebuilds the plan as of that version from SQLite's history and uses it as the base. So an older file
doesn't undo newer work. When git reports a conflict on the title line, either side's value will do.

gad can't do that when SQLite never had the version and the file isn't newer than the stored plan, or when the
title has none (a file from before gad wrote versions) and there's no base or the base has a version. Then it can't
tell whose edit a difference is, so every difference is a conflict, including a stored row the file
lacks. A row the file adds without an ID comment is just new. `--resolve=file` then makes SQLite match the
file outright (reverting changes made there since); `--resolve=db` keeps SQLite's values and adds the
file's new rows.

SQLite's losing values stay in `changes` (`gad plans get <id> --as-of <change-id>`); the file's
are only in git if committed, so commit the file before `--resolve=db` if they matter.
`pull` won't overwrite a file with unpushed edits (or no base) unless you pass `--discard`; push
it first. `plans pull` and `plans apply`,
which edited a JSON cache instead, are retired.

### Every plan at once: --all

```sh
gad sync push --all --dry-run    # every plans/*.md, as one change
gad sync push --all ../old-plans # another directory
gad sync pull --all              # every active plan of this repo, into plans/
```

Both take the flags of the single-plan form, applied to every plan, and print
`{"plans": [...]}`, with what the single form prints for each.

- **All or none, up to the file writes.** If any file has an error or a conflict, push saves nothing, writes nothing and
  reports the files that failed. Settle those one at a time (`sync push <file> --resolve=…`), then
  run `--all` again. Pull likewise writes nothing if any file has edits that aren't pushed.
- **If a file can't be written** (a full disk, say), the rest isn't undone. Push has saved every plan by
  then: it writes the files it can, exits 3, and prints the command that writes each of the others. Pull
  stops there, leaves the files already written, and prints the command for the one that failed.
- **Push** takes each `<slug>.md` directly in the directory, except `README.md`, `AGENTS.md` and
  `CLAUDE.md`. Blockers between the plans stay linked, whatever order they're in.
- **Pull** leaves out completed and shelved plans, even when you name a directory. It covers the plans
  `gad plans list` does: in a git repo, that repo's and any with no repo recorded; outside one, every repo's.

## Plan status

Each stored plan has a `status`: `active` while it's worked, then `completed` or `shelved` once
`/plan-complete` archives its file to `plans/archive/`; the plan stays in `gad.db`. The markdown has
no line for it, so a push never changes it, and neither does any other save:

```sh
gad plans update <plan-id> '{"status": "completed"}'   # the only way it changes
gad plans list --status active                          # filter; no flag lists every status
gad sync pull <plan-id> --dir plans/archive              # an archived plan needs --dir
```

`sync pull` of a completed or shelved plan without `--dir` is refused, so an archived plan's file
doesn't come back into `plans/` by accident.

## Phases

A phase is a `|| **Phase <label>: <title>** ||||` row of the Task List. The `phases` commands
work like the `tasks` ones, single or bulk (`{"phases": […]}`), with `--dry-run`. With
`go/testdata/plans/basic.json` stored, these run as written:

```sh
# Add a phase: its label is the next whole number, 3 after 2B (give one such as 2A yourself).
gad phases create '{"plan_id": "00000000-0000-7000-8000-000000000001", "title": "Verify"}'

# Change phase 1's label: its tasks 1.1 and 1.2 become 4.1 and 4.2, with their headings.
gad phases update 00000000-0000-7000-8000-000000000002 '{"slug": "4"}'

# A phase with tasks is refused; --force deletes them with it and prints them under "tasks".
gad phases delete 00000000-0000-7000-8000-000000000005 --force
```

Renumbering rewrites the task numbers, and the titles of notes about those tasks (Task Breakdown
and Work Log headings); blockers and links follow by ID. Other text that names an old number
isn't rewritten: a warning counts it.

## Artifacts: a plan's files and web pages

An **artifact** is a file or web page that belongs to a plan: a note, a mockup, a research document,
a Claude artifact. gad stores where it is and what it's called, never what it says. It belongs to
the tasks in `task_ids`, or to the plan as a whole when that's empty.

- **Its label** is a short link: `note-1` shows as Note 1. Each kind (`log`, `mock`, `note`,
  `research`, `task_doc`, `todo_doc`, `link`) counts on its own through the plan. No command
  changes a label, and a deleted one isn't given out again.
- **Its target** is a path relative to the plan's file (`notes/x.md`), so it still works after the
  plan and its files move to an archive, or an http(s) URL.
- **Its kind** comes from the file's folder (`notes/` is `note`), and is `link` for a URL, unless you
  give one. It's part of the label, so it can't change either.

```sh
gad artifacts create '{"plan_id": "basic", "title": "The page", "target": "https://claude.ai/artifact/abc", "kind": "mock", "task_ids": ["1.2"]}'
gad artifacts update basic:mock-1 '{"task_ids": ["1.1", "1.2"]}'
gad artifacts list basic --task 1.2
```

In markdown they're a table right under the Task List, and each task's Brief comments end with its short
links, drawn from the table and taken off when the file is read:

```markdown
| 1.2 | Review it | ⌛ In Progress | Medium | Waits on 1.1; [Mock 1](https://claude.ai/artifact/abc) |

## Artifacts

| Artifact | Title | Tasks |
|----------|-------|-------|
| [Mock 1](https://claude.ai/artifact/abc) | The page | 1.1, 1.2 <!-- gad:artifact:… --> |
| [Note 1](notes/x.md) | What two worktrees do | plan <!-- gad:artifact:… --> |
```

You can edit a row's title, target and tasks, or take the row out. A row without its ID comment is
refused, since only `gad artifacts create` adds one. Removing the whole section is refused too. A file
from before plans had the section changes nothing, and gets one on its next push. Whether a file is in
this checkout doesn't matter to a push.

Two branches can each add a Note 2, since each worktree has its own database. After merging them, make
one of them the next free number in the table and push; every other database takes the new number from
the file.

**Orphans** are files in `logs/`, `mocks/`, `notes/`, `research/`, `tasks/` and `todos/` that aren't an
artifact of any plan, stored or in the same directory. After a `gad sync push`, gad warns on stderr with
how many each folder has, and how to link them; the push itself isn't affected. `gad plans files` lists
them. Only a note or research file may belong to no plan: write `gad:no-plan` in its first five lines (in
an HTML comment, say) and it isn't counted. `--keep-version`, which `make dev` uses to load every plan,
doesn't warn.

## Blockers and links

A **blocker** is something a task waits on: another task (in any plan), the user, a date, or
anything else (`external`, with a title). While a task has an open blocker it's 🚫 Blocked, and
gad keeps that status in step: a write that adds an open blocker moves its ⬜ or ⌛ task to 🚫,
and when the last one closes (its task ✅ or ⏩, its date reached, or cleared by hand) the task goes
back to ⌛ if it has a Work Log entry, else ⬜. Each move is reported on stderr. Setting 🚫 on a
task with no open blocker, or ⬜/⌛ while blockers it had are open, is refused unless you pass
`--force`. A blocker that would close a loop of tasks waiting on each other is refused.

Three cases where a task with an open blocker isn't 🚫: a ⏸️ Paused task stays paused; a status
set with `--force` stays as set; and when a finished blocking task is reopened (✅ back to ⬜ or
⌛), the task waiting on it keeps its ⬜ or ⌛ (the blocker is open again, but no write added it).
`tasks next` still passes over all three and lists their blockers; `tasks list --ready` goes by
the stored status, so it can include the third.

A **link** never blocks: a plan's `origin`, a `related` plan or reference (read from both ends),
or where a ⏩ task's work went (`replaced_by`). A target gad doesn't store, such as `PR #12`, is
an **orphan**, kept as text, and linked once a plan of that name is stored.

With `go/testdata/plans/basic.json` stored, these run as written:

```sh
# 1.2 (⌛) waits on the user: it goes to 🚫, and shows in the waiting-on-me list.
gad blockers create '{"task_id": "00000000-0000-7000-8000-000000000004", "kind": "user", "title": "approve the schema"}'
gad blockers list --kind user --open

# What to work on next: 2B.1, with 1.2 passed over and its blocker listed.
gad tasks next 00000000-0000-7000-8000-000000000001

# Clear it with an outcome: cleared_at is set, 1.2's Work Log gets an entry, and 1.2 is ⬜ again.
gad blockers list 00000000-0000-7000-8000-000000000001 --open |
  sed 's/"outcome": null/"outcome": "approved"/' | gad blockers update

# A related link to text gad doesn't store.
gad links create '{"plan_id": "00000000-0000-7000-8000-000000000001", "kind": "related", "to_ref": "PR #12", "title": "the API change"}'
gad links list 00000000-0000-7000-8000-000000000001
```

In markdown the two are tables at the end of the plan, one row each, with the row's ID in a
comment. The Brief comments' `Waits on 2.1, user: approve the schema` (or `3 blockers, incl.
plan-b`), a ⏩ cell's `Moved to plan-b:3.2`, and the header's **Origin** and **Related Plans**
are drawn from them by `render` and skipped by `convert`:

```markdown
## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 2.2 | 2.1 | task | | open |
| 2.2 | user | user | approve the schema | open |
| 3.1 | plan-b:1.1 | task | | open |
| 4.1 | 2026-12-04 | date | | open |
| 4.2 | — | external | prod deploy + 7 days | cleared 2026-11-30: soak passed |

## Links

| From | Kind | To | Note |
|------|------|----|------|
| plan | origin | plan-a | spun off |
| plan | related | PR #12 | the API change |
| 1.4 | replaced_by | plan-b:3.2 | moved |
```

State is worked out on render; only `cleared <date>: <outcome>` is read back, so a push with a
row changed to `cleared 2026-11-30: approved` clears that blocker.

## Comments

A **comment** is something you or an agent wrote on a task or a blocker. A decision is a task, so a
comment on a question has its `task_id`. A comment may reply to another one, and then has its `parent_id`.

```sh
gad comments create '{"task_id": "basic:1.2", "body": "Option B needs a migration."}'
gad comments create '{"parent_id": "<comment-id>", "body": "Then A."}'   # on the same task
gad comments list basic --task 1.2
```

- **gad fills in who posted it and where:** actor, agent, session, host, repo and directory. Without
  `--actor` or `GAD_ACTOR`, a coding agent's actor is `agent`.
- **`blocker_id`** is for a blocker with no question: kind `user`, `date` or `external`. For one that
  waits on a task, comment on that task.
- **Your answers on the web page are comments too,** of the kind `answer`, or `send_back` for a question you
  sent back (Web page, below). Those posted with the command are of the kind `comment`.
- **Only the body can change.** Deleting a comment deletes its replies, and deleting a task, a blocker or a
  plan deletes the comments on it. They stay in `gad changes list`.
- **They're only in the database.** The plan's markdown doesn't have them, so a push or a pull doesn't touch them,
  and another database doesn't see them. `GET /api/plans/<slug>` has a question's comments as `replies`.

A task's `comments` field is something else: its Brief comments, which for a decision hold your answer.

## Task Breakdown fields

A task's Task Breakdown entry is stored as four markdown fields on the task: `design`,
`relevant_files`, `unknowns` and `verification`. `convert` reads them from an entry that is one
task (`### Task 1.2 — …`) holding only those labels, each once, in order:

```markdown
### Task 1.2 — Review it

**Design**: Add the four columns; no backfill.
**Relevant files**: `go/internal/store/save.go`
**Unknowns / risks**: None.
**Verification**: go test ./internal/store
```

The heading stays a note, since it often isn't the task's title. Any other entry (for a phase or
several tasks, with labels of its own such as `**Decision (…)**:`, or with text before the first
label) stays one note, word for word. A task has fields or such a note, never both. `render`
writes the fields in that order, leaves out the empty ones, always says "Unknowns / risks"
(older plans' "Unknowns / blockers" is read too), and puts a blank line before a label only when
the value above it ends in a list, table or code block.

With `go/testdata/plans/basic.json` stored, these run as written:

```sh
# Set two fields on 1.2; null clears one. get, create, update and tasks next print them.
gad tasks update 00000000-0000-7000-8000-000000000004 '{"design": "Add the four columns; no backfill.", "verification": "go test ./internal/store"}'

# tasks list leaves them out (they run to a kilobyte a task) unless --fields.
gad tasks list 00000000-0000-7000-8000-000000000001 --fields

# 1.2 had no entry: the store gave it a heading, and render writes the fields under it.
gad plans render 00000000-0000-7000-8000-000000000001
```

Refused, with the reason: an empty value (send `null`), a field on a to-do, and a field on a task
whose entry is free text (1.1 in `basic`); the error names the note to empty first. On a
`sync push`, each field merges on its own.

## Notes

A note is one block of a plan's text: a section heading, a Task Breakdown entry, a Work Log entry,
a paragraph of Project Background. The `notes` commands work like the `tasks` ones, single or
bulk, for scripts; agents edit notes in the markdown and push it, which can also reorder them.

```sh
gad notes create '{"plan_id": "<plan-id>", "kind": "log", "task_id": "<task-id>", "body": "- **1.2**: done"}'
gad notes list <plan-id> --kind log
gad notes update <note-id> '{"body": "- **1.2**: done, tests pass"}'
```

A new note goes last in its section; changing its `kind` moves it, last in the new section. Its
slug is derived at every save: `<kind>_task_<task>` for a note about a task (`log_task_1.2`, then
`log_task_1.2_2`), else `<kind>_<n>` in section order (`background_1`). `notes delete` prints
what it deleted, which `notes create` takes back, IDs and all.

Task Breakdown, Work Log and Future to-dos each open with a few lines from the plan template
saying what the section holds. A plan that has none, such as one created from a JSON document,
gets them when it's saved: stored notes of that section's kind (`breakdown`, `log`, `todos`),
ahead of its entries, so they render with IDs and a push of the render changes nothing. A section
whose own opening text (a note with no title and no task) is already there keeps it.

## History

Every command that writes records a change: who ran it (`--actor`, else `$GAD_ACTOR`, else
`unknown`), which command, and every plan, phase, task and note row it created, updated or
deleted, with the row as it was afterward. Nothing is ever pruned, and a plan's history outlives
the plan.

Each change also records where it was made: the session, the agent (`$AI_AGENT`), the host, the
user (`$USER`) and the working directory, written with `~` for the home directory. So every
command that writes needs a session ID: `--session`, else `$GAD_SESSION`, else
`$CLAUDE_CODE_SESSION_ID`. Without one it exits 2 and saves nothing; reads and `--dry-run`
need none. A person sets `GAD_SESSION=human` once, in their shell profile. In Claude Code the
session is found automatically, and gad checks that its transcript,
`~/.claude/projects/*/<id>.jsonl`, exists. Another agent can point `$GAD_TRANSCRIPT` at its
transcript to have it checked. `gad.db` is gitignored, so the host, user and paths stay on
the machine unless the database is copied.

```sh
gad tasks update <task-id> '{"status": "completed"}' --actor alice
gad changes list <plan-id>                        # {"changes": [...], "change_items": [...]}
gad changes list --session "$CLAUDE_CODE_SESSION_ID"   # what this session changed, in every plan
gad changes list <plan-id> --host laptop --user me     # also --agent
gad plans get <plan-id> --as-of <change-id>       # the plan right after that change
```

The first write to a database that predates history records every stored row as one `baseline`
change. A write made outside gad (the `sqlite3` shell) is recorded by the next gad command, as a
change of its own with command `outside gad`.

## Bulk edits

`tasks create`, `update` and `delete` also take a body of several tasks, in the wrapper that
`tasks list` prints:

```json
{"tasks": [<item>, …]}
```

The whole body is applied in one transaction, or none of it is. An error names the item, as in
`tasks[1] (<task-id>): …`, and nothing is printed or saved. The output is a task list in body
order. The item schemas are `go/schema/tasks-{create,update,delete}.v1.json`. Every value goes in
as a bound parameter, so there's nothing like a `--where`: fetch IDs with `list` or `get`, then
send a body.

With `go/testdata/plans/basic.json` stored (`gad plans create < go/testdata/plans/basic.json`),
these run as written:

```sh
# Update several tasks; each item names its task and only the fields that change.
gad tasks update '{"tasks": [
  {"id": "00000000-0000-7000-8000-000000000003", "status": "completed"},
  {"id": "00000000-0000-7000-8000-000000000006", "priority": "high", "comments": "Blocked on review"}
]}'

# Create two tasks in one phase: they get the next slugs, 1.3 and 1.4.
gad tasks create '{"tasks": [
  {"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Write docs"},
  {"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Add examples", "priority": "low"}
]}'

# Fetch, edit, send back: the updated_at from get makes it fail if someone wrote in between.
gad tasks get 00000000-0000-7000-8000-000000000004 00000000-0000-7000-8000-000000000007 |
  sed 's/"status": "[a-z_]*"/"status": "completed"/' | gad tasks update

# See what would go, then delete every todo task in a plan.
gad tasks list 00000000-0000-7000-8000-000000000001 --status todo | gad tasks delete --dry-run
gad tasks list 00000000-0000-7000-8000-000000000001 --status todo | gad tasks delete > deleted.json

# Put them back, IDs and all.
gad tasks create < deleted.json
```

## Config, database and logs

gad reads two layers of TOML config. Each key the repo layer sets replaces the global one, and
any key it leaves out comes from the global layer.

| Layer  | Where                                                                    | Holds                                    |
|--------|--------------------------------------------------------------------------|------------------------------------------|
| Global | `~/.config/gad/` (`$GAD_HOME`, else `$XDG_CONFIG_HOME/gad`)              | `config.toml`, `gad.db`, `logs/`         |
| Repo   | `<repo>/.config/gad/`, the nearest one above the working directory (below `~`)  | `config.toml` (committed), and optionally `gad.db` and `logs/` (gitignored) |

Precedence, highest first: a flag (`--db`, `--actor`), an env var (`GAD_DB`, `GAD_ACTOR`,
`GAD_LOG_LEVEL`, `GAD_API_PORT`), the repo layer, the global layer, the built-in default. A relative
path resolves against its own layer's root: the global dir, or the repo root.

```sh
gad config init          # writes ~/.config/gad/config.example.toml, and config.toml if missing
gad config init --repo   # writes <git root>/.config/gad/config.toml
gad config show          # settings (each value and its source), and runtime (paths, and which gad this is)
```

The keys: `db.path`, `log.level`, `log.max_size_mb`, `log.max_backups`, `identity.actor`,
`plans.stale_after_days` (when `gad plans list` calls a plan stale; default 14), `serve.port` (what
`gad serve` listens on; default 4321; a trusted repo's gitignored `.config/gad/env` can also set it,
as `GAD_API_PORT=<port>`, for one checkout alone), `delegation.trusted_dirs` (global only) and
`binary.path` (repo only), and `update.auto` and `update.check_hours` (global only; "Updates", below). Every one is described in `docs/config.example.toml` (a copy of
`go/internal/config/config.example.toml`, which a test keeps in step) and
`go/internal/config/repo.example.toml`. An unknown key, or a malformed file, stops every command
with exit 1.

**The database.** `--db` picks the SQLite file. Without it, gad uses `$GAD_DB`, then `db.path`, then
`~/.config/gad/gad.db`. So every repo shares the global database unless its
`.config/gad/config.toml` sets one of its own, as this repo does (`.config/gad/gad.db`).

```sh
GAD_DB=/tmp/plans.db gad plans get <plan-id>   # plan not found, until you create it there
```

The first `plans create` creates the database, its directory and its tables. To create one by
hand, or apply new migrations to an existing one, run `make db` (or `make db DB=path`).

One database can hold several repos' plans. gad records the git repo a plan was first stored from, and a
command that covers every plan covers the repo you run it in: `plans list`, and `tasks list`, `tasks next` and
`blockers list` with no plan. `--all-repos` covers them all, and so does running gad outside a repo. A plan you
name is found from anywhere. `gad serve` shows every repo's.

- **The repo's name** is its `origin` remote, such as `github.com/acme/shop`, so every worktree and clone
  gets the same one. With no remote it's the main checkout's folder name, and two repos with the same
  folder name are mixed.
- **If the remote changes,** plans stored before it keep the old name, and only `--all-repos` shows them.
- **A plan stored before gad recorded this** is in every repo's lists until its next `sync push`.
- **Two repos can't both have a plan with the same file name.**

A newer gad upgrades the database when it opens it. It first copies it to
`<database>.bak-v<version>-<time>` beside it, says so on stderr, and keeps the newest five copies. To go
back, stop every gad, delete the database's `-wal` and `-shm` files, and move the copy over the database.
A gad built in a checkout never creates or upgrades the global database, since its migration may not be merged: only
an installed one does.
From then on an older gad refuses it, reads
included, with `is at version 3, but this gad only knows versions up to 2`: update the older gad.

```sh
make db-status   # which migrations have run
make db-down     # undo the latest migration (undoing 00001 drops every table and its plans)
make db-redo     # undo the latest migration and apply it again
```

All the db targets take `DB=path` and default to `$GAD_DB`, then this repo's `.config/gad/gad.db`.

**A repo's own gad build** (how this repo uses it, worktrees included: `docs/local_gad.md`). When a
repo's `.config/gad/config.toml` sets `binary.path`, the gad on your PATH runs that binary instead
whenever you run gad inside the repo. It does this only if the repo is under a directory listed in
the global `delegation.trusted_dirs`, because the repo's config is committed and could name any
program. List a parent directory (`["~/code/apps"]`) to trust every repo and worktree beneath
it. The handover sets `GAD_DELEGATED=1`, which stops a second handover; set it yourself to run the
binary you typed. A binary that isn't built yet gets a warning, and the installed gad runs instead.
The handover reads only `binary.path` and `trusted_dirs`, leniently, so an installed gad older than
the repo's config (one that doesn't know a newer key) still hands over; whichever gad runs the
command checks the whole config strictly. This repo sets `binary.path` to its own build, the output of
`make gad`.

**Untrusted repos.** A repo that isn't under `delegation.trusted_dirs` still has its
`.config/gad/config.toml` read, but only a `db.path` that points inside the repo applies. gad
ignores the rest (`binary.path`, `log.*`, `identity.actor`, and a `db.path` outside the repo) and
prints a warning on every command, naming what it ignored. So a repo you clone can't point gad at
another database or change what it records. `gad config show` reports `runtime.repo_trusted`.

**Logs.** Each command writes a `start` and an `end` JSON line (log/slog), plus any `gad:` line it
prints on stderr. The start and end lines name the command (or `unknown`), the flags it parsed
(never their values) and the exit code. The copied `gad:` lines are the warnings and errors as
printed, cut to 500 characters, so they can quote input, such as a reference that wasn't found. The
log goes where the running binary lives: a binary inside a repo with a `.config/gad/` logs to
`<repo>/.config/gad/logs/gad.log`, and any other binary to `~/.config/gad/logs/gad.log`. When
the log is over `log.max_size_mb` (default 5), the next command or line rotates it: `gad.log` becomes
`gad.log.1`, older ones shift up one, and anything past `log.max_backups` (default 3) is deleted.
With `max_backups = 0` a full log is just deleted.

`gad serve` also writes a `request` line for each HTTP request: `method`, `url` (with its query
string), `proto`, `host`, `remote_addr`, `status`, `bytes` (of the response body), `duration_ms`,
`user_agent` and `referer`. It never logs a body or a cookie. A 5xx is logged at `error` and the rest
at `info`, so `log.level = "warn"` leaves out all but the failures. A running server rotates the log too, and
follows along when another command does.

```sh
gad config logs -n 20 | jq -c '{time, msg, cmd, exit}'
gad config logs -n 200 | jq -c 'select(.msg == "request") | {time, method, url, status, duration_ms}'
```

## Updates

An installed gad updates itself from its GitHub releases. At most once in `update.check_hours` (default 24), a
command starts a check in the background and goes on without waiting for it. A newer release is
downloaded, compared with its checksum, run once and put in place of the old one. The next command is the new
gad, and says so once on stderr: `updated gad to v0.3.0 (was v0.2.0)`.

```sh
gad update                   # install the latest release now
gad update --check           # only look
gad update --version 0.2.0   # install that one, also an older one
gad version                  # which gad this is, and a newer release if the last check found one
```

`gad update` prints `{"from", "to", "exe", "updated"}`, and what it does on stderr. `gad version` prints
lines for a person, not JSON.

- **To turn it off,** set `auto = false` under `[update]` in `~/.config/gad/config.toml`. `gad update` still works.
  First update every gad on the machine, builds in checkouts included: one from before v0.3.0 refuses to run
  with an `[update]` section.
- **It never checks by itself** when `$CI` is set, in a build from source, in a gad inside a checkout, or when it
  can't write to gad's directory or the global one.
- **In a repo with its own gad** (`binary.path`), it's still the installed gad that's updated, by `gad update` too.
- **After a failure,** such as no network or no token, it tries again an hour later, and says nothing. The reason is in
  `gad config logs` and in `update.json`.
- **After going back** to an older release, automatic updates pass over the ones up to the newest known then, and go
  on with the next. `gad update` installs the latest all the same. An older gad refuses a database that a newer one
  has upgraded: "The database", above, says how to go back.
- **The token** is `$GH_TOKEN`, else `$GITHUB_TOKEN`, else the one `gh` has stored. One that can't read gad's
  releases is passed over.
- **A running `gad serve`** restarts by itself as the new gad, within 5 minutes and on the same address. Agents that are
  working finish first. Waiting ones don't start: submit them again after the restart. An open page loads again, or
  offers to while it has something you haven't saved. If the new gad can't start or can't open the database, the old one
  goes on and says why on stderr. The first command of a new gad upgrades the database, so until the restart an older
  server may refuse to save. A server from before v0.3.0 doesn't restart: do that by hand.
- **The checksum** comes from the same release as the archive. It catches a broken download, and not someone
  else publishing a release.
- **Its files** are in the global directory: `update.json` (the last check, the latest release, the last error and
  the release that's held back), `update.lock`, and `update.notice` until the next command has shown it.

## Web page

`gad serve` lists the plans in a web page at http://127.0.0.1:4321, on this machine only, until
Ctrl-C. Active, completed and shelved plans each have a section, newest first, and clicking a column's
heading sorts them all by it (again for the other way round). Click a plan to read it at `/plans/<slug>`: the plan's markdown as a page, with where it stands
at the top, its contents on the left and its tasks on the right. The page groups the Work Log by phase,
which the markdown doesn't. The pages show the database, so an edited file shows after `gad sync push`,
and a reload.

A task's files and web pages show as short links under its Brief comments. A web page opens in a new
tab, and a file on a page of its own, `/plans/<slug>/<label>`. gad stores only where a file is, so it
reads it from `--dir`, by default `plans/` in the git repo you run it in, and otherwise says where to
look. Outside a git repo, it shows no files unless you give `--dir`, and starts no agents. For archived plans, give the archive (`--dir ../old-plans`). It serves nothing but the artifacts
of stored plans, nothing outside that repo. An HTML mock's scripts run, but cut off from gad, as if the mock were on
another site: they can't read the plans, and the mock loads nothing from the internet.

`--port` picks another port, and `serve.port` in the config another default. `GET /api/plans` on the same address is the JSON `gad plans list`
prints; `GET /api/plans/<slug>` is made for the page and can change with it, so a script should use
`gad plans get`.

**Copy prompt**, in an active plan's Summary, copies a prompt that starts an agent on the plan's next task, to
paste into a new session. It saves nothing.

A plan that waits on you, or on something outside it, also has a Blockers tab, with one question at a
time: why it's asked, the files and web pages that are linked to it, the options, and what your answer frees. `#blockers-1.3` at the end of the
address opens one. It's the only part of the page that changes the plan:

- **Clicking an option saves it** in the decision's comments (`A: Contents and path. <your comment>`, or
  `New option: <your comment>`) and completes it, as `gad tasks update` would. A comment is saved when you
  leave its box. An answer that a task has already started on needs "Change the answer" first.
- **No decision - please clarify** leaves the question open, and the tasks it holds up blocked. The comments
  then start with `Clarify:`, or with `Request changes:` for an approval, and `gad tasks next` offers the
  question to an agent, to rework.
- **A question that waits on another task** shows its options, and only "please clarify" can be picked. It keeps
  waiting, and is reworked meanwhile.
- **Submit to agent**, under the list, sends what you saved to agents, one for each question and two at a time
  ([what it runs](#agents-in-gad-serve)):
  - A question sent back with `Clarify:` is rewritten, with a reply to what you wrote. It's yours to answer again.
  - An answer is reviewed: does it conflict with the code, the plan or an earlier answer, or leave something open? The
    tasks it freed don't wait for that. Answers saved some other way than on the page aren't sent, and neither are those
    whose tasks are all done.
- **The list is by whose turn it is:** 🚨 waiting for you, ⏳ saved and waiting for you to submit it, ⏩ waiting for
  an agent, and ✅ closed.
- **Previous and Next**, under the comments, go through the blockers in the order of the list. Answering a
  question stays on it, so that you can add a comment.
- **What was written on a question** is under its Comments box, oldest first, with each reply under what it's
  about. What you save there is also a comment (`gad comments list`), by `user`. It changes along with your
  answer, or goes when you reset it, until someone replies to it. After that it stays, and your next answer is
  a new one. An answer that was saved some other way, such as by a push, shows too, and has no comment.
- **Reset answer** takes back what was saved: the question is open again, and the tasks it holds up that
  haven't started are blocked again.
- **An older blocker** of kind `user` has nothing to pick, so it has a Save answer button. It's cleared, with
  your comment as its outcome, and can't be reset from the page.
- **Something outside the plan** isn't yours to settle, so Clarify, New option and Check now ask an agent.
  Each adds a High task to the plan, such as `Check now: the release is out`, with your comment in it. Picking
  another changes that task, and Reset answer deletes it, until an agent starts on it.
- **Copy prompt** is for a blocker that isn't a question, so it can't be submitted. It copies a request to explain
  it, to paste into any agent, and saves nothing.

If the question or what you asked an agent changed after the page loaded, or a task has started on your
answer since, nothing is saved, and the page shows how it is now.
Each answer is in `gad changes list`, with the actor `user` and the command `serve`. The markdown file gets
it at the next `gad sync push` or `pull`. There's no login: gad answers only on 127.0.0.1, and refuses
changes sent by other web sites.

#### Running it in the background

```sh
gad daemon start     # now and at each login; prints the page's address
gad daemon status    # whether it runs, its address, version and log
gad daemon stop      # stop it, and don't start it at login any more
```

The daemon is an ordinary `gad serve` that launchd (Mac) or systemd (Linux) starts, and starts again after a
crash. It answers on 127.0.0.1 only.

- **It shows the database that repos share,** `~/.config/gad/gad.db`, whatever folder you start it from. For a repo
  with a database of its own, run `gad serve` there.
- **It has no checkout,** so it shows no plan's files and starts no agents. You can read plans and answer questions, and
  an agent picks up your answers when it next looks for work. For files and "Submit to agent", run `gad serve` in the
  plan's repo. While the daemon has the default port, that one takes the next free port and says which.
- **The port** is `--port`, else `serve.port` in the global config, else 4321. Run `gad daemon start` again to change
  it, or to restart the daemon. If the port is taken, `start` fails and changes nothing.
- **It has to be an installed release,** and restarts after an update like any `gad serve`. It doesn't look for updates
  itself: your other gad commands do that.
- **Its log** is `~/.config/gad/logs/gad.log`. What it prints before that's open is in `daemon.err` beside it on a Mac,
  and in `journalctl --user -u gad` on Linux.
- **On Linux it stops when you log out,** unless you run `loginctl enable-linger`.
- **In WSL** it needs systemd, which `/etc/wsl.conf` turns on (`[boot]`, `systemd=true`). it's the same unit as on any
  other Linux.

#### Building the page

A gad built from source has the page only if it was built first, which needs Node 22.12 or later:

```sh
make ui gad            # build the page (ui/ → go/api/dist), then the gad that embeds it
gad serve          # serve it in dev mode, which keeps up with the checkout's code
```

**Dev mode.** A gad built in a checkout of this repo always serves in dev mode, and says so when it
starts; an installed gad never does. Without Node, it shows the page as last built instead.
`GAD_SERVE_PLAIN=1` turns dev mode off for one run. The address is different in each worktree: `bin/wt` gives each one 10 ports of 8000-8999, the first 10 to the main checkout, and
keeps them in its `.config/gad/env`. The page is on the first and gad's API on the second
(`docs/local_gad.md`, "The ports"). `--port` moves the page for one run, and `--db` and `--dir` work as
in an installed gad, but `--port 0` doesn't. A change in `ui/` reloads the page; one in `go/` rebuilds `gad` and restarts it
first, and a build error shows in the page while the last gad that built keeps answering.

#### Agents in `gad serve`

"Submit to agent" runs Claude Code (`claude -p`) on this machine, with your login, so it uses your Claude plan's
limits.

- **It can only read:** it has the tools to read and search files in the checkout you run `gad serve` in, and not
  its shell, edits, the web or your MCP servers. Files that often hold secrets, such as `.env`, are closed to it.
  gad saves what it replies, after checking it.
- **Your answer wins:** answering a question, or changing it some other way, while an agent works on it means that
  the agent's reply isn't used.
- **A review never changes your answer.** It says what it found, and files at most three new questions, numbered after
  the one it's about (1.5B). They hold up the tasks that need them, but not one that has already started.
- **It stops** when you press Stop, after 5 minutes, and with `gad serve`, which in dev mode also restarts on a
  change in `go/`. What you wrote stays, so you can submit it
  again.
- **It isn't offered** without `claude` on your PATH, outside a git checkout, or for a plan of another repo, since
  the agent would read the wrong code.

What the agent did is in `gad changes list` (actor `agent`, command `serve`) and its replies are in
`gad comments list`.
The API's port shows the page too, without live reload: dev mode builds that copy (`make ui`) when
it starts or rebuilds gad, if it's missing or older than `ui/`.

## Formats and rules

- JSON shape: `go/schema/plan.v1.json`, with an example in `go/testdata/plans/basic.json` (and its
  render, `go/testdata/plans/basic.rendered.md`). `sync push` and `pull` print
  `go/schema/plan-files.v1.json`, and `changes list` prints `go/schema/changes.v1.json`. Phases, notes,
  blockers and links mirror tasks: `go/schema/phase.v1.json`, `phases.v1.json` and
  `phases-{create,update,delete}.v1.json`, and the same for `note`/`notes`, `blocker`/`blockers`
  and `link`/`links` (`phases delete --force` adds the deleted tasks to `phases.v1.json`). `tasks next` prints `go/schema/next.v1.json`. The list
  output is `go/schema/plans.v1.json`; task output is `go/schema/task.v1.json` (`tasks get`, `create`,
  `update`) and `go/schema/tasks.v1.json` (`tasks list` and bulk output). Bulk input bodies are
  `go/schema/tasks-create.v1.json`, `tasks-update.v1.json` and `tasks-delete.v1.json`.
- Tables: `go/internal/store/migrations/`.
- Conventions for both: `docs/guidelines/schema.md`.
