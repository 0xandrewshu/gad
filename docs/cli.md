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
| `gad plans create [--slug s] < plan.md`              | Stores a new plan written as markdown ([below](#writing-without-a-file-markdown-on-stdin)) |
| `gad plans copy <plan> <new-slug>`                   | Saves a copy to try something in, when the user asks ([below](#a-copy-of-a-plan)) |
| `gad plans search [<plan>] "<text>"`                 | Finds text in a plan, or in this repo's active plans: each line that has it, and what it's a line of |
| `gad plans replace <plan> [json] [--all]`            | Changes a few words of a plan: `{"old": …, "new": …}`           |
| `gad plans convert [--slug s] [file]`                | Reads a markdown plan (file or stdin) and prints it as JSON     |
| `gad plans render <plan-id> [--section "<title>"] \| [json]` | Prints a stored plan, one section of it, or a plan document, as markdown |
| `gad plans validate <file.md>…`                      | Checks that markdown plans convert, store and round-trip, in memory; writes nothing (CI runs it on every plan) |
| `gad plans files [<plan-id>] [--dir plans]`          | Lists the plan's supporting files (`plans/*/<slug>-*`), whether each is one of the plan's artifacts, and its links to files that are missing; with no plan, every plan in the directory and the orphans, files that aren't an artifact of any plan (warnings, exit 0). Reads the disk, stores nothing |
| `gad sync push <dir>/<slug>.md`                      | Creates the plan from a new file, or merges the file's edits; rewrites the file |
| `gad sync push --all [dir]`                          | Pushes every plan file in the directory (default `plans`), all or none |
| `gad sync pull <plan-id> [--dir plans]`              | Writes the plan's markdown file from SQLite                     |
| `gad sync pull --all [dir]`                          | Writes the file of every active plan of the repo you're in, all or none |
| `gad serve [--port N]`                               | Shows the plans in a web page, at http://127.0.0.1:8989, until Ctrl-C |
| `gad daemon start` / `restart` / `stop` / `status`   | Keeps `gad serve` running in the background, also after a login ("Running it in the background", below) |
| `gad phases list <plan-id>`                          | Lists a plan's phases, in Task List order                       |
| `gad phases get` / `create` / `update` / `delete`    | As for tasks; a new slug renumbers the phase's tasks; `delete --force` takes its tasks too |
| `gad notes list <plan-id> [--kind k] [--task id]`    | Lists a plan's notes (every section's text), in plan order      |
| `gad notes get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"notes": […]}`), `--dry-run`    |
| `gad blockers list [<plan-id>] [--kind k] [--open]`  | Lists blockers, every plan's of the repo you're in without an ID (`--all-repos`); `--kind user --open` is what waits on you |
| `gad blockers get` / `create` / `update` / `delete`  | As for tasks; `update` with an `outcome` records an answer (a question or action) or resolves the blocker; `review` closes it |
| `gad links list <plan-id> [--kind k] [--task id]`    | Lists a plan's links, and related links to it from other plans  |
| `gad links get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"links": […]}`), `--dry-run`    |
| `gad artifacts list <plan-id> [--kind k] [--task id]` | Lists a plan's files and web pages, in label order             |
| `gad artifacts get` / `create` / `update` / `delete` | As for tasks: single or bulk (`{"artifacts": […]}`), `--dry-run`. `create` gives the label (`note-1`, shown as Note 1); `--dir` is where files are looked for |
| `gad artifacts import <dir>`                         | Gives gad the text of each plan file in dir it has none of ([below](#moving-off-a-plans-repo)) |
| `gad comments list <plan-id> [--task id]`            | Lists what you and agents wrote on a plan's questions and blockers, oldest first |
| `gad comments get` / `create` / `update` / `delete`  | As for tasks: single or bulk (`{"comments": […]}`), `--dry-run`; a comment is named by its ID |
| `gad changes list <plan-id>`                         | Lists every change to a plan: who, where, which command, rows   |
| `gad changes undo <change-id>…`                      | Takes back what changes did, and keeps later work; `--of-session` for all of a session's ([below](#undo)) |
| `gad db backup-ls`                                   | Lists the copies of the database that gad made, newest first   |
| `gad db backup-restore <name>`                       | Puts one back in place of everything in the database ([below](#backups)); `--dry-run` |
| `gad db copy-global` / `set-config` / `clear-repo`   | A checkout's own database, for a migration that isn't released ([below](#config-database-and-logs)) |
| `gad workspaces list`                                | Lists where gad was run: each branch in a directory, when it was last used, and its tasks in progress |
| `gad workspaces get <workspace>…`                    | Prints one or more of them, by ID or slug                       |
| `gad machines list`                                  | Lists the computers gad wrote from, with their workspaces and tasks in progress ([below](#machines)) |
| `gad machines get <machine>…` / `update <machine>`   | Prints one or more, by ID or slug; `update` renames one (`{"title": …}`), `--dry-run` |
| `gad machines invite` / `join <server> <code>`       | On a server, a one-time code; on another machine, joins that server with it ([below](#one-server)) |
| `gad machines revoke <machine>`                      | On a server, stops a machine's token at once; its history stays, and a new join undoes it; `--dry-run` |
| `gad runs start <task or question>`                  | Says that you start on it, unless another agent has and isn't finished ([below](#several-agents-on-one-plan)); `--take-over`, `--dry-run` |
| `gad runs list [<plan-id>]`                          | Lists what agents started on, newest first (`--unfinished`)     |
| `gad requests create <json>`                         | Asks about plans, in words or to close, archive, combine or spin off ([below](#requests)); `--dry-run` |
| `gad requests list [<plan>]`, `get <number>`         | Lists requests by number (`--open`), or prints one              |
| `gad requests cancel <number>`                       | Takes back one that isn't finished; `--dry-run`                 |
| `gad tasks list [<plan-id>] [--phase id] [--status s]` | Lists a plan's tasks in plan order (`--kind todo` or `all`; `--blocked`, `--ready`); with no plan, every active plan's of the repo you're in (`--plan-status` and `--all-repos` for others) |
| `gad tasks next [<plan-id>]`                         | The task to work on next, and the ones passed over with their blockers; with no plan, one pick per active plan of the repo you're in (`--all-repos`), leaving out plans with no open tasks |
| `gad tasks start <task>`                             | Begins a task: marks it in progress, and prints all there is on it and the steps to take ([below](#working-on-a-task)) |
| `gad tasks finish <task> --log "…"`                  | Completes it with its Work Log entry, records the commit that has the work, and prints the next task |
| `gad tasks check <task>`                             | Says whether a finished task's code reached main ([below](#working-on-a-task)); changes nothing |
| `gad tasks get <task-id>…`                           | Prints one task as JSON, or several as a task list              |
| `gad tasks create [json]`                            | Adds a task, or every task in a bulk body                       |
| `gad tasks update <task-id> [json]`                  | Changes the task fields given                                   |
| `gad tasks update [body]`                            | Changes several tasks; each item has its `id`                   |
| `gad tasks delete <task-id>…`                        | Deletes tasks; or a bulk body on stdin, such as `list` output   |
| `gad tasks move <task-id> {"phase_id": …}`           | Moves an open task to a phase of another plan: copies it there, marks the original ⏩ and links the two (`replaced_by`), in one change; its open blockers go with it (an action for you stays, and holds up the copy), and blockers waiting on it are repointed. A `{"tasks": […]}` body moves several, all or none |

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
comment, change, change_item, workspace, run, all) lists an object's fields with their types and a one-line description;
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
  `CLAUDE.md`. A plan is stored before the ones that wait on its tasks, whatever their names, and blockers
  between the plans stay linked.
- **Pull** leaves out completed and archived plans, even when you name a directory. It covers the plans
  `gad plans list` does: in a git repo, that repo's and any with no repo recorded; outside one, every repo's.

## Writing without a file: markdown on stdin

A plan can be written straight to gad, whole or one part at a time, with the sections and labels
that a plan file has. `gad help markdown` is the short version of this.

```sh
gad plans create < plan.md                                 # slug: <Created>-<title>, or --slug
gad tasks get 2026-12-01-demo:1.2 --markdown > task.md     # edit it, then
gad tasks update < task.md
gad tasks create 2026-12-01-demo:2 < new-tasks.md          # into phase 2
gad plans search 2026-12-01-demo "archive folder"          # which tasks and notes have it
gad plans render 2026-12-01-demo --section "Project Background" > section.md
gad notes update < section.md
printf '## Work Log\n\n### Task 1.2\n\n- Done.\n' | gad notes create 2026-12-01-demo
gad plans replace 2026-12-01-demo '{"old": "archive folder", "new": "archive repo"}' --all
```

A task is a heading and labelled lines, in any order. Several in one input are saved together, or not at all.

```markdown
### Task 1.2 — Review it <!-- gad:task:<id> <version> -->

**Status**: TODO
**Priority**: Medium
**Waits on**: 1.1, B1, other-plan:3.1, 2026-12-10, "the vendor's reply"
**Brief comments**: one line
**Design**: …
**Relevant files**: …
**Unknowns / risks**: …
**Verification**: …
```

- **Left out or empty:** a line that's left out stays as it was. An empty one clears the field, and
  an empty **Waits on** means that the task waits on nothing.
- **Waits on** takes what the Blockers table does: tasks, questions and actions (B1), either of them
  in another plan, a day, and in quotes what's outside gad. Taking one off removes it; it doesn't
  resolve it.
- **A new task** has no comment in its heading, and no number is needed: `### <title>` gets the
  phase's next one. **Blocks** names tasks of the plan that are to wait on it.
- **Entry** stands for the four fields in a task whose Task Breakdown entry has labels of its own.
  It's free text up to the end. Once it has only the four labels, it's stored as fields.
- **Sections:** a part that starts with `## <title>` is the whole section, so a block of text that you
  take out is deleted. `notes create` adds to the end of a section, or makes the section. Blockers,
  Links and Artifacts have their own commands.
- **The version** in the first line is the plan's when you read the part. gad compares with the plan
  as it was then, so only what you changed is saved, and what others changed since is kept. When you
  both changed the same field or note, nothing is saved, and the error ends with the part as it is
  now. A part with no version is refused in the same way.
- **In a new plan,** write each wait once: `Waits on 1.1, B1` in Brief comments is enough, and the
  Blockers, Links and Artifacts sections may be left out. stderr lists what each task waits on.

## Plan status

Each stored plan has a `status`: `active` while it's worked, then `completed`, or `archived` when it
stopped unfinished. `/plan-complete` sets it; the plan stays in `gad.db`, with its files. The markdown has no line for it, so a push never changes it, and neither does any other save:

```sh
gad plans update <plan-id> '{"status": "completed"}'   # the only way it changes
gad plans list --status active                          # filter; no flag lists every status
gad sync pull <plan-id> --dir /tmp/plans                # a closed plan needs --dir
```

`sync pull` of a completed or archived plan without `--dir` is refused, so a closed plan's file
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
a Claude artifact. gad stores what it's called and where it is, and for a file, its text. It belongs to
the tasks in `task_ids`, or to the plan as a whole when that's empty.

- **Its label** is a short link: `note-1` shows as Note 1. Each kind (`log`, `mock`, `note`,
  `research`, `task_doc`, `todo_doc`, `link`) counts on its own through the plan. No command
  changes a label, and a deleted one isn't given out again.
- **Its target** is a path relative to the plan's file (`notes/x.md`), so it still works after the
  plan and its files move to another folder, or an http(s) URL.
- **Its kind** comes from the file's folder (`notes/` is `note`), and is `link` for a URL, unless you
  give one. It's part of the label, so it can't change either.

- **A file's text** can go with it: `"text"` in `create`, up to 1 MB. gad keeps it in the database, so every checkout
  and the page have it, and an edit is a change like any other: `changes undo` puts the old text back, and a copy of
  the plan gets its own. A file gad has no text of is read from the plans directory (`--dir`). `get --text` reads it,
  with its `file_version`. `update` with `"text"` must give that `"file_version"` too, and is refused when the text
  has changed since, so two edits never lose one.

```sh
gad artifacts create '{"plan_id": "basic", "title": "The page", "target": "https://claude.ai/artifact/abc", "kind": "mock", "task_ids": ["1.2"]}'
gad artifacts create '{"plan_id": "basic", "title": "Design", "target": "notes/basic-notes-design.md", "text": "# Design\n…"}'
gad artifacts get basic:note-1 --text          # {"artifact": {…, "text", "file_version", "file"}}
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

Two branches can each add a Note 2 when they use different databases (a checkout with its own, or
another computer). After merging them, make one of them the next free number in the table and push;
every other database takes the new number from the file.

**Orphans** are files in `logs/`, `mocks/`, `notes/`, `research/`, `tasks/` and `todos/` that aren't an
artifact of any plan, stored or in the same directory. After a `gad sync push`, gad warns on stderr with
how many each folder has, and how to link them; the push itself isn't affected. `gad plans files` lists
them. Only a note or research file may belong to no plan: write `gad:no-plan` in its first five lines (in
an HTML comment, say) and it isn't counted.

The push also names each Claude Artifact (`https://claude.ai/artifact/…`) that's in the plan's text but isn't an
artifact of any plan, with the command that links it. Other web pages may only be mentioned, so it
doesn't look for those. `--keep-version`, which `make dev` uses to load every plan, gives neither warning.

## Blockers and links

A **blocker** is something a task waits on: another task (in any plan), the user, or
anything else (`external`, with a title). What only you can settle is a blocker of its own: a **question**
(kind `user_question`), with its options and later your answer, or an **action** (kind `user_action`), with the steps to
take. Each has a number that never changes (B1, B2), what to look at first, and any number of tasks that wait on it. It can wait on tasks and other blockers itself, and then it isn't your turn
yet. Both can be in another plan. An open one that something waits on can't be deleted, only resolved (a question's outcome is then `Dropped: <why>`).

A question or action has a `status`: `not_ready` (waits on something), `open` (yours; `step` `failed` if a review
couldn't finish), `ready` (replied on the page, not sent), `review` (an agent's; `gad tasks next` offers it), `done`
or `dropped`. Only a review closes it, and its tasks stay blocked until then: `{"outcome": "A: …", "review": "what you
checked"}` records and closes in one call, `{"outcome": null, "review": "…"}` asks again (once), and
`{"resolved_at": null}` reopens.

While a task has an open blocker it's 🚫 Blocked, and
gad keeps that status in step: a write that adds an open blocker moves its ⬜ or ⌛ task to 🚫,
and when the last one closes (its task ✅ or ⏩, or resolved by hand) the task goes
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
gad blockers create '{"holds": ["00000000-0000-7000-8000-000000000004"], "kind": "user_action", "title": "approve the schema"}'
gad blockers list --kind user --open

# What to work on next: 2B.1, with 1.2 passed over and its blocker listed.
gad tasks next 00000000-0000-7000-8000-000000000001

# Record that it's done, review and close it: resolved_at is set, 1.2's Work Log gets an entry, and 1.2 is ⬜ again.
gad blockers list 00000000-0000-7000-8000-000000000001 --open |
  sed 's/"outcome": null/"outcome": "approved", "review": "Read the schema."/' | gad blockers update

# A related link to text gad doesn't store.
gad links create '{"plan_id": "00000000-0000-7000-8000-000000000001", "kind": "related", "to_ref": "PR #12", "title": "the API change"}'
gad links list 00000000-0000-7000-8000-000000000001
```

In markdown the two are tables at the end of the plan, one row each, with the row's ID in a
comment, and the questions and actions are entries under the first. The Brief comments' `Waits on 2.1, B1` (or `3 blockers, incl.
plan-b`), a ⏩ cell's `Moved to plan-b:3.2`, and the header's **Origin** and **Related Plans**
are drawn from them by `render` and skipped by `convert`:

```markdown
## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 2.2 | 2.1 | task | | open |
| 3.1 | plan-b:1.1 | task | | open |
| 4.1 | — | external | Not before 2026-12-04 | open |
| 4.2 | — | external | prod deploy + 7 days | resolved 2026-11-30: soak passed |
| 4.3 | plan-b:B2 | user_action | | open |

### B1 — Approve the schema

**Kind**: user_action
**State**: open
**Holds up**: 2.2, 2.3
**Waits on**: 2.1

1. Read the migration.
2. Say whether it can go in.

**Relevant files**: `migrations/00009.sql`

## Links

| From | Kind | To | Note |
|------|------|----|------|
| plan | origin | plan-a | spun off |
| plan | related | PR #12 | the API change |
| 1.4 | replaced_by | plan-b:3.2 | moved |
```

State is worked out on render; only `resolved <date>: <outcome>` is read back, so a push with a
row or an entry changed to `resolved 2026-11-30: approved` resolves that blocker. A new entry needs only a title
and its **Kind** line: gad numbers it, and adds the ID. A row for a question or an action is only for one in another
plan, as 4.3 above has. One with a reply that no review has closed is `open: <the reply>`, and a question that was
sent back `open: Clarify: <what's unclear>`.

Older files have a row of kind `user` for each action, and each question as a `**Decision:**` row of the Task List, with
its number there. A push reads both and writes them as entries, and a question keeps that number: `### 1.2 — Keep it?`

## Comments

A **comment** is something you or an agent wrote on a task or a blocker. A question is a
blocker, so a comment on one has its `blocker_id`. A comment may reply to another one, and then has its `parent_id`.

```sh
gad comments create '{"task_id": "basic:1.2", "body": "Option B needs a migration."}'
gad comments create '{"parent_id": "<comment-id>", "body": "Then A."}'   # on the same task
gad comments list basic --task 1.2
```

- **gad fills in who posted it and where:** actor, agent, session, host, repo and directory. Without
  `--actor` or `GAD_ACTOR`, a coding agent's actor is `agent`.
- **`blocker_id`** can be any blocker but one that waits on a task: comment on that task.
- **Your answers on the web page are comments too,** of the kind `answer`, or `send_back` for a question you
  sent back (Web page, below). Those posted with the command are of the kind `comment`.
- **Only the body can change.** Deleting a comment deletes its replies, and deleting a task, a blocker or a
  plan deletes the comments on it. They stay in `gad changes list`.
- **They're only in the database.** The plan's markdown doesn't have them, so a push or a pull doesn't touch them,
  and another database doesn't see them. `GET /api/plans/<slug>` has a question's comments as `replies`.

A task's `comments` field is something else: its Brief comments.

## Task Breakdown fields

A task's Task Breakdown entry is stored as four markdown fields on the task: `design`,
`relevant_files`, `unknowns` and `verification`. `convert` reads them from an entry that is one
task (`### Task 1.2 — …`) holding only those labels, each once, in any order:

```markdown
### Task 1.2 — Review it

**Design**: Add the four columns; no backfill.
**Relevant files**: `go/internal/store/save.go`
**Unknowns / risks**: None.
**Verification**: go test ./internal/store
```

The heading stays a note, since it often isn't the task's title. When it is, a new title from `gad tasks update` changes it too. Any other entry (for a phase or
several tasks, with labels of its own such as `**Decision (…)**:`, or with text before the first
label) stays one note, word for word. If it has some of the four labels, gad warns, and says why they aren't read. A task has fields or such a note, never both. `render`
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
bulk, and also take markdown ([above](#writing-without-a-file-markdown-on-stdin)), where a whole section can be reordered.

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
`unknown`), which command, and every row it created, updated or deleted, with the row as it was
afterward: plans, phases, tasks, notes, blockers, links, comments and artifacts. Nothing is ever pruned, and a plan's history outlives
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

In a git repo, a change also has its **workspace** and the commit checked out. A workspace is one branch, checked out in one
directory of one machine, such as `mac_code-shop-search_feat-search`. gad adds it at the first change made there, and never deletes it. A
renamed branch or a moved folder gives a new one; a new hostname doesn't, since the machine stays the same (below). During a rebase it's the branch being
rebased, and on a detached HEAD there's no branch. What you save on the page has the checkout that `gad serve`
runs in, as it is at that moment. `gad workspaces list` shows the repo's workspaces, last used first (`--all-repos` for every repo's), with the
tasks that were started there and are still in progress, and whether the folder and branch are still there.
They stay in the database, and never go into a plan's markdown.

<a id="machines"></a>
Each change, workspace, run and comment also names its **machine**. The first write from a computer makes
`~/.config/gad/machine.toml`, with the machine's ID and its name from the hostname, and adds the machine to the
database (taking the one an upgrade made for its hostname, if there is one). From then on the ID says which machine
it is, so a hostname that changes with the network doesn't make a new one. Don't copy `machine.toml` to another
computer: the two would be one machine. `gad machines list` shows them, `gad machines update <machine>
'{"title": "Laptop"}'` renames one, and `gad changes list --machine <machine>` shows what was changed on one.

Several machines can share one database through a gad server: see [One server for several machines](#one-server) below.

```sh
gad tasks update <task-id> '{"status": "completed"}' --actor alice
gad changes list <plan-id>                        # {"changes": [...], "change_items": [...]}
gad changes list --session "$CLAUDE_CODE_SESSION_ID"   # what this session changed, in every plan
gad changes list <plan-id> --host laptop --user me     # also --agent
gad changes list <plan-id> --branch feat/search        # also --commit a1b2c3d
gad changes list --workspace <workspace>               # what was changed there, in every plan
gad changes list --machine <machine>                   # what was changed on that computer, in every plan
gad workspaces list
gad plans get <plan-id> --as-of <change-id>       # the plan right after that change
```

The first write to a database that predates history records every stored row as one `baseline`
change. A write made outside gad (the `sqlite3` shell) is recorded by the next gad command, as a
change of its own with command `outside gad`.

### Working on a task

```sh
gad tasks next 2026-12-01-demo               # what to work on
gad tasks start 2026-12-01-demo:1.2          # {"task", "notes", "artifacts", "waited_on", "steps"}
git commit -m "Cache the results"
gad tasks finish 2026-12-01-demo:1.2 --log "Results are cached for 5 minutes. The new test in cache_test.go passes."
```

The rules for working on a task are in what these commands print, so an agent follows them without a plan's file. `finish` needs a
log entry, which becomes a dated bullet under `### Task 1.2` in the Work Log (`--log -` reads it from stdin). It works on a task that
was never started, too.

`finish` records the commit that has the work, so that others can find it: `gad changes list <plan> --commit a1b2c3d`. That's the one
checked out. While the checkout has uncommitted changes, it would be the one before the work, so `finish` is refused. Commit first, name the
commit (`--commit HEAD`, when the changes aren't the task's), or say that the task has no code (`--no-code`, which records no commit).

A finished task stays finished on every branch, though its code may not be on `main` yet. So a task that's completed carries
`worked_in`: when it was finished, the session, host, checkout, branch and commit (`tasks get`, `list`, and the plan's page). One
in progress carries where it was started. `start` lists the tasks that the new one waited on in `waited_on`, with theirs: that's
where the code it builds on is. A task finished before gad kept workspaces and commits shows what there is, and one stored already finished, by an import or a
copy, has no branch or commit: they'd be the store's, not the work's.

`gad tasks check <task>` says whether a finished task's code reached main, as the checkout it runs in sees it: `main`,
`this_branch`, `other_branch` or `unknown`, with what it looked at. PRs here are squashed, so git is asked whether `main` has a
commit with the changes of the task's branch up to its commit, or up to a later commit of that branch, and then whether
`main`'s files have its changes. Then GitHub (`gh`, unless `--no-github`) for a PR of the branch that merged after the task was
finished. Nothing is fetched, and it changes no task. That the code arrived doesn't mean that it works.

`gad config init --repo` prints the lines for another repo's `AGENTS.md` that tell agents to work this way.

### Several agents on one plan

An agent says what it starts on before it works: `gad tasks start <plan>:1.2` for a task, or `gad runs start <plan>:B1`
for a question or action whose reply is in review. gad keeps a log of that, with the session and the workspace, and looks
at the last start on the same thing first:

| The last start                                            | What happens                                                     |
|-----------------------------------------------------------|------------------------------------------------------------------|
| There's none, or that work is finished                    | It goes on, and the start is logged                              |
| By the same session                                       | It goes on                                                       |
| By another one, at most 5 minutes ago, not finished       | It's refused, and told to take something else                    |
| By another one, longer ago, not finished                  | It's refused, and told to ask you. `--take-over` is for your yes |

Looking and logging are one transaction, so of two agents that start at once, one is refused. Nothing is assigned: a task is finished when
it's no longer in progress, and a question when it has changed. `gad tasks next` passes over what others have, so an agent that looks for any work asks you only
when nothing else is left.

- **`gad tasks update` with `{"status": "in_progress"}`** is checked the same way. A `sync push` that does it is saved, with a warning.
- **You're never held up,** on the page or with the session `human`.
- **The agents of `gad serve`** are in the log too, also when they end. The page says when another session has a question, and you can
  start another agent on it there.
- **Asking a question again** after you sent it back needs the `updated_at` that the agent read, so that it can't overwrite what another one made of it.

gad can't see an agent that starts without saying so, or tell an agent from its subagents, which have the same session.

```sh
gad runs start 2026-12-01-demo:B1
gad runs list 2026-12-01-demo --unfinished
```

### A copy of a plan

Agents all work on one live plan. To try something without changing it ("try Elasticsearch in a copy"), the user asks for a
copy, and an agent makes it:

```sh
gad plans copy 2026-12-01-search 2026-12-01-search-elasticsearch   # --title "…" to name it
```

The copy is an ordinary plan with all of the original under new IDs: phases, tasks with their statuses, notes, blockers, links
and artifacts. A blocker on another plan's task still waits on that task. Its Origin is the original, and `plans list` gives it
`copy_of`. Comments and history stay with the original, and nothing flows between the two afterwards. Every command changes the
plan it names, so agents on the original don't know of the copy.

When the user keeps one, archive the other (`gad plans update <plan> '{"status": "archived"}'`). Archiving warns of the blockers
and links in other plans that still point at it: if the copy goes on, point them at the copy, and carry over what's worth keeping
from the archived one. A change that should have been tried in a copy: copy the plan, then undo that session in the live one
([below](#undo)).

### Requests

The user asks for a plan to be closed, archived, combined with others or to spin off some of its tasks, or anything else in
their own words, on the Plans page or with `gad requests create`. An agent checks the request for issues and proposes the
changes, and gad makes them.

```sh
gad requests create '{"kind": "close", "plans": ["2026-12-01-demo"]}'
gad requests create '{"kind": "spin_off", "plans": ["2026-12-01-demo"], "tasks": ["3.2", "3.3"], "new_title": "Later"}'
gad requests create '{"action": "Update", "body": "Mark 1.1 done.", "plans": ["2026-12-01-demo", "2026-12-02-api"]}'
gad requests create '{"body": "Why does 2.1 wait on 1.3?"}'
gad requests list --open       # by number; get <number> for one
gad requests cancel 2          # one that isn't finished
```

`kind` is `close`, `archive`, `combine` (two or more plans of one repo), `spin_off` (one plan, with `tasks`), `update`,
`new_plan`, `general` (anything else) or `reopen` (completed or archived plans, made active again). Left out, it's the kind
the `action`'s first word says (archive, close, update, new, create or reopen), else general. The kind is what the user asked first, and steers what the check looks at: whatever it is, the
check may propose any change gad knows, to the plans the request is about, their parent plans and the plans it makes (a
close of a plan whose work was never done can ask, then archive it). Archive and update can be about plans of several repos, but only of a repo with a checkout on
this machine; new_plan and general about any plans, or none. A request in words is called by its first words until the
first check names it. `check_only` stops after the check. `folders` are more folders for its agent to read, each a folder on
this machine (stored with the home directory as `~`); see "What an agent reads" below. A plan with an open request is refused, whatever the kind; `reopen` refuses an
active plan, `update` and `general` take a plan of any status, and the other kinds refuse one that isn't active. A request's `status`
says whose turn it is, and `step` why or how far: `review` (an agent's: `queued`, `checking`, `applying`), `open` (yours:
`questions`, `draft`, `failed`), `ready` (you replied and haven't sent it), then `done` (`changed`, `unchanged`) or
`dropped`. It
keeps the slugs its plans had, outlives them, and has no history of its own: `gad schema request` lists its fields.

**What an agent can do.** Its Claude Code has a full shell, as you, and Read, Grep and Glob. It can do whatever you
can on this computer (README, "Security"). Its `gad` is the server's own, with the server's database. The limits below
are on Read, Grep and Glob, and on whose `AGENTS.md` it's given: the shell reads past them.
It reads the checkout
`gad serve` runs in, the checkouts of the request's plans' repos (and takes in their `AGENTS.md`), and the folders that
`agents.read_dirs` (such as `["~/code"]`: in the global config, or a trusted repo's, which replaces it; relative to the
repo root there) and the request's `folders` name. A `read_dirs` folder is read whole, so the agent can list it, but in
every git repo inside it, at any depth (not through links), `.git` and what git ignores stay closed: gad
asks git about each repo before every run, and refuses a folder with more than 500. A folder inside a checkout (below
the home folder), such as `~/code/gad/docs`, also has what that checkout ignores in it closed, and one that checkout
ignores stops the run. A request's `folders` (from
`gad requests create` or the API; the page has no field for them) are read only as the checkouts in them, up to three
levels down, at most 50. Its prompt lists each folder and the repos found in it. Everywhere, `.git` and `.env` files stay
closed.

`gad serve` checks each queued request about its repo's plans, in the same queue as the questions, so two agents work at a
time. gad gives the agent the plan, what points at it, its copies, agents working on it, where its tasks
were finished and whether that code reached main (asking GitHub with `gh` itself), and where code and docs mention it. Its
reply is saved on the request: each thing it checked, `fine` or `fix`, as a comment, and each question for the user as
one of the request's blockers, numbered B1, B2 within it, with options and a recommendation. An agent can file a question
or an action on a request itself too: `gad blockers create '{"request_id": "16", "kind": "user_action", "title": "…"}'`.
A request in words (update, new_plan, general) is checked with the open plans listed: its agent explains in a note,
proposes changes to plans (adding tasks with the `task` change), makes a plan (`new_plan` and its tasks, recorded on the
request with the role `new`), or closes or archives one; when it proposes changes it writes the note "What changes, plan
by plan", with a `diff` block per plan. The agent's notes and the pages it links to are the request's artifacts (a second
check gives a note of the same title its new text):
`gad artifacts create '{"request_id": "16", "kind": "note", "title": "…", "text": "…"}'`, read back with
`gad artifacts get r16:note-1 --text`. Both print the request, so a batch of them is for one request. With an open blocker the request is `open` (`questions`); with none, one that only checks is `open` (`draft`) when it
proposes changes, and another keeps them for gad to make. A request that's cancelled stops its check, and a check that a stopped gad had started starts again.

The user answers each blocker on the page, as in the Blockers tab: `POST /api/requests/<number>/blockers/<B1>/answer` with
an `option` and a `comment` saves "B: Wait. <comment>" as its outcome, and answering again changes it.
`…/blockers/<B1>/send_back` with a `comment` asks for it to be clarified or changed, and `…/blockers/<B1>/comments` with a
`body` comments on it. Once each blocker is answered or sent back, `POST /api/requests/<number>/submit` queues the request
for another check, which gets the answers, takes up what was sent back, and asks only about what's new.

A request that only checks (`check_only`) is a draft: when its check proposes changes, it's a `draft` and keeps them,
and gad makes none until the user applies them with `POST /api/requests/<number>/apply`, or drops them with
`…/discard`, which drops it. Both take the request's `updated_at` as the page showed it, and
change nothing when another check has replaced the drafts since. When a plan changed since the check, apply changes nothing and
says to check it again: `…/retry` queues another check. Any other request is carried out automatically once no blocker
is open.

`GET /api/requests/<number>` gives the page what its Request tab shows: `counts` for the Summary's cards (plans with a
draft, open blockers, messages, artifacts), the `lead` line, the `messages` newest first, the blockers in `groups`
(Ready for you, Needs review, In review, Done, Dropped, and Outside this request: the open questions and actions of the plans it's
about), and the `artifacts`, its notes and links and then its plans.

The user can write on a request too, also once it's done: `POST /api/requests/<number>/comments` with a `body`. An agent
answers each message, as a reply to it, with the request, its plans, what its checks found and the conversation so far.
A message that comes during a check waits for the check to end. `GET /api/requests` lists the requests, and `GET /api/requests/<number>` has one with its comments and
issues.

With no open issue, gad makes the changes itself, in one transaction, and the request is `done`. It takes only the kinds
it knows (a plan's status, a task's status, a note, a to-do, a link and a blocker) and only for the plans the request is
about, but for links and blockers. A close completes and an archive archives. If a plan changed since the check, it's
checked again; if gad can't make a change, the request fails and nothing changes. Each change is a `step` comment, and the
history names the request: `gad changes undo --request <number>` takes it all back. Code and docs aren't edited: the check
makes to-dos of them, with the files and lines.

What a close or an archive checks is the same text as `/plan-complete` has (`go/api/steps/`, kept the same by a test). A
close writes a `Child Plan: <title>` section in the parent plan, or in the plan itself when it has none. A question that
an agent asks without options is still an issue, for the user to answer in words.

**On the page.** The Plans page has a check box on each plan that isn't closed and has no open request (drafts and failed ones aside). With plans
picked, its bar offers Close, Archive, Combine (plans of one repo) and Spin off tasks (one plan, with a phase's box picking
its tasks). The dialog makes one request for each plan to close or archive, and one to combine or spin off, and can ask
only for a check. A request is titled by its action and target: "Close: Plan files and URLs", "Combine: 2 plans". The
Requests page (`/requests`) lists the requests in tables by whose turn it is, with "+ New request" opening the form in a
drawer. A request's own page has the issues with their options, what the agent checked, what gad did, and Cancel, Undo and
"Submit to agent", which sends the answered ones and tries the failed ones again. The bar's count is what waits on the user. The API: `POST /api/requests`, and `POST
/api/requests/<number>/cancel` and `/retry`. `GET /api/plans` gives each plan its open `request`.

**Undo by an agent.** When later work is in the way of an undo, the Undo dialog on the Activity and Requests pages offers
"Ask an agent to undo" (`POST /api/undo/ask` with the changes). That makes a request of kind undo, checked like the others:
the agent gets what's in the way, keeps the later work or asks, and proposes one `undo` op (status `later` or `old`) with
the changes that give the later work its place. gad makes them all at once or none. When nothing is in the way anymore by
the time it's checked, gad undoes it with no agent. Until it's done, the entries and the request it covers say "Undo asked"
in place of an Undo button. Without Claude Code, the dialog gives the `gad changes undo` command instead.

**Combining.** A combine's check proposes one `new_plan` (titled `new_title` when the user gave one, else the agent's
title, with the plans as its origin, in their repo) and a `move_task` to it for each open task or decision. gad moves each
as `gad tasks move` does, into the phase of the same number, which it makes with the old phase's title when the new plan
has none. A decision in the Task List is a question: it moves with what waits on it, and the original is dropped as moved.
Questions and actions still open in the combined plans move too, since an archived plan takes no answers. Then the plans
are archived. The changes after `new_plan` may write in the new plan, but not change its status. It all undoes as one.

**Spinning off.** A spin-off's check proposes the same `new_plan` and a `move_task` for each task the user picked; gad
refuses to move a task they didn't pick. A question moves only when the agent moves it. The plan it came from stays open,
with a related link to the new plan, and what waited on a moved task waits on its copy.

### Undo

```sh
gad changes undo <change-id>                      # or several, undone together
gad changes undo <plan> --of-session <id>         # everything that session changed in the plan
gad changes undo --of-session <id> --dry-run      # in every plan; shows what would change, and saves nothing
```

An undo takes back only what those changes did. A field goes back if it still has the change's value, an added row
goes, and a deleted one comes back with its comments, blockers and log entries. A task whose number was taken
meanwhile gets the next free one. Code isn't touched, so the output lists the tasks that were started or finished
since, with their commits: check those.

**When later work is in the way,** such as a field that was edited again, or an added task that another one waits on
now, nothing is saved. gad lists each place, with both values, and you choose:

- `--resolve=later` keeps the later work and undoes everything else. An added task that later work needs stays.
- `--resolve=old` puts the old text back over later edits. It never removes rows that were added later, so those
  still stop it.

A status that gad set by itself (🚫, or back from it) is never in the way: gad works it out again.

The undo is a change too, with the command `changes undo`, so it can be undone with its own ID. In `gad changes
list`, an undone change has `undone_by`, the change that undid it. If that one is undone as well, the first is in
effect again. The very first change of an old database, `baseline`, can't be undone. An agent undoes its own session's
changes when it needs to, and others' only when you ask.

<a id="one-server"></a>
### One server for several machines

One machine, the server, keeps the database and runs `gad serve`. Every other machine joins it once and from then on
sends its commands there, so agents on a laptop and on a desktop work on the same plans. Each change still names the
machine, workspace and session it came from.

1. **Make the server reachable.** `gad serve` listens on 127.0.0.1 only. Either put a TLS reverse proxy in front of it (Caddy, nginx or any other that terminates https), and list the name it
   passes on in the server's global config, so gad answers to it:

   ```toml
   [serve]
   hosts = ["box.example.com"]
   ```

   or, with no proxy, open an SSH tunnel from each other machine (`ssh -N -L 8989:localhost:8989 box`) and use
   `http://localhost:8989`, which needs no `serve.hosts`.
2. **Invite.** On the server, `gad machines invite` prints a one-time code (it expires after an hour, or `--expires`
   from 1m to 168h). Pass it over by hand. Anyone with the code can join until it's used.
3. **Join.** On the other machine, name the server in its global config, `~/.config/gad/config.toml`, and pick it:

   ```toml
   [server]
   name = "box"

   [servers.box]
   url = "https://box.example.com"   # or "http://localhost:8989" through the tunnel
   ```

   then run `gad machines join box <code>`. It sends the machine's ID and name, from `~/.config/gad/machine.toml`, and
   keeps the token the server answers with in `~/.config/gad/servers.toml` (mode 0600); the server keeps only its
   hash. To use the server only for some commands, leave out `[server] name` and set `GAD_SERVER=box` for them, or
   pick it in a trusted repo's `.config/gad/config.toml`.
4. **Name it.** The server calls a machine by its hostname. On the server, `gad machines update <machine>
   '{"title": "studio"}'` renames it everywhere, history included.

**What runs where.** Through a server, gad sends the command and what it read to the server, which runs it on its
database and answers with what the command prints, so its output, errors and exit codes are the same. What the
command reads or writes on this machine stays here: `sync push` reads the plan files here and `sync pull` writes them
here, `artifacts --dir` reads its folder here, and the session, checkout, branch and commit are this machine's. These
go through a server: `plans` (but `copy`, `delete` and `files`), `phases`, `tasks`, `notes`, `blockers`, `links`,
`comments`, `artifacts`, `runs`, `workspaces`, `changes list` and `changes undo`, and `sync push` and `pull`.
`requests` and `plans copy`, `delete` and `files` refuse, as do the `machines` commands, which run on the server's machine; `--db` with a
database here runs any command on that database instead. `config`, `db`, `serve`, `daemon` and `update` are
about this machine, and never go to the server.

Each call carries the machine's token, and the server takes the machine from it, never from what the client says;
`GET /api/v1/machines/me` names it. Before its first call, gad checks that the server answers its protocol (`GET
/api/version` lists them), and if not, says which side to update. Update the server first: it keeps answering the
protocol before its own while the clients catch up. A body over 32 MB is refused before it's sent, and nothing is
saved. A call that times out (2 minutes) fails and names the server, but the server may have saved a write before it
answered: check the plan, or `gad changes list`, before trying it again. gad doesn't follow redirects to or from a
server. Both sides log each call with the same `request_id`.

**Revoking.** `gad machines revoke <machine>` on the server stops a machine's token at once (a lost laptop): its
calls are refused, naming it. The machine and its history stay, and it can come back by joining again with a new
code. A machine that lost its token joins again the same way, keeping its ID, name and history; the old token stops
working.

**The page.** The server's page lists every machine under Machines (`/machines`), and names the machine first
wherever work is shown: on the plans list, with a filter, on a plan's summary and task list, and on Activity, with a
filter. It doesn't do everything yet:

- It needs no token: anyone who can reach it through a listed name can act as you on it. Keep it on a private network.
- An agent it starts runs on the server's machine, with that machine's checkouts and Claude login, whichever machine
  the browser is on.
- Requests are made and run on the server's machine only.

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

Precedence, highest first: a flag (`--db`, `--actor`), an env var (`GAD_DB`, `GAD_SERVER`, `GAD_ACTOR`,
`GAD_LOG_LEVEL`, `GAD_API_PORT`), the repo layer, the global layer, the built-in default. A relative
path resolves against its own layer's root: the global dir, or the repo root.

```sh
gad config init          # writes ~/.config/gad/config.example.toml, and config.toml if missing
gad config init --repo   # writes <git root>/.config/gad/config.toml, and prints lines for AGENTS.md
gad config show          # settings (each value and its source), and runtime (paths, and which gad this is)
```

The keys: `db.path`, `server.name` (with `[servers.<name>] url`, global only: "The database", below), `log.level`, `log.max_size_mb`, `log.max_backups`, `identity.actor`,
`plans.stale_after_days` (when `gad plans list` calls a plan stale; default 14), `serve.port` (what
`gad serve` listens on; default 8989; a trusted repo's gitignored `.config/gad/env` can also set it,
as `GAD_API_PORT=<port>`, for one checkout alone), `serve.hosts` (global only: the names `gad serve` answers to
besides localhost, such as the one a TLS proxy in front of it passes on), `delegation.trusted_dirs` (global only), `agents.read_dirs` (the folders every request's agent reads, "What an agent
reads" above; a trusted repo's replaces the global one; its old name, `delegation.read_dirs`, still works, with a warning) and
`binary.path` (repo only), and `update.auto` and `update.check_hours` (global only; "Updates", below). Every one is described in `docs/config.example.toml` (a copy of
`go/internal/config/config.example.toml`, which a test keeps in step) and
`go/internal/config/repo.example.toml`. An unknown key, or a malformed file, stops every command
with exit 1. `plans.repo`, from before gad kept plans' files itself, still loads, with a warning ("Moving off a plans repo").

**The database.** `--db` picks the SQLite file; `--db repo` is the checkout's own, `.config/gad/gad.db`
beside its `.config/gad/config.toml`. Without it, gad uses `$GAD_DB`, then `db.path`, then
`~/.config/gad/gad.db`. So every repo and checkout shares the global database unless its
`.config/gad/config.toml` sets one of its own. This repo shares it too; a branch with a migration
that isn't released runs the checkout's own binary with `serve --db repo`, or sets `db.path` for a while (`docs/local_gad.md`, "The database").
`gad db` manages that database: `copy-global` fills it with a copy of the shared one (`--force`
replaces one that's there), `clear-repo` deletes it, and `set-config repo|global` adds or takes out
`db.path` in the checkout's config.

A gad server on another machine is named in the global config, `[servers.<name>] url` (https, or
`http://localhost:<port>` through an SSH tunnel), and picked with `[server] name` there or in a trusted repo's
config, or `GAD_SERVER`. Of `db.path` and `server.name`, the one set closer to the command wins (`GAD_DB` over a
repo's over the global one), and a layer may not set both. While one is in effect, commands go to it, and one it
doesn't serve yet fails instead of falling back to this machine's database, unless `--db` names one ("One server for
several machines", below). `gad config show` prints `server.name`, its source and `runtime.server_url`.

```sh
GAD_DB=/tmp/plans.db gad plans get <plan-id>   # plan not found, until you create it there
```

The first write creates the database, its directory and its tables. Only an installed gad may
create or upgrade the shared one: a gad built in a checkout refuses, and says to run the command
with `GAD_DELEGATED=1 gad …`. To create another by hand, or apply new migrations to it, run
`make db DB=path`; the `make db` targets refuse the shared database.

### Moving off a plans repo

Before 2026-12, gad could keep a copy of a repo's plans in a git repo of their own (`plans.repo`), and plans' files
were only there. gad now keeps the files' text in its database, and copies, commits and pushes nothing. To move:

```sh
gad artifacts import ../old-plans --dry-run   # what it would take, what it skips and why, and the files no plan names
gad artifacts import ../old-plans
```

It takes the files of the repo you run it in, by its current name. Check the dry run's list of files no plan names: a plan
stored under an older name of the repo needs `--all-repos`. An import isn't a completeness check, so compare that list
with the old repo before you rely on gad alone. Then take `repo` out of `[plans]` in the repo's config: until then each
command warns that it does nothing. The old
repo is left as it is: gad no longer writes there, so it's a copy from the day you moved.

### Several repos in one database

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
`<database>.bak-v<version>-<time>` beside it, says so on stderr, and keeps the newest five copies.
To go back to the older gad, stop every gad, delete the database's `-wal` and `-shm` files, and move the copy over the
database: `db backup-restore` upgrades what it restores.
A gad built in a checkout never creates or upgrades the global database, since its migration may not be merged: only
an installed one does.
From then on an older gad refuses it, reads
included, with `is at version 3, but this gad only knows versions up to 2`: update the older gad.

#### Backups

Before its first write of each day (in your time zone), gad copies the database to `<database>.bak-day-<date>` beside
it, and keeps the newest 14. If that fails, gad warns, goes on, and tries again at the next write.

```sh
gad db backup-ls                              # the daily ones, and those from before an upgrade or a restore
gad db backup-restore day-20261204 --dry-run    # check that it can be restored, and change nothing
gad db backup-restore day-20261204
```

A restore replaces everything: every repo's plans, with their history and comments. It first makes a backup of the
database as it is, and prints its name as `saved`: restore that one to go back. `gad serve` can stay open, but let
agents finish first, since a write during the restore can be lost. To take back single changes, use
[`changes undo`](#undo).

- **If the database file is gone,** `db backup-restore` makes it again.
- **If it's damaged,** so that gad can't open it, stop every gad, move it and its `-wal` and `-shm` files away, and
  then restore.
- **The copies are on the same disk,** so they help against mistakes and not against a broken disk. For that, back up
  the global config dir (`~/.config/gad/`) with the rest of your home folder, as Time Machine does: the database
  holds every plan, with its files, comments and history. Restore a `gad.db.bak-day-*` copy from that backup, not
  `gad.db` itself, which may have been caught mid-write: put it beside the database, and `gad db backup-restore` it.
- **Don't copy the file yourself** while a gad has it open: the copy can miss the newest changes.

```sh
make db-status   # which migrations have run
make db-down     # undo the latest migration (undoing 00001 drops every table and its plans)
make db-redo     # undo the latest migration and apply it again
```

All the db targets take `DB=path` and default to `$GAD_DB`, then the shared `~/.config/gad/gad.db`.
`make db`, `db-down` and `db-redo` refuse the shared one: only an installed gad may change its schema.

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
ignores the rest (`binary.path`, `server.name`, `log.*`, `identity.actor`, and a `db.path` outside the repo) and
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

`gad serve` also writes a `Request received` line for each HTTP request, except an open page's checks for changes
(`GET /api/version`) that succeed: `request_id` (also in the `X-Request-Id` response header), `method`, `url` (with its query
string), `proto`, `host`, `remote_addr`, `status`, `bytes` (of the response body), `duration_ms`,
`user_agent` and `referer`. It never logs a body or a cookie. A 5xx is logged at `error`, a page's checks on
its agents (`GET /api/plans/<slug>/agent`) at `debug`, and the rest at `info`, so `log.level = "warn"` leaves out all but the failures. A running server rotates the log too, and
follows along when another command does.

Each time you ask agents for checks and rewrites, gad writes these lines too, all with the `request_id` of the request that sent it. Every blocker
gets a `claude -p` of its own, so `request_id` and `task` together name one run:

| `msg`               | When                                     | Fields, besides `request_id` and `plan`                              |
|---------------------|------------------------------------------|----------------------------------------------------------------------|
| `Blockers submitted` | you submitted                           | `blockers` (how many the page sent), `sent`, `refused`, `tasks` (those sent) |
| `Agent request sent` | gad starts Claude Code on a blocker; at most two run at a time | `task`, `kind` (`clarify` or `review`)         |
| `Agent request skipped` | an agent is already on that blocker      | `task`, `kind`, `under_way` (the `request_id` of that run)           |
| `Agent response received` | it replied, and gad saved that     | `task`, `kind`, `state` (`done`), `duration_ms`                      |
| `Agent request failed` | it gave no reply that gad could save; logged at `error` | the same (`failed`), `problem` and `detail`, which can quote up to 300 characters of what Claude Code said |
| `Agent request stopped` | you or gad stopped it                | the same (`stopped`); no `duration_ms` if it hadn't started          |
| `Agent response not used` | the question changed meanwhile     | the same (`changed`)                                                 |

The terminal that `gad serve` runs in shows these lines at `info` and above, whatever
`log.level` is, each starting with its `msg` and without the longest fields. In dev mode, Vite serves the page itself, so only its API calls show, and
`remote_addr` is Vite's. It's always 127.0.0.1 anyway, as gad takes no other connections.

```sh
gad config logs -n 20 --json | jq -c '{time, msg, cmd, exit}'
gad config logs -n 200 --json | jq -c 'select(.msg == "Request received") | {time, method, url, status, duration_ms}'
gad config logs -n 1000 --json | jq -c 'select(.request_id == "<id>") | {time, msg, task, state, problem}'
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
gad version                  # which gad this is, and whether the installed one has a newer release
```

`gad update` and `gad version` print text for a person; with `--json`, `gad update` prints
`{"from", "to", "exe", "updated"}` and `gad version` prints `{"upgrade", "exe", "version"}`.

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

`gad serve` lists the plans in a web page at http://127.0.0.1:8989, on this machine only, until
Ctrl-C. Active, completed and archived plans each have a section, newest first, and clicking a column's
heading sorts them all by it (again for the other way round). Click a plan to read it at `/plans/<slug>`: the plan's markdown as a page, with where it stands
at the top, its contents on the left and its tasks on the right. The page groups the Work Log by phase,
which the markdown doesn't. The pages show the database, so an edited file shows after `gad sync push`.

An open page follows the database: within about 2 seconds of a change by any agent or command, it shows
the new plans, tasks and blockers, and keeps your place and what you've written. It checks only while its
tab can be seen, and when you come back to it. If gad stops answering, the page says it's not up to date. The files
of a plan aren't in the database, so an edited one shows after a reload.

A task's files and web pages show as short links under its Brief comments. A web page opens in a new
tab, and a file on a page of its own, `/plans/<slug>/<label>`. gad stores only where a file is, so it
reads it from `--dir`, by default `plans/` in the git repo you run it in, and otherwise says where to
look. Outside a git repo, it shows no files unless you give `--dir`, and starts no agents. For closed plans, give their folder (`--dir ../old-plans`). It serves nothing but the artifacts
of stored plans, nothing outside that repo. An HTML mock's scripts run, but cut off from gad, as if the mock were on
another site: they can't read the plans, and the mock loads nothing from the internet.

`--port` picks another port, and `serve.port` in the config another default. `GET /api/plans` on the same address is the JSON `gad plans list`
prints, with what the Plans page shows besides: each plan's `workspaces` (where agents started or finished its tasks), `yours`
(its questions and actions that wait on the user now), and `agent_working` (an agent saved to it in the last 15 minutes).
`GET /api/plans/<slug>` is made for the page and can change with it, so a script should use `gad plans get`.

`GET /api/activity` is also made for the page: what was done to the plans, newest first, as sentences such as
"Completed 2.1 Add the endpoint". One session's changes to a plan, each within a minute of the next, are one entry,
and so are the answers you save to one question within an hour. It takes `plan`, `repo`, `who` (`user` or `agent`) and
`kind` (`plan`, `answer`, `task` or `file`), and sends 100 entries at a time: `after` is the `next` of the page before.
A script should use `gad changes list`.

The **Activity** page, `/activity`, shows that list by session, as one timeline or as gad commands, with the filters in the
address. An entry opens to show what changed, where, and a command that resumes the agent's session. **Undo**, on an entry,
or **Undo all** on a session, first says what would go back and which tasks were started since, whose code stays. It's
`POST /api/undo` with the entries' `changes` (or a `session`, in a `plan`) and `dry_run`. An undo is saved as a request of
kind `undo`, done at once, with its own number, as `gad changes undo` is too. When later work is in the way, nothing
changes, and the page gives the `gad changes undo` command for an agent.

The **Server** page, `/server`, says which gad is serving (its version, binary, and whether it was built in a checkout),
the database it serves and whether that's the shared one, and the config files and settings in effect, as
`gad config show` prints them. It reads `GET /api/server`, which has them as the server loaded them when it started.
Its **Logs** tab shows the last lines of the server's `gad.log`, newest first, which gad commands run in the same
checkout share, with a level, a search, a filter to the server's own process, and each line's source (the `source` it's
logged with): `ui` for a `gad serve` in dev mode, which runs the page's dev server and starts a `gad serve` behind it,
`api` for any other `gad serve`, and `cli` for every other command. It reads `GET /api/server/logs?n=200`
(at most 2000), every few seconds while the page is in view; `gad config logs` prints the same in a terminal.

**Copy prompt**, in an active plan's Summary, copies a prompt that starts an agent on the plan's next task, to
paste into a new session. It saves nothing.

A plan that waits on you, or on something outside it, also has a Blockers tab, with one question at a
time: why it's asked, the files and web pages that are linked to it, the options, and what your answer frees. The number on the tab is how many
wait on you now, without those for later, with an agent or outside the plan. `#blockers-1.3` at the end of the
address opens one. It's the only part of the page that changes the plan:

- **Clicking an option saves your answer,** not yet sent, as the question's outcome (`A: Contents and path. <your
  details>`, or `New option: <your details>`). The picked option has a box for the details, saved with **Save
  answer**. An answer that a task has started on needs "Change the answer" first, and changing one that an agent has
  stops it.
- **No decision - please clarify** leaves the question open, and the tasks it holds up blocked. Its outcome
  then starts with `Clarify:`, or with `Request changes:` for an approval, and `gad tasks next` offers the
  question to an agent, to rework.
- **A question that waits on another task** shows its options, and only "please clarify" can be picked. It keeps
  waiting, and is reworked meanwhile.
- **Submit to agent**, under the list, sends what you saved into review, and starts agents, two at a time
  ([what it runs](#agents-in-gad-serve)). Where none can start, or for `Request changes:`, it waits for the next agent.
  - A `Clarify:` gets a reply under what you wrote, and the question is yours again. It changes only when it has to.
  - An answer or finished action is checked against the code, the plan and earlier answers. Fine closes it. A concern
    asks you again, once, or closes it and files new questions for what's left.
  - A failed run hands it back with the error, with no retry by itself. One you stop is unsent again.
- **The list is by whose turn it is:** 🚨 waiting for you, ⏩ with an agent, ⌛ waiting for review (answered, not
  closed), and ✅ answered or dropped.
- **Previous and Next**, under the comments, go through the blockers in the order of the list. Answering a
  question stays on it, so that you can add details or a comment.
- **Comments** are apart from answers: **Add comment** writes one at any time, and it answers nothing. What was
  written on a question is under that box, newest first, with each reply under what it's about. Your answer is listed
  there too, as a comment (`gad comments list`) by `user`. It changes along with your
  answer, or goes when you reset it, until someone replies to it. After that it stays, and your next answer is
  a new one. An answer that was saved some other way, such as by a push, shows too, and has no comment.
- **Reset** takes back what was saved: the question is open again, and the tasks it holds up that
  haven't started are blocked again.
- **An action** (B1) shows the steps to take and what to look at first. It has nothing to pick, so it has an
  "How it went" box and an "It's done" button, which saves that as its outcome, to send for review like an answer.
  "Take it back" opens it again, until a task that waited for it has started. One that waits
  on something is under Later until that's done.
- **Something outside the plan** isn't yours to settle, so Clarify, New option and Check now ask an agent.
  Each adds a High task to the plan, such as `Check now: the release is out`, with your details in it. Picking
  another changes that task, and Reset deletes it, until an agent starts on it.
- **Copy prompt** is for a blocker that isn't a question, so the button doesn't send it. It copies a request to explain
  it, to paste into any agent, and saves nothing.

**A plan that's completed or archived takes no answers.** Its Blockers tab can only be read, and an answer from a page that
was still open is refused, with what you picked and wrote kept in sight until you leave the page. The page links to the plan it goes on in, and to the
same question there: the plan that its own `replaced_by` link names, or else the one that names it as its origin
and has the same open tasks or questions, by their titles.

If the question or what you asked an agent changed since the page showed it, or a task has started on your
answer since, nothing is saved, and the page shows how it is now. A pick that isn't saved yet, such as one
that needs a comment, is dropped when its question changes; the comment stays.
Each answer is in `gad changes list`, with the actor `user` and the command `serve`. The markdown file gets
it at the next `gad sync push` or `pull`. There's no login: gad answers only on 127.0.0.1, and refuses
changes sent by other web sites.

#### Running it in the background

```sh
gad daemon start     # now and at each login; prints the page's address
gad daemon restart   # stop it and start it again, on the port it had
gad daemon status    # up, down or error; its address, version, when it started, and its log
gad daemon stop      # stop it, and don't start it at login any more
```

The daemon is an ordinary `gad serve` that launchd (Mac) or systemd (Linux) starts, and starts again after a
crash. It answers on 127.0.0.1 only.

- **It shows the database that repos share,** `~/.config/gad/gad.db`, whatever folder you start it from. For a repo
  with a database of its own, run `gad serve` there.
- **It has no checkout,** so it shows no plan's files and starts no agents. You can read plans and answer questions, and
  an agent picks up your answers when it next looks for work. For files and "Submit to agent", run `gad serve` in the
  plan's repo. While the daemon has the default port, that one takes the next free port and says which.
- **The port** is `--port`, else `serve.port` in the global config, else 8989. Run `gad daemon start` again to change
  it. `gad daemon restart` restarts it on the port it has, unless you give `--port`. If the port is taken, `start` fails and changes nothing.
- **It has to be an installed release,** and restarts after an update like any `gad serve`. It doesn't look for updates
  itself: your other gad commands do that.
- **Its log** is `~/.config/gad/logs/gad.log`. What it prints before that's open is in `daemon.err` beside it on a Mac,
  and in `journalctl --user -u gad` on Linux.
- **Its status** is `up` when its page answers, `down` when it isn't installed (after `gad daemon stop`), and `error`
  when it's installed but its page doesn't answer: it's starting, it keeps crashing (see its log), or another
  `gad serve` has its port. `Started` is when the `gad serve` that answers started; it's empty unless the status is up.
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

The button under the list of blockers runs Claude Code (`claude -p`) on this machine, with your login, so it uses your Claude plan's
limits.

- **It has a full shell,** as you, and not your MCP servers or hooks (README, "Security"). gad saves what it replies,
  after checking it.
- **Your answer wins:** answering a question, or changing it some other way, while an agent works on it means that
  the agent's reply isn't used.
- **A check never changes your answer.** It says what it found, and files at most three new questions, numbered after
  the one it's about (1.5B). They hold up the tasks that need them, but not one that has already started.
- **It stops** when you press Stop, after 5 minutes, and with `gad serve`, which in dev mode also restarts on a
  change in `go/`. What you wrote stays, so you can ask
  again.
- **It isn't offered** without `claude` on your PATH, or outside a git checkout. For a plan of another repo, the
  agent reads that repo's checkout on this machine: the one the plan was stored from, else the one gad was used in
  last. With none, it isn't offered, since the agent would read the wrong code. A request about plans of several
  repos is checked the same way, with each repo's checkout and its `AGENTS.md`.

What the agent did is in `gad changes list` (actor `agent`, command `serve`) and its replies are in
`gad comments list`.
The API's port shows the page too, without live reload: dev mode builds that copy (`make ui`) when
it starts or rebuilds gad, if it's missing or older than `ui/`.

## Formats and rules

- JSON shape: `go/schema/plan.v1.json`, with an example in `go/testdata/plans/basic.json` (and its
  render, `go/testdata/plans/basic.rendered.md`). `sync push` and `pull` print
  `go/schema/plan-files.v1.json`, and `changes list` prints `go/schema/changes.v1.json`, and `changes undo` prints `go/schema/undo.v1.json`. Phases, notes,
  blockers and links mirror tasks: `go/schema/phase.v1.json`, `phases.v1.json` and
  `phases-{create,update,delete}.v1.json`, and the same for `note`/`notes`, `blocker`/`blockers`
  and `link`/`links` (`phases delete --force` adds the deleted tasks to `phases.v1.json`). `tasks next` prints `go/schema/next.v1.json`. The list
  output is `go/schema/plans.v1.json`; task output is `go/schema/task.v1.json` (`tasks get`, `create`,
  `update`) and `go/schema/tasks.v1.json` (`tasks list` and bulk output). Bulk input bodies are
  `go/schema/tasks-create.v1.json`, `tasks-update.v1.json` and `tasks-delete.v1.json`.
- Tables: `go/internal/store/migrations/`.
- Conventions for both: `docs/guidelines/schema.md`.
