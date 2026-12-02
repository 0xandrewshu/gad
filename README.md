# Gad - agent issue tracker

Gad is an issue tracker to provide structure to task management beyond markdown plans.

A key observation is that human time is scarce, and we want to create tooling to improve human understanding of what's being built, while maintaining high productivity. We explore functionality in planning and decision making.

gad is opinionated about how agents work: its skills commit plan changes and carry on to the next task without
asking, and stop only for what can't be undone (a push, a merge, a deploy, production access, real spend). A project's
`AGENTS.md` or `CLAUDE.md` changes that.

## Install

For Linux and macOS, on x86-64 or ARM. There's no Windows build: on Windows, use WSL, with systemd turned on there if you want
`gad daemon`. Installing and updating need github.com and raw.githubusercontent.com.

### With curl

Installs the latest release to `~/.local/bin/gad`; run it again to update. It needs a GitHub login that can read the release: run `gh auth login` once.

```sh
echo "Authorization: Bearer $(gh auth token)" | curl -fsSL -H @- \
  https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
```

`gad version` prints which gad you have.

### Local development: make

Needs Go 1.21 or later, which downloads the Go version `go/go.mod` asks for.

```sh
make ui        # optional: build the web page for gad serve (needs Node; see Web page)
make gad       # build ./gad, which the installed gad hands over to inside this repo
make install   # build and install to ~/.local/bin/gad, replacing a release installed there
```

The handover needs this repo in your `trusted_dirs`: `docs/local_gad.md`. For GitHub Actions,
tokens without `gh`, and cutting a release, see `docs/releasing.md`.

## Usage

SQLite is the source of truth, and a plan's markdown file is how people and agents create and
edit it: write or edit `plans/<slug>.md`, then `gad sync push` it (below). The other commands
move plans and their parts through the CLI as JSON, for scripts.

Commands are `gad <noun> <verb>`. Each noun has `list`, `get`, `create`, `update` and `delete`;
`plans` also has `convert`, `render` and `validate`, and `tasks` has `next`. `sync` is the one noun that
isn't something gad stores: its `push` and `pull` move a plan between its markdown file and
SQLite.

