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
| `gad plans list [--status s] [--stale] [--stale-days N] [--tag t] [--not-tag t] [--priority p]` | Lists stored plans (headers only), oldest `created_at` first, with `repo`, `branch`, `worktree`, `updated_at`, task counts, `open_blockers` and `stale`; in a git repo, only its plans (`--all-repos` for every repo's). `--tag` keeps plans with any of its tags, `--not-tag` drops plans with any of its ([below](#plan-tags)); `--priority highest,high` keeps plans with any of those ([below](#priorities)); `--review none\|changed\|current` keeps plans by their review ([below](#reviews)) |
| `gad plans get <plan-id> --json [--as-of <change>]`  | Prints a stored plan as JSON, for scripts and `jq`; refused without `--json` (read a plan with `plans render`) |
| `gad plans create [json]`                            | Starts a plan from a title, or stores a plan document           |
| `gad plans update <plan-id> [json]`                  | Re-imports a whole document, or changes the header fields given |
| `gad plans tag <plan> <tag>… [--remove]`             | Adds tags to a plan, keeping its others, or takes them off ([below](#plan-tags)) |
| `gad plans tags [--all-repos]`                       | Lists the tags this repo's plans carry, with how many carry each, the most used first |
| `gad plans review <plan> [--clear] [--ai --model m]`  | Records that the user reviewed the plan now, or with `--ai` that an AI did; `--clear` takes it away ([below](#reviews)) |
| `gad plans delete <plan-id>…`                        | Deletes plans with their phases and tasks, all or none          |
| `gad plans create [--slug s] < plan.md`              | Stores a new plan written as markdown ([below](#writing-without-a-file-markdown-on-stdin)) |
| `gad plans copy <plan> <new-slug>`                   | Saves a copy to try something in, when the user asks ([below](history.md#a-copy-of-a-plan)) |
| `gad plans search [<plan>] "<text>"`                 | Finds text in a plan, or in this repo's active plans: each line that has it, and what it's a line of |
| `gad plans replace <plan> [json] [--all]`            | Changes a few words of a plan: `{"old": …, "new": …}`           |
| `gad plans convert [--slug s] [file]`                | Reads a markdown plan (file or stdin) and prints it as JSON     |
| `gad plans render <plan-id> [--section "<title>"] [--as-of <change>] \| [json]` | Prints a stored plan, one section of it, or a plan document, as markdown; `--as-of`, as it was right after that change |
| `gad plans validate <file.md>…`                      | Checks that markdown plans convert, store and round-trip, in memory; writes nothing (CI runs it on every plan) |
| `gad plans files [<plan-id>] [--dir plans]`          | Lists the plan's supporting files (`plans/*/<slug>-*`), whether each is one of the plan's artifacts, and its links to files that are missing; with no plan, every plan in the directory and the orphans, files that aren't an artifact of any plan (warnings, exit 0). Reads the disk, stores nothing |
| `gad sync push <dir>/<slug>.md`                      | Creates the plan from a new file, or merges the file's edits; rewrites the file |
| `gad sync push --all [dir]`                          | Pushes every plan file in the directory (default `plans`), all or none |
| `gad sync pull <plan-id> [--dir plans]`              | Writes the plan's markdown file from SQLite                     |
| `gad sync pull --all [dir]`                          | Writes the file of every active plan of the repo you're in, all or none |
| `gad serve [--port N] [--api-port N]`                | Shows the plans in a web page, at http://127.0.0.1:8989, until Ctrl-C |
| `gad respond [--scope repo] [-- <claude args>]`      | Opens a Claude Code session in this folder that listens for your replies on the page (`/gad-respond`), with an auto-compact window of 200k tokens; `--dry-run` prints the command ([history](history.md#waiting-for-the-users-reply)) |
| `gad daemon start` / `restart` / `stop` / `status`   | Keeps `gad serve` running in the background, also after a login ("Running it in the background", below) |
| `gad skills install [--scope repo] [--replace] --yes` | Writes gad's agent skills to `~/.claude/skills/`, or the repo's ("Skills", below); `--check` |
| `gad phases list <plan-id>`                          | Lists a plan's phases, in Task List order                       |
| `gad phases get` / `create` / `update` / `delete`    | As for tasks; a new slug renumbers the phase's tasks; `delete --force` takes its tasks too |
| `gad log create <plan> [json]`                       | Adds a Work Log entry, `{"task": "1.2", "body": "…"}`, outside a task's finish |
| `gad notes list <plan-id> [--kind k] [--task id]`    | Lists a plan's notes (Project Background, Agent Instructions, the Work Log) |
| `gad notes get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"notes": […]}`), `--dry-run`. The old name: each warns, and it goes in a later release |
| `gad blockers list [<plan-id>] [--kind k] [--open]`  | Lists blockers, every plan's of the repo you're in without an ID (`--all-repos`); `--kind user --open` is what waits on you |
| `gad blockers get` / `create` / `update` / `delete`  | As for tasks; `update` with an `outcome` records an answer (a question or action) or resolves the blocker; `review` closes it |
| `gad links list <plan-id> [--kind k] [--task id]`    | Lists a plan's links, and related links to it from other plans  |
| `gad links get` / `create` / `update` / `delete`     | As for tasks: single or bulk (`{"links": […]}`), `--dry-run`    |
| `gad artifacts list <plan-id> [--kind k] [--task id]` | Lists a plan's files and web pages, in label order             |
| `gad artifacts get` / `create` / `update` / `delete` | As for tasks: single or bulk (`{"artifacts": […]}`), `--dry-run`. `create` gives the label (`note-1`, shown as Note 1); `--dir` is where files are looked for |
| `gad artifacts import <dir>`                         | Gives gad the text of each plan file in dir it has none of ([below](#moving-off-a-plans-repo)) |
| `gad comments list <plan-id>`, `--blocker <plan>:B2`, `--request <number>` | Lists what you and agents wrote on a plan's questions and blockers, one question's thread, or a request's conversation, oldest first |
| `gad comments get` / `create` / `update` / `delete`  | As for tasks: single or bulk (`{"comments": […]}`), `--dry-run`; a comment is named by its ID. `create` with `request_id` writes on a request: an agent gives `parent_id`, the message it answers |
| `gad changes list <plan-id>`                         | Lists every change to a plan: who, where, which command, rows   |
| `gad changes undo <change-id>…`                      | Takes back what changes did, and keeps later work; `--of-session` for all of a session's ([below](history.md#undo)) |
| `gad db migrate`                                     | Applies this gad's migrations after a backup: how a prerelease migrates the shared database ([Updates](#updates)); `--check` |
| `gad db backup [<suffix>]`                           | Backs up the database now ([below](#backups)); `--dry-run`     |
| `gad db backup-ls`                                   | Lists the database's backups, newest first                     |
| `gad db backup-restore <name>`                       | Puts one back in place of everything in the database ([below](#backups)); `--dry-run` |
| `gad db copy-global` / `set-config` / `clear-repo`   | A checkout's own database, for working on gad itself ([below](#config-database-and-logs)) |
| `gad workspaces list`                                | Lists where gad was run: each branch in a directory, when it was last used, and its tasks in progress |
| `gad workspaces get <workspace>…`                    | Prints one or more of them, by ID or slug                       |
| `gad machines list`                                  | Lists the computers gad wrote from, with their workspaces and tasks in progress ([below](#machines)) |
| `gad machines get <machine>…` / `update <machine>`   | Prints one or more, by ID or slug; `update` renames one (`{"title": …}`), `--dry-run` |
| `gad machines invite` / `join <server> <code>`       | On a server, a one-time code (`--machine` for one it knows, to rejoin); on another machine, joins that server with it ([servers](servers.md)) |
| `gad machines merge <from> <into>`                   | Moves one machine's workspaces and history onto another and deletes the emptied row, for one computer that got several (a hostname that changed); `--dry-run` |
| `gad machines revoke <machine>`                      | On a server, stops a machine's token at once; its history stays, and a new join undoes it; `--dry-run` |
| `gad runs start <task or question>`                  | Says that you start on it, unless another agent has and isn't finished ([below](history.md#several-agents-on-one-plan)); `--take-over`, `--dry-run` |
| `gad runs list [<plan-id>]`                          | Lists what agents started on, newest first (`--unfinished`)     |
| `gad requests create <json>`                         | Asks about plans, in words or to close, archive, combine or spin off ([below](history.md#requests)); `--dry-run` |
| `gad requests list [<plan>]`, `get <number>`         | Lists requests by number (`--open`), or prints one              |
| `gad requests update <number> <json>`                | Changes its priority, or its blockers' ([below](#priorities)); `--dry-run` |
| `gad requests cancel <number>`                       | Takes back one that isn't finished; `--dry-run`                 |
| `gad requests propose [<json>]`                      | Keeps a list of changes for the user to apply or discard, as a draft; `--dry-run` |
| `gad requests apply` / `discard <number> [<json>]`   | Makes a draft's changes (the user's: an agent's session is refused), or drops them; each takes the `updated_at` it was read at |
| `gad requests reopen` / `retry <number>`             | Checks a finished request again, or one whose plans moved                  |
| `gad requests unlink <number> <plan>`                | Takes a plan off a request                                      |
| `gad inbox wait [--scope repo] [--limit 50m]`        | Waits (and tells the page that it listens) until the user's reply to a question, or their message on a request, is queued for an agent in any repo (or with `--scope repo` or `--repo r`, in one), then prints where it is ([below](history.md#several-agents-on-one-plan)) |
| `gad tasks list [<plan-id>] [--phase id] [--status s]` | Lists a plan's tasks in plan order (`--kind todo` or `all`; `--blocked`, `--ready`); with no plan, every active plan's of the repo you're in (`--plan-status` and `--all-repos` for others) |
| `gad tasks next [<plan-id>]`                         | The task to work on next, and the ones passed over with their blockers; with no plan, one pick per active plan of the repo you're in (`--all-repos`), leaving out plans with no open tasks |
| `gad tasks start <task>`                             | Begins a task: marks it in progress, and prints all there is on it and the steps to take ([below](history.md#working-on-a-task)) |
| `gad tasks finish <task> --log "…"`                  | Completes it with its Work Log entry, records the commit that has the work, and prints the next task |
| `gad tasks check <task>`                             | Says whether a finished task's code reached main ([below](history.md#working-on-a-task)); changes nothing |
| `gad tasks get <task-id>…`                           | Prints one task as JSON, or several as a task list              |
| `gad tasks create [json]`                            | Adds a task, or every task in a bulk body                       |
| `gad tasks update <task-id> [json]`                  | Changes the task fields given                                   |
| `gad tasks update [body]`                            | Changes several tasks; each item has its `id`                   |
| `gad tasks delete <task-id>…`                        | Deletes tasks; or a bulk body on stdin, such as `list` output   |
| `gad tasks move <task-id> {"phase_id": …}`           | Moves an open task to a phase of another plan: copies it there, marks the original ⏩ and links the two (`replaced_by`), in one change; its open blockers go with it (an action for you stays, and holds up the copy), and blockers waiting on it are repointed. A `{"tasks": […]}` body moves several, all or none |

Rows are named by ID or by reference: a plan by its slug (`gad plans render 2026-12-01-demo`),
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

- `plans create` takes a header object, `{"title": …}` plus optional `objective`, `slug`, `tags` and `priority`,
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
  `objective` (`null` clears it), `created_at` (the **Created** date, which its line in the header
  follows), `status`, `tags`, `priority`, `repo`, `branch` and `worktree` (below), and `background` and
  `instructions`, the two sections, each its markdown whole or `null` to clear it. Any other section, by key or
  heading, is refused, naming where its text goes. A whole document whose
  `created_at` is `null` keeps the stored date.
- `tasks create` takes `phase_id` and `title`, plus optional `id` (generated if left out),
  `plan_id`, `slug` (default: the phase's next number), `status` (default `todo`), `priority`
  (`highest`, `high`, `medium`, `low` or `lowest`; default `medium`), `comments` and the Task Breakdown fields (below). A Future to-do is a task
  with `"kind": "todo"`: it has no
  phase, so it takes `plan_id` and `title`, and its slug defaults to the next `todo-<n>`.
  `tasks update` with `"kind"` turns a to-do into a task (give `phase_id` too) or back.
- `tasks update` takes any of `phase_id`, `slug`, `title`, `kind`, `status`, `priority`,
  `comments` and the four Task Breakdown fields (`null` clears comments or a field), or
  `tasks get` output as it is.
- `delete` prints what it deleted, as `get` would; give that to `create` to restore it, IDs and
  all. There's no prompt, and deleting a plan deletes its phases and tasks.
- `update` can't change `id`, a task's `plan_id`, or a row's `created_at` (a plan's is its **Created**
  date, which it can). They may be left out, or sent with their stored value so that `get` output
  can be edited and sent back; any other value is an error. The same goes for the fields gad works
  out: a blocker's `status`, `step`, `open` and refs, a link's `from_ref`, `orphan` and `to_ref` (to a
  stored target), an artifact's `label`, a plan's `copy_of`, and a task's `worked_in` as printed.
  `plans list`'s `counts`, `open_blockers`, `stale`, `review` and `updated_at` are ignored instead, since they
  change as agents work.
- Task output ends with `created_at` and `updated_at`; plan documents have neither. Send
  `updated_at` back on `update` or `delete` and the command fails, changing nothing, if the task
  changed since you read it (the stale-write check). `create` ignores both; gad sets them.
- `--dry-run` on `tasks create`, `update`, `delete` and `plans delete` runs every check and
  prints what a real run would, then saves nothing (`dry run: nothing saved` on stderr).
- Exit codes: 0 done; 1 failed, nothing saved; 2 usage error; **3 saved, but the output couldn't
  be written** (a full disk, or a reader that closed the pipe early, as `| head` does). Don't
  retry on 3: stderr says how to see the result (`gad tasks get …`, `gad plans render …`). A delete's
  output can't be printed again, so to keep a copy, redirect it to a file or run `--dry-run`
  first. **4: fix the plan and retry**: `convert` got a markdown plan without its `## Blockers`
  and `## Links` appendices (below).

When `convert` reads stdin, pass `--slug`.

Convert a plan and store it, read it back, then work on its tasks:

```sh
gad plans convert go/testdata/plans/basic.md | gad plans create   # prints the plan, with its id
gad plans render <plan-id>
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

`convert` reads every section, not just the Task List: Project Background, Agent Instructions and the Work Log
become notes, Task Breakdown entries become their tasks' fields, and Future to-dos become tasks of kind `todo`. That
is all the text a plan keeps. gad writes the rest itself (the header, the headings, each section's opening lines from
the template), and a save refuses any other text, such as a section of the plan's own, and names it, so nothing is
dropped unseen: move it into one of those sections, or into a note artifact. The one section it doesn't read is
`## Task Update Workflow`: gad writes
that itself, the same in every plan (`go/internal/mdplan/workflow.md`) but not on its web page, and warns when a file's says something
else. A
plan's own rules for agents go in `## Agent Instructions`, which renders right after the workflow, wherever it was
added, and which `gad tasks start` prints as `plan_instructions`. They're the user's: an agent's write that adds,
changes or deletes one is refused unless it sends the user's own words asking for it, `--user-asked "<words>"` (at
least two words; gad can't see the conversation, so it checks only that they're there, and doesn't record them). A plan has no notes section: a note is an artifact
(`gad artifacts create` with kind `note` and its `text`). A file's `## Additional Notes`, from before, is refused
unless it's empty. The release that started keeping a plan's text this way moved each stored plan's other text into a
note artifact of that plan, "Sections moved from the plan". Markdown that `render` wrote carries each item's ID in an
HTML comment naming its type (`<!-- gad:task:<id> -->`, invisible when viewed), and `convert`
keeps those IDs. The type is the row's: `plan` (the title), `phase`, `task`, `todo` (a Future
to-do), `blocker`, `link`, `log` (a Work Log entry; `note` there, from older files, is still read), or `note` for
everything else. `## Project Background` and `## Agent Instructions` are known by their name, not a row's ID: their
heading ends with `<!-- gad:section:background -->` or `<!-- gad:section:instructions -->`, which belongs on that
heading only (an older `gad:note:` comment there is still read). A comment whose type doesn't fit its
row is an error naming the line; to move a to-do into the Task List, move its line and retype
its comment `gad:task:` (and the reverse). The older untyped form, `<!-- gad:<id> -->`, is an
error too: re-render such a file from the database with `gad sync pull <plan> --discard`. That
replaces the file, so first push its edits with a gad built before typed comments, or retype the
comments by hand as the error says.
Hand-written markdown has none, so its first `convert` makes new ones. To re-import edited
markdown, pass it to `plans update` with the stored plan's ID. It keeps that ID, matches phases
and tasks by ID, then by slug, and Work Log entries by ID, then by content, keeping their stored IDs too.
Rows the markdown no longer has, including tasks added with `tasks create`, are deleted:

```sh
gad plans convert go/testdata/plans/basic.md | gad plans update <plan-id> >/dev/null
# saved basic (<plan-id>): 2 phases, 4 tasks (6 existing IDs kept) (no changes)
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

SQLite's losing values stay in `changes` (`gad plans render <id> --as-of <change-id>`); the file's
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
- **Pull** leaves out paused, completed and archived plans, even when you name a directory. It covers the plans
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
gad plans render 2026-12-01-demo --section "Project Background"   # then, edited, as JSON:
gad plans update 2026-12-01-demo '{"background": "…"}'     # the whole section
gad log create 2026-12-01-demo '{"task": "1.2", "body": "- Done."}'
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
- **Sections:** Project Background and Agent Instructions aren't markdown parts: each is set whole as JSON, with
  `gad plans update <plan> '{"background": "…"}'`, so text that you take out is deleted. A Work Log entry is added
  with `gad log create`. Blockers, Links and Artifacts have their own commands.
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

A plan can also be `paused`: set aside without being closed, for one you mean to come back to. A
paused plan leaves the Blockers page and the lists of active plans (`tasks list`, `tasks next` and
`sync pull --all` with no plan named, and `plans list --status active`), and `tasks start` and `tasks next` refuse to start work on it,
telling the agent to stop. An agent already on one of its tasks isn't stopped: pausing warns which
tasks are in progress, and their agents can still finish them. Pausing only hides the plan: its
questions and actions take answers and comments, which go to agents as on an active plan (Send,
`gad runs start` on a question). Only an open plan is paused (a closed one is reopened first), and
making it `active` resumes it:

```sh
gad plans update <plan-id> '{"status": "paused"}'   # set it aside
gad plans update <plan-id> '{"status": "active"}'   # take it up again
gad plans list --status paused                       # the plans set aside
```

## Plan tags

A plan can carry `tags`: short labels agents give it, which the Plans page of `gad serve` shows under
each title and filters by (only the plans with some tags, or every plan but those). A tag is
lower-case letters, digits and hyphens, 1 to 32 characters, starting with a letter or digit (`ui`,
`batch-2`). gad keeps them sorted and each once, and leaves the field out of a plan that has none. In markdown they're a line of the
header, after Related Plans, which `plans render` and `sync pull` write for a plan that has tags:
`- **Tags**: batch-2, ui`. Editing it and pushing changes them. A file without the line, or with
nothing after it, keeps them, as does a whole document without `tags`, so they're cleared only with
`[]`:

```sh
gad plans tag <plan> ui batch-2                  # add, keeping the others
gad plans tag <plan> batch-2 --remove            # take one off
gad plans update <plan> '{"tags": ["ui"]}'       # the whole list; [] clears it
gad plans update <plan> '{"add_tags": ["ui"]}'   # or remove_tags: merged in the update's transaction
gad plans create '{"title": "…", "tags": ["ui"]}'
gad plans list --tag ui,cli --not-tag batch-2    # any of --tag, none of --not-tag
```

Reuse a tag other plans have (`gad plans tags --all-repos` lists them, with how many plans carry each)
before making a near-twin of it. A change of tags is in the plan's history, and undoes, like any
other.

## Reviews

A plan records when the user last reviewed it, and when an AI last did and with which model. `plans list` prints them
in each plan's `review`, with how many changes to the plan's text came after each: a title, a task's text, a section,
a question's text, a link or an artifact. A task's status, an answer, a comment or a Work Log entry isn't one.

```sh
gad plans review <plan> --user-asked "I read it, looks good"   # the user's review, now
gad plans review <plan> --clear --user-asked "mark it unread"    # not reviewed again
gad plans review <plan> --ai --model opus_5.5                    # an AI's review, by the review skill
gad plans list --review changed                                  # none, changed or current
```

- **Shown only.** Nothing waits on a review: agents can start a plan nobody reviewed.
- **The user's review is theirs.** An agent records it, or clears it, only when the user says so in the chat, and sends
  their words with `--user-asked`, as for a plan's Agent Instructions.
- `plans update` takes the same as header fields: `{"reviewed": true}`, `{"reviewed": false}`, and
  `{"ai_review_model": "opus_5.5"}` or `null`. Setting one moves no `updated_at`; history records it, so it undoes.

## Priorities

Tasks, plans, blockers (questions, actions and waits) and requests each have a `priority`: `highest`, `high`, `medium`,
`low` or `lowest`. It's `medium` unless you say otherwise, and it can change at any time, from the commands below, the
API or the page. `get` and `list` print it.

```sh
gad tasks update <plan>:1.2 '{"priority": "highest"}'
gad plans update <plan> '{"priority": "high"}'
gad plans list --priority highest,high                # plans with either
gad blockers update <plan>:B1 '{"priority": "low"}'   # a question, an action or a wait, at any time
gad requests update 12 '{"priority": "high"}'         # open or finished
gad requests update 12 '{"blockers": [{"slug": "B1", "priority": "low"}]}'   # its own, while it's open
```

- **Only a task's decides what's next.** `tasks next` takes a plan's open tasks from highest to lowest. The others are
  for the user and agents to read when they decide what to do: `tasks next` across plans, the order requests are checked in
  and the order questions go to agents don't follow them.
- **Each has its own.** A blocker doesn't take the priority of the tasks it holds up. Tasks that wait on the same task
  share that blocker, so they share its priority.
- **In markdown** a task's is its column in the Task List, a plan's a line of the header (`- **Priority**: High`), and a
  question's or an action's a line of its entry (`**Priority**: High`). A medium plan, question or action has no line, and a
  file without the line keeps the stored one, so write `Medium` to set it back. The table in `## Blockers` doesn't show
  the waits' priorities.
- **Undo.** A change is in the plan's history and undoes like any other. Requests have no history, so one on a request or
  its blockers doesn't: set it again.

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

Renumbering rewrites the task numbers, the Task Breakdown headings, and the titles of Work Log entries about those
tasks; blockers and links follow by ID. Other text that names an old number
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
yet. Both can be in another plan. A question or action keeps the title, body and kind it was filed with.
One that's no longer right is replaced (`gad blockers create` with `replaces` and `why`), and one that isn't needed is
resolved as `Dropped: <why>`. Once the user has replied or commented on it, an agent does either only with `user_asked`,
their words, or after `Request changes:`. After `Clarify:`, only the agents that `gad serve` starts may replace it without
asking, when its own words were unclear ([gad web page](web-page.md)). Only the user can delete one.

gad checks how a new one is written, before you see it. From an agent it refuses what you couldn't answer: no body, an
action without steps, options that the page can't show, a choice with no recommendation, several decisions in one, or
an approval that names nothing to look at. The message says how to write it. It only warns about what may be fine, such as
a long body or a task given by number alone, and about your own. This holds for `gad blockers create`, `gad plans create`
and `update`, and a push. One that's stored already doesn't stop its plan from saving.

**A second agent reads what's left before you're asked**, when a `gad serve` with a reviewer runs (in the last minute, on
any machine with this database) and has a checkout of the plan's repo. The command doesn't wait for it: it returns at once, and says that the
question is being reviewed first (`not_ready`, step `checking`). It holds up its tasks meanwhile. A clear question is yours
after one look, and an unclear one is rewritten first, in place, once; `gad changes` has both texts. What's still wrong then, or
why it couldn't be checked, is a comment on it. You're asked after 10 minutes however far that is, and after 30 seconds when no
server takes it. Answer or comment earlier, and the review is dropped and the words stay. Questions filed together, or in a new plan,
are read together.

A question or action has a `status`: `not_ready` (waits on something, or with the `step` `checking` is being reviewed first), `open` (yours; `step` `failed` if a review
couldn't finish), `ready` (replied on the page, not sent), `review` (an agent's; `gad tasks next` offers it), `done`
or `dropped`. Only a review closes it, and its tasks stay blocked until then: `{"outcome": "A: …", "review": "what you
checked"}` records and closes in one call, `{"outcome": null, "review": "…"}` asks again (once), and
`{"resolved_at": null}` reopens.

An outcome that starts with a mark sends the blocker back to an agent instead of answering it: `Clarify:` and
`Request changes:` on a question, and `Other:` ("Something else instead" on the page) on a question or an action. An
`Other:` note says what to do instead of deciding, such as drop this question because another one covers it. The agent
does all of it or none: on `gad serve` a run does it as soon as you submit, and otherwise `gad tasks next` offers the
blocker with the steps to take on stderr, ending with an outcome `Dropped: …`, or `{"outcome": null}` to hand it back
with a comment that says why. A note covers every question it names.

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
plan, as 4.3 above has. One with a reply that no review has closed is `open: <the reply>`, a question that was
sent back `open: Clarify: <what's unclear>`, and one with a note for something else `open: Other: <the note>`.

Older files have a row of kind `user` for each action, and each question as a `**Decision:**` row of the Task List, with
its number there. A push reads both and writes them as entries, and a question keeps that number: `### 1.2 — Keep it?`

## Comments

A **comment** is something you or an agent wrote on a task or a blocker. A question is a
blocker, so a comment on one has its `blocker_id`. A comment may reply to another one, and then has its `parent_id`.

```sh
gad comments create '{"task_id": "basic:1.2", "body": "Option B needs a migration."}'
gad comments create '{"parent_id": "<comment-id>", "body": "Then A."}'   # on the same task
gad comments list basic
```

- **gad fills in who posted it and where:** actor, agent, session, host, repo and directory. Without
  `--actor` or `GAD_ACTOR`, a coding agent's actor is `agent`.
- **`blocker_id`** can be any blocker but one that waits on a task: comment on that task.
- **Your answers on the web page are comments too,** of the kind `answer`, or `send_back` for a question you
  sent back ([gad web page](web-page.md)). Those posted with the command are of the kind `comment`.
- **What an agent's reply changed is a comment too,** posted by gad under what it replies to, of the kind `changed`,
  `proposed` (kept as a draft request, for you to apply or discard) or `unchanged`. Its last line names the change or
  the request: `<!-- gad:change <id> -->` or `<!-- gad:proposal <id> -->`. The page shows them as the
  Conversation's entries. They can't be posted with the command.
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

The heading is the task's number and title, so a new title from `gad tasks update` changes it too. Any other entry (for
a phase or several tasks, with labels of its own such as `**Decision (…)**:`, or with text before the first label) is
refused when the plan is saved, with why its labels aren't read: put the text in the four fields, or in a note
artifact. `render`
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

Refused, with the reason: an empty value (send `null`) and a field on a to-do. On a `sync push`, each field merges
on its own.

## Sections and the Work Log

A plan's text outside its tasks is its Project Background, its Agent Instructions and its Work Log. The two sections
are set whole, each its markdown or `null` to clear it, and an entry is added last in the Work Log:

```sh
gad plans update <plan> '{"background": "Why the plan exists."}'
gad plans update <plan> '{"instructions": "Ask before pushing."}' --user-asked "add: ask me before you push"
gad log create <plan> '{"task": "1.2", "body": "- **1.2**: done"}'   # task and title are optional
```

An agent's change to Agent Instructions needs the user's words (`--user-asked`). They're named by the plan and the
section, `<plan>:background` and `<plan>:instructions`; a Work Log entry's slug is derived at every save:
`log_task_<task>` for one about a task (`log_task_1.2`, then `log_task_1.2_2`), else `log_<n>` in order. A "note" is
otherwise a note artifact (`gad artifacts create` with kind `note`).

`gad notes` is the old name of these commands, and goes in a later release: each still runs, with a warning. Its
commands work like the `tasks` ones, single or bulk, with kinds `background`, `instructions` and `log`. They're also
the only way, for now, to change or delete a Work Log entry (`gad notes update <entry> '{"body": "…"}'`,
`gad notes delete <entry>`).

Task Breakdown, Work Log and Future to-dos each open with a few lines from the plan template saying what the section
holds. gad writes them itself and doesn't store them. A Work Log whose own opening text (an entry with no title and
no task) is there shows that instead.

## History

Every command that writes records who made the change, where, and the rows it changed, and nothing is pruned.
Sessions, runs, requests, undo and sharing one server are in [History](history.md).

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
| Repo   | `<repo>/.config/gad/`, the nearest one above the working directory (below `~`)  | `config.toml` (committed, or each checkout's own), and optionally `gad.db` and `logs/` (gitignored) |

Precedence, highest first: a flag (`--db`, `--actor`), an env var (deprecated, with a warning: `GAD_DB`, `GAD_SERVER`, `GAD_ACTOR`,
`GAD_LOG_LEVEL`, `GAD_UI_PORT`, `GAD_API_PORT`), the repo layer, the global layer, the built-in default. A relative
path resolves against its own layer's root: the global dir, or the repo root.

```sh
gad config init          # writes ~/.config/gad/config.example.toml, and config.toml if missing
gad config init --repo   # writes <git root>/.config/gad/config.toml, and prints lines for AGENTS.md
gad config show          # settings (each value and its source), and runtime (paths, and which gad this is)
```

The keys: `db.path`, `db.use` (repo only: "The database", below), `db.max_manual_backups`, `db.max_auto_backups` and `db.backup_folder` (global only: "Backups", below), `server.name` (with `[servers.<name>] url`, global only: "The database", below), `log.level`, `log.max_size_mb`, `log.max_backups`, `log.rotate_hours`, `log.poll_rotate_hours`, `log.poll_max_backups`, `identity.actor`,
`plans.stale_after_days` (when `gad plans list` calls a plan stale; default 14), `serve.port` (where
`gad serve` shows the page; default 8989) and `serve.api_port` (where its API is, for the page and gad on other
machines; default 8990; [servers](servers.md)) (a trusted repo's can set its own, for one checkout alone), `serve.agents` (whether `gad serve` runs
agents: the global config's for a server on the shared database, and a trusted checkout's for a server on its own, off when
it leaves it out), `serve.hosts` (global only: the names
`gad serve` answers to besides localhost, such as the one a TLS proxy in front of it passes on), `delegation.trusted_dirs` (global only), `agents.read_dirs` (the folders every request's agent reads, "What an agent
reads" above; a trusted repo's replaces the global one; its old name, `delegation.read_dirs`, still works, with a warning), `agents.parallel`, `agents.author.model` and
`.effort`, and `agents.reviewer.model` and `.effort` (global only: how many agents work at a time on this machine, and the Claude model and
effort each runs as) and `binary.path` (repo only), and `update.auto`, `update.check_hours`, `update.channel`, `update.rc_repo` and `update.dev_repo` (global only; "Updates", below). Every one is described in `docs/config.example.toml` (a copy of
`go/internal/config/config.example.toml`, which a test keeps in step) and
`go/internal/config/repo.example.toml`. An unknown key, or a malformed file, stops every command
with exit 1. `plans.repo`, from before gad kept plans' files itself, still loads, with a warning ("Moving off a plans repo").

**The database.** `--db` picks the SQLite file; `--db repo` is the checkout's own, `.config/gad/gad.db`
beside its `.config/gad/config.toml`, and `--db global` the one every repo shares. Without it, gad uses `$GAD_DB`, then
`db.path`, then `~/.config/gad/gad.db`. So every repo and checkout shares the global database unless its
`.config/gad/config.toml` sets one of its own.

A gad built in a checkout of gad itself is the exception: it uses that checkout's own database, so that a migration that isn't
released stays out of the shared one. The database starts as a copy of the shared one, and `bin/gad serve` brings it up to
date. `[db] use = "global"` in the checkout's config, or `--db global`, sends it to the shared one
(`docs/local_gad.md`, "Which database gad uses").
`gad db` manages a checkout's own database: `copy-global` fills it with a copy of the shared one (`--force`
replaces one that's there), `clear-repo` deletes it, and `set-config repo|global|default` picks one in the checkout's
config, or takes the choice out.

`gad serve` starts agents for the work queued in its database, without asking. So that a database someone else
committed to a repo can't run agents on your computer, a database inside a git repo has to be ignored by git, and
neither it nor its `-wal`, `-shm` or `-journal` file may be tracked. A database that a repo's config chooses must be
in that config's own git repo, not a copy in a folder another repo ignores. The shared database is always allowed.

A gad server on another machine is named in the global config, `[servers.<name>] url` (https, or
`http://localhost:<port>` through an SSH tunnel), and picked with `[server] name` there or in a trusted repo's
config, or `GAD_SERVER`. Of `db.path` and `server.name`, the one set closer to the command wins (`GAD_DB` over a
repo's over the global one), and a layer may not set both. While one is in effect, commands go to it, and one it
doesn't serve yet fails instead of falling back to this machine's database, unless `--db` names one ("One server for
several machines", below). `gad config show` prints `server.name`, its source and `runtime.server_url`.

```sh
GAD_DB=/tmp/plans.db gad plans render <plan-id>   # plan not found, until you create it there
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
- **To move a plan to another repo, branch or checkout,** such as one imported from the wrong checkout:
  `gad plans update <plan> '{"repo": "github.com/acme/shop", "branch": "feat/x", "worktree": "~/code/shop-x"}'`. `repo`
  may be a remote's URL, or a folder name for a repo with no remote; `null` clears one, and the next store from a checkout fills it in again.
- **A plan stored before gad recorded this** is in every repo's lists until its next `sync push`.
- **Two repos can't both have a plan with the same file name.**

A newer gad upgrades the database when it opens it. It first copies it to
`<database>.bak-migration-<day>-v<old version>` ("Backups", below), such as `gad.db.bak-migration-20261204-v6`, and
says so on stderr. A second one that day from the same version ends in `-2`. An older gad named it
`<database>.bak-v<version>-<time>`.
To go back to the older gad, stop every gad, delete the database's `-wal` and `-shm` files, and move the copy over the
database: `db backup-restore` upgrades what it restores. Take out config keys that the older gad doesn't know, such as
`db.backup_folder` ("Backups", below): it refuses a config that has one.
A gad built in a checkout never creates or upgrades the global database, since its migration may not be merged. A
prerelease does only with `gad db migrate` ("Updates", below), since its migration may still change.
From then on an older gad refuses it, reads
included, with `is at version 3, but this gad only knows versions up to 2`: update the older gad.

#### Backups

Before its first write of each day (in your time zone), gad copies the database to `<database>.bak-day-<date>`, beside
it or in `db.backup_folder` (below). If that fails, gad warns, goes on, and tries again at the next write. `gad db backup` makes one when you ask,
`<database>.bak-manual-<time>-<suffix>`.

```sh
gad db backup before-import                   # now; the suffix is optional
gad db backup-ls                              # these, the daily ones, and those from before an upgrade or a restore
gad db backup-restore day-20261204 --dry-run    # check that it can be restored, and change nothing
gad db backup-restore day-20261204
```

A restore replaces everything: every repo's plans, with their history and comments. It first makes a backup of the
database as it is, `<database>.bak-prerestore-<time>-v<version>`, and prints its name as `saved`: restore that one to
go back. `gad serve` can stay open, but let
agents finish first, since a write during the restore can be lost. To take back single changes, use
[`changes undo`](history.md#undo).

Three settings in the global config (a repo can't set them):

| Key                     | Default             | What it does                                                                  |
|-------------------------|---------------------|-------------------------------------------------------------------------------|
| `db.max_manual_backups` | 10                  | How many `gad db backup` keeps. A new one past that deletes the oldest; gad warns from 60% of it. |
| `db.max_auto_backups`   | 20                  | How many daily backups and those from before a restore, or before `gad serve` brought a checkout's own database up to date, gad keeps, together. |
| `db.backup_folder`      | beside the database | Where the shared database's backups go                                        |

- **Of the backups from before an upgrade, the newest 5 always stay,** however old they are. They have no setting, and
  don't count toward the 20.
- **`db.backup_folder` can be on another disk.** gad doesn't create it: while it isn't there, a backup goes beside the
  database, with a warning. `backup-ls` and `backup-restore` look in both places, so earlier backups still count.
  If the folder was away for a while, two backups can have the same name: `backup-ls` shows both, and a restore asks you
  to move one to another folder first.
- **Use a folder that only you can write to.** A restore takes what's in the file, so anyone who can replace a backup
  there can change what it brings back.
- **On a disk that isn't always connected, use a folder inside it,** not the place it's mounted at. That place can be
  there without the disk, and gad would put backups in it that the disk then hides.
- **Give each database a folder of its own,** also when two machines share a disk: backups are told apart only by the
  database's filename. A database that a repo sets, or `--db`, keeps its backups beside it.
- **Before you set one of these,** update every gad on the machine: an older one refuses a config with a key it doesn't
  know. Restart `gad serve` after a change.
- **If the database file is gone,** `db backup-restore` makes it again.
- **If it's damaged,** so that gad can't open it, stop every gad, move it and its `-wal` and `-shm` files away, and
  then restore.
- **The copies are on the same disk,** unless `db.backup_folder` is on another, so they help against mistakes and not
  against a broken disk. For that, set it, or back up the global config dir (`~/.config/gad/`) with the rest of your home folder, as Time Machine does: the database
  holds every plan, with its files, comments and history. Restore a `gad.db.bak-day-*` copy from that backup, not
  `gad.db` itself, which may have been caught mid-write: put it beside the database, and `gad db backup-restore` it.
- **A database that a repo sets** (`db.path`, or `--db repo`) isn't in that folder: back it up too.
- **Don't copy the file yourself** while a gad has it open: the copy can miss the newest changes.

```sh
make db-status   # which migrations have run
make db-down     # undo the latest migration (undoing 00001 drops every table and its plans)
make db-redo     # undo the latest migration and apply it again
```

All the db targets take `DB=path` and default to the shared `~/.config/gad/gad.db`.
`make db`, `db-down` and `db-redo` refuse the shared one: only an installed gad may change its schema.

**A repo's own gad build** (how this repo uses it, worktrees included: `docs/local_gad.md`). When a
repo's `.config/gad/config.toml` sets `binary.path`, the gad on your PATH runs that binary instead
whenever you run gad inside the repo. It does this only if the repo is under a directory listed in
the global `delegation.trusted_dirs`, because a repo can commit its config, and it could name any
program. List a parent directory (`["~/code"]`) to trust every repo and worktree beneath
it. A repo inside another git repo there (cloned into an ignored folder, a submodule, a vendored
copy) isn't trusted, unless the list names it by itself; that repo's own worktrees are. The handover sets `GAD_DELEGATED=1`, which stops a second handover; set it yourself to run the
binary you typed. A binary that isn't built yet gets a warning, and the installed gad runs instead.
The handover reads only `binary.path` and `trusted_dirs`, leniently, so an installed gad older than
the repo's config (one that doesn't know a newer key) still hands over; whichever gad runs the
command checks the whole config strictly. This repo sets `binary.path` to its own build, the output of
`make gad`.

**Untrusted repos.** A repo that isn't under `delegation.trusted_dirs` still has its
`.config/gad/config.toml` read, but only a `db.path` that points inside the repo, or `db.use`, applies. gad
ignores the rest (`binary.path`, `server.name`, `log.*`, `identity.actor`, and a `db.path` outside the repo) and
prints a warning on every command, naming what it ignored. So a repo you clone can't point gad at
another database or change what it records. `gad config show` reports `runtime.repo_trusted`.

**Logs.** Each command writes a `start` and an `end` JSON line (log/slog), plus any `gad:` line it
prints on stderr. The start and end lines name the command (or `unknown`), the flags it parsed
(never their values) and the exit code. The copied `gad:` lines are the warnings and errors as
printed, cut to 500 characters, so they can quote input, such as a reference that wasn't found. The
log goes where the running binary lives: a binary inside a repo with a `.config/gad/` logs to
`<repo>/.config/gad/logs/gad.log`, and any other binary to `~/.config/gad/logs/gad.log`. A log rotates when it is over `log.max_size_mb` (default 5) or its first line is more than `log.rotate_hours` old
(default 24; 0 rotates by size only), at the next command or line: `gad.log` becomes `gad.log.1`, older ones shift up
one, and anything past `log.max_backups` (default 3) is deleted, as is any rotated file older than
`max_backups + 1` of those windows. So `gad.log` holds 3 to 4 days by default.
A server also writes `poll.log` beside it, for the client daemons' polls (one every 5 seconds from each machine,
which would fill `gad.log`). It has the same size limit and rotation, with its own `log.poll_rotate_hours` (default 3)
and `log.poll_max_backups` (default 1), so it holds 3 to 6 hours. A poll that fails is in `gad.log`.
With `max_backups = 0` a full log is just deleted.

`gad serve` also writes a `Request received` line for each HTTP request, except an open page's checks for changes
(`GET /api/version`) that succeed: `request_id` (also in the `X-Request-Id` response header), `method`, `url` (with its query
string), `proto`, `host`, `remote_addr`, `status`, `bytes` (of the response body), `duration_ms`,
`user_agent` and `referer`. It never logs a body or a cookie. A 5xx is logged at `error`, a page's checks on
its agents (`GET /api/plans/<slug>/agent`, `/api/requests/<number>/agent` and `/api/blockers/work`) at `debug`, and the rest at `info`, so `log.level = "warn"` leaves out all but the failures. A running server rotates the log too, and
follows along when another command does.

A write to the database that waits a second or more for its turn, or takes that long, gets a `Slow database write` line at
`warn`: `waited_ms`, `held_ms` (nobody else can write meanwhile), `caller` (the function in gad's code), `command`, `session`,
and `error` when it failed. After a "database is locked" error, look for the line with the long `held_ms`, in the log of
each gad that uses the database.
A run of an agent tries again for up to 2 minutes when the database is locked, with a line `The database is locked, trying again`
each time, so that a reply isn't lost.

Each time you ask agents for checks and replies, gad writes these lines too, all with the `request_id` of the request that sent it. Every blocker
gets a `claude -p` of its own, so `request_id` and `task` together name one run:

| `msg`               | When                                     | Fields, besides `request_id` and `plan`                              |
|---------------------|------------------------------------------|----------------------------------------------------------------------|
| `Blockers submitted` | you submitted                           | `blockers` (how many the page sent), `sent`, `refused`, `tasks` (those sent) |
| `Agent request sent` | gad starts Claude Code on a blocker; at most `agents.parallel` (2) run at a time | `task`, `kind` (`clarify` or `review`)         |
| `Agent request skipped` | an agent is already on that blocker      | `task`, `kind`, `under_way` (the `request_id` of that run)           |
| `Agent response received` | it replied, and gad saved that     | `task`, `kind`, `state` (`done`), `duration_ms`                      |
| `Agent request failed` | it gave no reply that gad could save; logged at `error` | the same (`failed`), `problem` and `detail`, which can quote up to 300 characters of what Claude Code said |
| `Agent request stopped` | you or gad stopped it                | the same (`stopped`); no `duration_ms` if it hadn't started          |
| `Agent response not used` | the question changed meanwhile     | the same (`changed`)                                                 |
| `Agent asked again: the plan moved` | what its changes name changed meanwhile | `task`, `kind`, `moved` (what changed)                    |
| `Draft reviewed`    | the second agent read what it wrote      | `task`, `kind`, `questions`, `changes`, `duration_ms`, `send_back` (how sure it was, 0 to 100, that each part would come back), `found` (how many problems) |
| `Draft not reviewed` | it couldn't, so what it wrote is saved as it is; at `warn` | the same, with `error` for the last two   |
| `The second try failed, so the first one's reply is saved` | at `warn` | `task`, `kind`, `error`                                          |

The terminal that `gad serve` runs in shows these lines at `info` and above, whatever
`log.level` is, each starting with its `msg` and without the longest fields. In dev mode, Vite serves the page itself, so only its API calls show.
`remote_addr` is always 127.0.0.1, as gad takes no other connections.

```sh
gad config logs -n 20 --json | jq -c '{time, msg, cmd, exit}'
gad config logs -n 200 --json | jq -c 'select(.msg == "Request received") | {time, method, url, status, duration_ms}'
gad config logs -n 1000 --json | jq -c 'select(.request_id == "<id>") | {time, msg, task, state, problem}'
```

## Updates

An installed gad updates itself from its GitHub releases. At most once in `update.check_hours` (default 24), a
command starts a check in the background and goes on without waiting for it. A newer release is
downloaded, compared with its checksum, run once and put in place of the old one, and it migrates the shared
database. The next command is the new gad, and says so once on stderr: `updated gad to v0.3.0 (was v0.2.0)`.

```sh
gad update                   # install the newest build of the channel now
gad update --check           # only look
gad update --version 0.2.0   # install that one, also an older one, or a prerelease (0.3.0-alpha.1)
gad version                  # which gad this is, and whether the installed one has a newer build
gad version --list           # each channel's builds, newest first, and the repo they come from
gad version --list rc        # only the rc channel's: release, rc or dev
gad db migrate               # apply a prerelease's migrations to the shared database, after a backup
```

**Channels.** `update.channel` in the global config says which builds `gad update` installs, and which gad says are
out (`docs/release_migrations.md` has the design):

| Channel   | `gad update` installs the newest of                                                         |
|-----------|---------------------------------------------------------------------------------------------|
| `release` | gad's releases (the default)                                                                |
| `rc`      | the releases, and the alpha, beta and rc builds of `update.rc_repo`                         |
| `dev`     | the releases, and the dev builds of `update.dev_repo`                                       |

The two repos, as `owner/name`, can be another one, such as a private repo where prereleases are tried; without
them it's gad's own. Releases come only from gad's own repo, and each repo gives only its own kind of build. The rc and
dev builds don't mix: dev builds are numbered by themselves, and each channel goes on to the release they come before.
The background check installs only releases, on every channel; on `rc` and `dev` it says once, for each newer build,
`gad v0.3.0-rc.1 is out on the rc channel (from acme/gad-dev), and this is v0.2.0. To install it: gad update`.

**Migrations.** After installing a newer release, `gad update` and the background check have the new gad migrate the
shared database, after a backup, and say which backup and how to restore it. A prerelease doesn't: its migrations can
still change before the release, and once they're applied, every older gad refuses the database. Its commands refuse
the shared database until you run `gad db migrate`, which takes the backup, migrates, and prints how to go back:
to an older gad, which refuses the migrated database, by copying the backup over it with every gad stopped; or with
this gad, by `gad db backup-restore`, which brings the backup up to its version. `--check` only says whether it's
due. On a machine with no shared database yet, it creates one. `gad update` says when a prerelease it installed needs
it.

**`gad version`** prints, for example:

```text
Checking upgrade: Upgrade available (0.2.0, and the global gad is 0.1.0). To install it: gad update
Channel: rc, with builds from acme/gad-dev
Current binary: /Users/me/.local/bin/gad
Current version: 0.1.0
```

The first line compares the global gad, the installed one that `gad update` replaces, with the newest build of the
channel. Otherwise it says `You're on the latest version`, or why it can't tell; `GAD_NO_UPGRADE_CHECK=1` leaves it out.
The `Channel` line shows only on the rc and dev channels. A build from source prints the commit it was built from. In a
repo with its own gad (`binary.path`), that build answers, and the check is about the installed gad that handed over;
`GAD_DELEGATED=1` asks the installed one. `gad version --list` lists the builds of each channel's repo: a repo it can't
read, such as a private one without a token, says why in its place, and the command fails once the others are listed.

`gad update` and `gad version` print text for a person; with `--json`, `gad update` prints
`{"from", "to", "repo", "exe", "updated"}`, `gad version` prints `{"upgrade", "channel", "from", "exe", "version"}`, and
`gad version --list` prints `{"channel", "sources": [{"channel", "repo", "builds": [{"version", "installed"}], "error"}]}`.

- **To turn it off,** set `auto = false` under `[update]` in `~/.config/gad/config.toml`. `gad update` still works.
  First update every gad on the machine, builds in checkouts included: one from before v0.3.0 refuses to run
  with an `[update]` section.
- **It never checks by itself** when `$CI` is set, in a build from source, in a gad inside a checkout, or when it
  can't write to gad's directory or the global one.
- **In a repo with its own gad** (`binary.path`), it's still the installed gad that's updated, by `gad update` too.
- **After a failure,** such as no network, it tries again an hour later, and says nothing. The reason is in
  `gad config logs` and in `update.json`.
- **After going back** to an older release, automatic updates pass over the ones up to the newest known then, and go
  on with the next. `gad update` installs the latest all the same. An older gad refuses a database that a newer one
  has upgraded: "The database", above, says how to go back.
- **A prerelease** (`-dev.N`, `-alpha.N`, `-beta.N` or `-rc.N`) is installed only by `gad update`: when you name it,
  or on its channel. It updates itself to the next release, never to another prerelease, and creates or upgrades the
  shared database only with `gad db migrate`: `docs/releasing.md`, "Prereleases".
- **It needs no login** for gad's own repo. Only when GitHub's hourly limit for requests without one is used up
  (everyone on your network shares it) does gad use a token: `$GH_TOKEN`, else `$GITHUB_TOKEN`, else the one `gh` has
  stored. Another repo (`update.rc_repo`, `update.dev_repo`) is asked with that token from the first request, since a
  private one answers 404 without; without a token, the background check passes over it and says nothing.
- **A running `gad serve`** restarts by itself as the new gad, within 10 minutes and on the same address. Agents that are
  working finish first. Waiting ones don't start: submit them again after the restart. An open page loads again, or
  offers to while it has something you haven't saved. If the new gad can't start or can't open the database, the old one
  goes on and says why on stderr. The update migrates the database, so until the restart an older server may refuse to
  save. A server from before v0.3.0 doesn't restart: do that by hand.
- **A prerelease's `gad serve`** on a shared database that needs `gad db migrate` stops, and says to run it, then
  `gad daemon restart`. Run by `gad daemon`, it exits 0, so that systemd and launchd don't start it again every few
  seconds, and `gad daemon status` says why it stopped.
- **The checksum** comes from the same release as the archive. It catches a broken download, and not someone
  else publishing a release.
- **Its files** are in the global directory: `update.json` (the last check, the latest release, the last error, the
  release that's held back and the newest prerelease announced), `update.lock`, `update.notice` until the next command
  has shown it, and `serve.stopped` while the daemon's `gad serve` is stopped for `gad db migrate`.

## Skills

```sh
gad skills install                      # only say what it would write to ~/.claude/skills/
gad skills install --yes                # write gad's skills there (--scope global, the default)
gad skills install --scope repo --yes   # to the git repo's .claude/skills/ instead
gad skills install --replace --yes      # also replace the skills that differ from gad's
gad skills install --check              # are the installed skills up to date?
```

Without `--yes` it writes nothing: it lists what it would do and ends with the command that does it. (`--dry-run`
does the same, and wins over `--yes`.) That's unlike other commands that write, which write unless given
`--dry-run`: this one writes into a folder of yours, where a skill you've edited could be replaced.

It writes the skills this gad was built with, one folder each: the plan skills, `move-on` and `audit-friction`. A skill
folder that's there already and the same is left alone; one that differs, by your own edits or another gad's version,
is skipped and named, until you run it with `--replace`, which replaces those folders whole. It never touches other
folders there. Each skill is written to a temporary folder beside it and renamed into place.

The skills don't update with gad: after `gad update`, run `gad skills install --yes` again, with `--replace` for the skills
the new gad changed (it replaces your edits to those too). A script that lost its executable bit counts as changed. With `--json` it prints
`{"dir", "skills": [{"name", "outcome"}], "dry_run"}`, each outcome `installed`, `unchanged`, `replaced` or
`skipped`. The skills are a copy of the repo's `.claude/skills/` in `go/internal/skills/files` (`make generate`).

`--check` writes nothing: it says whether each skill is `missing`, `differs` (by your edits or another gad's version)
or `up_to_date`, and the command that installs the missing ones or replaces the others. Like `gad db migrate --check`,
it exits 0 either way: with `--json`, `{"dir", "skills": [{"name", "state"}], "pending"}`, where `pending` is true when
any skill isn't up to date.

## Uninstall

```sh
gad uninstall               # stop the daemon and remove the installed gad
gad uninstall --dry-run     # only say what it would remove
gad uninstall --all --yes   # also delete the config folder, with all your plans
```

- **Without `--all`** it leaves the config folder (`~/.config/gad`) with the config, the logs, and the database with
  your plans and its backups. It prints where the folder is and the command that deletes it, as there's no gad left to
  do it. A gad you install later goes on with that folder.
- **`--all` deletes the plans and every backup for good.** It doesn't prompt, so it needs `--yes` when the folder has
  anything but gad's config, logs and update files, and it names what that is.
- **`--all` refuses, and removes nothing,**
  - when the folder could hold something else: `$GAD_HOME` names one that isn't called `gad` or `.gad`, a checkout's own
    `.config/gad/`, a link, a git checkout, or a folder with the gad program or your home directory in it
  - when `config.toml` can't be read, as it says which database and ports gad uses
  - while a `gad serve` answers on the configured ports, or on this shell's `$GAD_UI_PORT` or `$GAD_API_PORT`. Stop one
    on any other port yourself, and don't start one meanwhile.
- **A database or backups outside the folder** (`db.path`, `db.backup_folder`) are left, also with `--all`.
- **It removes the installed gad,** also in a repo with its own gad (`binary.path`). It leaves builds from source,
  each repo's `.config/gad/` and the skills in `~/.claude/skills/`.
- With `--json` it prints `{"exe", "daemon", "config_dir", "config_removed", "db", "backups", "dry_run"}`.

## Web page

`gad serve` shows the plans, their blockers and requests in a web page, and runs agents on what you send
them: [gad web page](web-page.md).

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