| Command                                              | Does                                                            |
|------------------------------------------------------|-----------------------------------------------------------------|
| `gad plans list [--status s] [--stale] [--stale-days N]` | Lists stored plans (headers only), oldest `created_at` first, with `updated_at`, task counts and `stale` |
| `gad plans get <plan-id>`                            | Prints a stored plan as JSON                                    |
| `gad plans create [json]`                            | Starts a plan from a title, or stores a plan document           |
| `gad plans update <plan-id> [json]`                  | Re-imports a whole document, or changes the header fields given |
| `gad plans delete <plan-id>…`                        | Deletes plans with their phases and tasks, all or none          |
| `gad plans convert [--slug s] [file]`                | Reads a markdown plan (file or stdin) and prints it as JSON     |
| `gad plans render <plan-id> \| [json]`               | Prints a stored plan, or a plan document, as markdown           |
| `gad plans validate <file.md>…`                      | Checks that markdown plans convert, store and round-trip, in memory; writes nothing (CI runs it on every plan) |
| `gad plans files [<plan-id>] [--dir plans]`          | Lists the plan's supporting files (`plans/*/<slug>-*`), whether the plan links to each, and its links to files that are missing; with no plan, every plan in the directory and the orphaned files (warnings, exit 0). Reads the disk, stores nothing |
| `gad sync push <dir>/<slug>.md`                      | Creates the plan from a new file, or merges the file's edits; rewrites the file |
| `gad sync pull <plan-id> [--dir plans]`              | Writes the plan's markdown file from SQLite                     |
| `gad serve [--port N]`                               | Shows the plans in a web page, at http://127.0.0.1:4321, until Ctrl-C |
| `gad phases list <plan-id>`                          | Lists a plan's phases, in Task List order                       |
| `gad phases get` / `create` / `update` / `delete`    | As for tasks; a new slug renumbers the phase's tasks; `delete --force` takes its tasks too |
| `gad notes list <plan-id> [--kind k] [--task id]`    | Lists a plan's notes (every section's text), in plan order      |
| `gad notes get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"notes": […]}`), `--dry-run`    |
| `gad blockers list [<plan-id>] [--kind k] [--open]`  | Lists blockers, every plan's without an ID; `--kind user --open` is what waits on you |
| `gad blockers get` / `create` / `update` / `delete`  | As for tasks; `update` with an `outcome` clears a blocker       |
| `gad links list <plan-id> [--kind k] [--task id]`    | Lists a plan's links, and related links to it from other plans  |
| `gad links get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"links": […]}`), `--dry-run`    |
| `gad changes list <plan-id>`                         | Lists every change to a plan: who, where, which command, rows   |
| `gad tasks list [<plan-id>] [--phase id] [--status s]` | Lists a plan's tasks in plan order (`--kind todo` or `all`; `--blocked`, `--ready`); with no plan, every active plan's (`--plan-status` for others) |
| `gad tasks next [<plan-id>]`                         | The task to work on next, and the ones passed over with their blockers; with no plan, one pick per active plan, leaving out plans with no open tasks |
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
session, concurrency, exit-codes). `gad schema task` (or plan, phase, note, blocker, link,
change, change_item, all) lists an object's fields with their types and a one-line description;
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
./gad plans convert go/testdata/plans/basic.md | ./gad plans create   # prints the plan, with its id
./gad plans get <plan-id>
./gad plans list
./gad tasks list <plan-id> --status todo
./gad tasks create '{"phase_id": "<phase-id>", "title": "Write docs", "priority": "high"}'
./gad tasks update <task-id> '{"status": "in_progress"}'
./gad tasks get <task-id> | sed 's/in_progress/completed/' | ./gad tasks update <task-id>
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
./gad plans convert go/testdata/plans/basic.md | ./gad plans update <plan-id> >/dev/null
# saved basic (<plan-id>): 2 phases, 4 tasks (12 existing IDs kept) (no changes)
```

### Creating and editing a plan: sync push

Write the plan's markdown (the `/plan-create` template has every section), then push it. The
first push stores it as a new plan; after that, edit the file and push again.

```sh
./gad sync push plans/2026-12-01-demo.md            # stores the plan; rewrites the file with ID comments
# edit plans/2026-12-01-demo.md: change a row, add a task, remove one, add a Blockers row
./gad sync push plans/2026-12-01-demo.md --dry-run  # what would change, saving nothing
./gad sync push plans/2026-12-01-demo.md            # save, then rewrite the file
./gad sync pull <plan-id> --dir plans               # write the file from SQLite (a fresh checkout)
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

A stored plan's file with no base (a fresh clone, another worktree) is compared with SQLite
directly. With no common base gad can't tell whose edit a difference is, so every difference is
a conflict, including a stored row the file lacks. A row the file adds without an ID comment is
just new. With no differences, the push saves nothing and writes the base, so push once after
cloning, before editing. `--resolve=file` makes SQLite match the file outright (reverting
changes made there since); `--resolve=db` keeps SQLite's values and adds the file's new rows.
SQLite's losing values stay in `changes` (`gad plans get <id> --as-of <change-id>`); the file's
are only in git if committed, so commit the file before `--resolve=db` if they matter.
`pull` won't overwrite a file with unpushed edits (or no base) unless you pass `--discard`; push
it first. `plans pull` and `plans apply`,
which edited a JSON cache instead, are retired.

### Plan status

Each stored plan has a `status`: `active` while it's worked, then `completed` or `shelved` once
`/plan-complete` archives its file to `plans/archive/`; the plan stays in `gad.db`. The markdown has
no line for it, so a push never changes it, and neither does any other save:

```sh
./gad plans update <plan-id> '{"status": "completed"}'   # the only way it changes
./gad plans list --status active                          # filter; no flag lists every plan
./gad sync pull <plan-id> --dir plans/archive              # an archived plan needs --dir
```

`sync pull` of a completed or shelved plan without `--dir` is refused, so an archived plan's file
doesn't come back into `plans/` by accident.

### Phases

A phase is a `|| **Phase <label>: <title>** ||||` row of the Task List. The `phases` commands
work like the `tasks` ones, single or bulk (`{"phases": […]}`), with `--dry-run`. With
`go/testdata/plans/basic.json` stored, these run as written:

```sh
# Add a phase: its label is the next whole number, 3 after 2B (give one such as 2A yourself).
./gad phases create '{"plan_id": "00000000-0000-7000-8000-000000000001", "title": "Verify"}'

# Change phase 1's label: its tasks 1.1 and 1.2 become 4.1 and 4.2, with their headings.
./gad phases update 00000000-0000-7000-8000-000000000002 '{"slug": "4"}'

# A phase with tasks is refused; --force deletes them with it and prints them under "tasks".
./gad phases delete 00000000-0000-7000-8000-000000000005 --force
```

Renumbering rewrites the task numbers, and the titles of notes about those tasks (Task Breakdown
and Work Log headings); blockers and links follow by ID. Other text that names an old number
isn't rewritten: a warning counts it.

### Blockers and links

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
./gad blockers create '{"task_id": "00000000-0000-7000-8000-000000000004", "kind": "user", "title": "approve the schema"}'
./gad blockers list --kind user --open

# What to work on next: 2B.1, with 1.2 passed over and its blocker listed.
./gad tasks next 00000000-0000-7000-8000-000000000001

# Clear it with an outcome: cleared_at is set, 1.2's Work Log gets an entry, and 1.2 is ⬜ again.
./gad blockers list 00000000-0000-7000-8000-000000000001 --open |
  sed 's/"outcome": null/"outcome": "approved"/' | ./gad blockers update

# A related link to text gad doesn't store.
./gad links create '{"plan_id": "00000000-0000-7000-8000-000000000001", "kind": "related", "to_ref": "PR #12", "title": "the API change"}'
./gad links list 00000000-0000-7000-8000-000000000001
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

### Task Breakdown fields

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
./gad tasks update 00000000-0000-7000-8000-000000000004 '{"design": "Add the four columns; no backfill.", "verification": "go test ./internal/store"}'

# tasks list leaves them out (they run to a kilobyte a task) unless --fields.
./gad tasks list 00000000-0000-7000-8000-000000000001 --fields

# 1.2 had no entry: the store gave it a heading, and render writes the fields under it.
./gad plans render 00000000-0000-7000-8000-000000000001
```

Refused, with the reason: an empty value (send `null`), a field on a to-do, and a field on a task
whose entry is free text (1.1 in `basic`); the error names the note to empty first. On a
`sync push`, each field merges on its own.

### Notes

A note is one block of a plan's text: a section heading, a Task Breakdown entry, a Work Log entry,
a paragraph of Project Background. The `notes` commands work like the `tasks` ones, single or
bulk, for scripts; agents edit notes in the markdown and push it, which can also reorder them.

```sh
./gad notes create '{"plan_id": "<plan-id>", "kind": "log", "task_id": "<task-id>", "body": "- **1.2**: done"}'
./gad notes list <plan-id> --kind log
./gad notes update <note-id> '{"body": "- **1.2**: done, tests pass"}'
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

### History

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
./gad tasks update <task-id> '{"status": "completed"}' --actor alice
./gad changes list <plan-id>                        # {"changes": [...], "change_items": [...]}
./gad changes list --session "$CLAUDE_CODE_SESSION_ID"   # what this session changed, in every plan
./gad changes list <plan-id> --host laptop --user me     # also --agent
./gad plans get <plan-id> --as-of <change-id>       # the plan right after that change
```

The first write to a database that predates history records every stored row as one `baseline`
change. A write made outside gad (the `sqlite3` shell) is recorded by the next gad command, as a
change of its own with command `outside gad`.

### Bulk edits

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

With `go/testdata/plans/basic.json` stored (`./gad plans create < go/testdata/plans/basic.json`), these
run as written:

```sh
# Update several tasks; each item names its task and only the fields that change.
./gad tasks update '{"tasks": [
  {"id": "00000000-0000-7000-8000-000000000003", "status": "completed"},
  {"id": "00000000-0000-7000-8000-000000000006", "priority": "high", "comments": "Blocked on review"}
]}'

# Create two tasks in one phase: they get the next slugs, 1.3 and 1.4.
./gad tasks create '{"tasks": [
  {"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Write docs"},
  {"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Add examples", "priority": "low"}
]}'

# Fetch, edit, send back: the updated_at from get makes it fail if someone wrote in between.
./gad tasks get 00000000-0000-7000-8000-000000000004 00000000-0000-7000-8000-000000000007 |
  sed 's/"status": "[a-z_]*"/"status": "completed"/' | ./gad tasks update

# See what would go, then delete every todo task in a plan.
./gad tasks list 00000000-0000-7000-8000-000000000001 --status todo | ./gad tasks delete --dry-run
./gad tasks list 00000000-0000-7000-8000-000000000001 --status todo | ./gad tasks delete > deleted.json

# Put them back, IDs and all.
./gad tasks create < deleted.json
```

### Config, database and logs

gad reads two layers of TOML config. Each key the repo layer sets replaces the global one, and
any key it leaves out comes from the global layer.

| Layer  | Where                                                                    | Holds                                    |
|--------|--------------------------------------------------------------------------|------------------------------------------|
| Global | `~/.config/gad/` (`$GAD_HOME`, else `$XDG_CONFIG_HOME/gad`)              | `config.toml`, `gad.db`, `logs/`         |
| Repo   | `<repo>/.gad/`, the nearest one above the working directory (below `~`)  | `config.toml` (committed), and optionally `gad.db` and `logs/` (gitignored) |

Precedence, highest first: a flag (`--db`, `--actor`), an env var (`GAD_DB`, `GAD_ACTOR`,
`GAD_LOG_LEVEL`), the repo layer, the global layer, the built-in default. A relative path resolves
against its own layer's root: the global dir, or the repo root.

```sh
./gad config init          # writes ~/.config/gad/config.example.toml, and config.toml if missing
./gad config init --repo   # writes <git root>/.gad/config.toml
./gad config show          # every setting, its value and where it came from
```

The keys: `db.path`, `log.level`, `log.max_size_mb`, `log.max_backups`, `identity.actor`,
`plans.stale_after_days` (when `gad plans list` calls a plan stale; default 14),
`delegation.trusted_dirs` (global only) and `binary.path` (repo only). Every one is described in
`docs/config.example.toml` (a copy of `go/internal/config/config.example.toml`, which a test keeps in
step) and `go/internal/config/repo.example.toml`. An unknown key, or
a malformed file, stops every command with exit 1.

**The database.** `--db` picks the SQLite file. Without it, gad uses `$GAD_DB`, then `db.path`,
then `~/.config/gad/gad.db`. So every repo shares the global database unless its `.gad/config.toml`
sets one of its own, as this repo does (`.gad/gad.db`).

```sh
GAD_DB=/tmp/plans.db ./gad plans get <plan-id>   # plan not found, until you create it there
```

The first `plans create` creates the database, its directory and its tables. To create one by
hand, or apply new migrations to an existing one, run `make db` (or `make db DB=path`).

```sh
make db-status   # which migrations have run
make db-down     # undo the latest migration (undoing 00001 drops every table and its plans)
make db-redo     # undo the latest migration and apply it again
```

All the db targets take `DB=path` and default to `$GAD_DB`, then this repo's `.gad/gad.db`.

**A repo's own gad build** (how this repo uses it, worktrees included: `docs/local_gad.md`). When a repo's `.gad/config.toml` sets `binary.path`, the gad on your
PATH runs that binary instead whenever you run gad inside the repo. It does this only if the repo
is under a directory listed in the global `delegation.trusted_dirs`, because the repo's config is
committed and could name any program. List a parent directory (`["~/code/apps"]`) to trust
every repo and worktree beneath it. The handover sets `GAD_DELEGATED=1`, which stops a second
handover; set it yourself to run the binary you typed. A binary that isn't built yet gets a
warning, and the installed gad runs instead. The handover reads only `binary.path` and
`trusted_dirs`, leniently, so an installed gad older than the repo's config (one that doesn't know
a newer key) still hands over; whichever gad runs the command checks the whole config strictly.
This repo sets `binary.path = "gad"`, the output of `make gad`.

**Untrusted repos.** A repo that isn't under `delegation.trusted_dirs` still has its
`.gad/config.toml` read, but only a `db.path` that points inside the repo applies. gad ignores
the rest (`binary.path`, `log.*`, `identity.actor`, and a `db.path` outside the repo) and prints a
warning on every command, naming what it ignored. So a repo you clone can't point gad at another
database or change what it records. `gad config show` reports `repo_trusted`.

**Logs.** Each command writes a `start` and an `end` JSON line (log/slog), plus any `gad:` line it
prints on stderr. The start and end lines name the command (or `unknown`), the flags it parsed
(never their values) and the exit code. The copied `gad:` lines are the warnings and errors as
printed, cut to 500 characters, so they can quote input, such as a reference that wasn't found.
The log goes where the running binary lives: a binary inside a repo with a `.gad/` logs to
`<repo>/.gad/logs/gad.log`, and any other binary to `~/.config/gad/logs/gad.log`. When a command starts
and the log is over `log.max_size_mb` (default 5), it's rotated: `gad.log` becomes `gad.log.1`,
older ones shift up one, and anything past `log.max_backups` (default 3) is deleted. With
`max_backups = 0` a full log is just deleted.

```sh
./gad config logs -n 20 | jq -c '{time, msg, cmd, exit}'
```

### Web page

`gad serve` lists the plans in a web page at http://127.0.0.1:4321, on this machine only, until
Ctrl-C. Reload it to see changes. `--port` picks another port. `GET /api/plans` on the same address
is the JSON `gad plans list` prints.

A gad built from source has the page only if it was built first, which needs Node 22.12 or later:

```sh
make ui gad    # build the page (ui/ → go/api/dist), then the ./gad that embeds it
make ui-dev    # work on the page with live reload; run ./gad serve beside it
```

### Formats and rules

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

### Development

```sh
make tools      # install the pinned sqlc
make generate   # regenerate go/internal/store/db from the SQL (keep queries/*.sql ASCII: sqlc
                # expands t.* by byte offset, and a multi-byte character in a comment breaks it)
make check      # sqlc diff, go test ./..., go vet ./...
make ci         # what CI's make ci step runs; CI and how to reproduce each step locally:
                # utils/git_hooks/README.md, "CI"
scripts/corpus-check.sh <plans-dir>   # draft appendices, then gad plans validate every plan
go -C go run ./internal/withdraft ../plans/x.md # print a plan with its drafted appendices added
GAD_CORPUS=/dir1:/dir2 go -C go test ./internal/mdplan -run RoundTripCorpus   # markdown round trip
```

# Security

`gad serve` is meant to be a local utility for one person. It has no login, so while it runs, anyone
with an account on the same computer can read your plan titles and objectives. It listens on
127.0.0.1 only, so other computers can't reach it, and it refuses requests for any host name but
`localhost` and `127.0.0.1`, so a website you visit can't read your plans through it. Don't put it
behind a proxy or tunnel that others can reach.
