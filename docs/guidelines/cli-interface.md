# CLI interface

These rules cover how every `gad` command is shaped: the command structure, how it reads input,
what it prints, and how it reports failure. They apply to the commands that exist now and to any
new ones. gad's main users are agents, which run a command, parse its output and send edits back.
So the rules favor output a program can parse, input that round-trips, and errors that say what
to do next.

JSON field names, IDs and timestamps follow `docs/guidelines/schema.md`.

Code: `go/cli/cli.go` (dispatch, exit codes, output), `go/cli/help.go` and
`go/cli/help/` (help), `go/cli/input.go` and
`go/cli/bulk.go` (input), `go/internal/store/tx.go` (transactions).

## Command structure

- **`gad <noun> <verb> [flags] [args]`.** Nouns are plural (`plans`, `tasks`). Each noun has the
  five CRUD verbs `list`, `get`, `create`, `update` and `delete`. A noun may add its own verbs,
  as `plans convert` does. Register a command in `commands` in `cli.go` and write its help (see Help, below).
  `changes` and `workspaces` are written by gad itself, so they have only `list`, and `get` for a workspace.
  `machines` too, but a machine can be renamed, with `update`.
  `runs` is a log that's only added to, so it has `list` and `start`.
  Four nouns aren't things gad stores. `daemon` (`start`, `stop`, `status`) keeps `gad serve` running, is about the
  installed gad and the shared database whatever repo it's run in, and prints one status document. `config` (`show`, `init`, `logs`) reads and sets up gad's own
  config files. The third is `sync`, whose `push` and `pull` move a plan between its
  markdown file and SQLite. It keeps that workflow apart from the `plans` CRUD verbs, and has no
  CRUD verbs of its own. The fourth is `skills`, whose `install` writes the agent skills gad was built with.
  A retired command stays registered as a
  usage error naming its replacement (`plans apply` → `gad sync push`).
- **Seven commands take no verb: `gad help`, `gad schema`, `gad version`, `gad update`, `gad uninstall`, `gad serve` and `gad respond`.** The
  first three describe gad itself. `gad update` replaces the installed gad, `gad uninstall` removes it, and neither opens a database. `gad serve` runs the web page and its API until interrupted, so it
  prints no JSON: its address goes to stderr. `gad respond` replaces itself with a Claude Code session, so it prints no JSON
  either: `--dry-run` prints the command line on stdout, as text for a person. A new one goes in `verbless` in `help.go`, and in `topHelp`'s "commands with no verb". `gad version` (also `gad --version`), `gad update` and `gad uninstall` print text, since they're for people (see Output). `gad schema <name>` (plan, phase, task, note, blocker, link, artifact,
  comment, change, change_item, workspace, machine, run, request, or all) prints each field's name, type and one-line title, read from the
  JSON Schemas in `go/schema/` (the `title` of every property; `TestFieldTitles` requires one). Like
  help, its text goes to stderr; `--json` prints the definition as standalone JSON Schema on
  stdout. A new field gets a `title` in its schema, and `gad schema` shows it with no other
  change.

  | Verb     | Arguments                       | Reads stdin          | Prints on stdout                                                   |
  |----------|---------------------------------|----------------------|--------------------------------------------------------------------|
  | `list`   | the parent's ID, filter flags   | no                   | a list document (`{"plans": […]}`, `{"tasks": […]}`)                |
  | `get`    | one or more IDs                 | no                   | one ID: the document. Several: a list, in argument order            |
  | `create` | `[json]`                        | when `[json]` is left out | what was stored, as `get` prints it                            |
  | `update` | `<id> [json]`, or a bulk body   | when `[json]` is left out | what was stored, as `get` prints it                            |
  | `delete` | one or more IDs, or a bulk body | when there are no IDs | what was deleted, as `get` printed it                             |

  The parent's ID is optional where a list across parents is useful. `tasks list` and
  `tasks next` with no `<plan-id>` cover every active plan of the git repo they're run in (`--all-repos` covers
  every repo's, as it does for `plans list` and `blockers list`; `--plan-status` widens them to
  completed, archived or all), plan by plan in `plans list` order; `blockers list` covers plans
  of every status.
  The output shape doesn't change for `list` (each item already carries `plan_id`, so it still
  pipes into `update` and `delete`); `tasks next` gives one pick per plan,
  `{"plans": [{"plan_id", "slug", "task", "skipped"}]}`, since priority ranks tasks only within a
  plan. It leaves out plans with no task to pick or pass over (no tasks, or all finished), so it
  isn't a list of the active plans; `plans list` is. A flag that only makes sense inside one plan (`--phase`) still needs the plan's ID.

- **Rows are named by ID or by reference.** A reference is a plan's slug (`plans render basic`),
  or `<plan-slug>:<slug>` for anything in a plan (`tasks get basic:1.2`, `phases get
  basic:2`). Where the plan is already known, a bare slug works too: a body item's
  `phase_id`, `task_id`, `from_task_id`, `blocking_task_id` or `to_task_id` beside its `plan_id`
  (or its stored row's plan), and `--task` or `--phase` on a command that names the plan. A
  positional item argument always needs the full form. References resolve against the database
  before the command changes anything (`resolve.go`), so a body that renames a row can't name it
  by its new slug in the same command. One field is the exception: `blocks`, on `tasks create`, may
  name tasks the same body adds, so a task and the decision it waits on go in one call. An
  artifact's `task_ids` take bare slugs too, even on an update that names no `plan_id`. Output
  always carries IDs.
- **Several IDs mean all or none.** `tasks get A B` and `plans delete A B` check every ID before
  doing anything, and a repeated ID is an error.
- **Flags can come before or after the arguments** (`parseFlags`), and `--` ends the flags.
  Every command takes `--db` (a path, `repo` or `global`), which defaults to `$GAD_DB`, else `db.path` from the config
  layers (`docs/cli.md`, "Config, database and logs"), else `~/.config/gad/gad.db`. A command that writes
  takes `--dry-run`.
- **Commands that write print the same thing as a read.** `create` and `update` print the stored
  result, and `delete` prints what was removed. That way the agent never has to run a second
  command to see what happened, and a delete can be undone by sending its output to `create`.
- **No prompts and no interactive mode.** `delete` doesn't ask first. Anyone who wants a preview
  runs `--dry-run`. `gad uninstall --all`, which deletes every plan and backup, needs `--yes`, and so does `gad skills
  install`, which writes into the user's own skills folder: without it, it only previews (`--dry-run` is accepted as
  that default).

## Input

### Where it comes from

A `[json]` argument is one of:

| Form                              | Example                                  | Name in errors |
|-----------------------------------|------------------------------------------|----------------|
| Inline, starting with `{` or `[`  | `gad tasks update <id> '{"status": "completed"}'` | `<argument>`   |
| stdin, when the argument is left out | `gad tasks create < task.json`        | `<stdin>`      |
| stdin, when the argument is `-`   | `… \| gad tasks create -`                 | `<stdin>`      |

- **Plans are also written as markdown on stdin,** a whole one or one part: `plans create`, and
  `tasks` and `notes` `create` and `update` (`gad help markdown`). It's markdown when it isn't JSON.
  - A part has the sections and labels of a plan file. A line of a task that's left out stays as it
    was, and an empty one clears the field.
  - A part that's read carries its ID and the plan's version in the comment on its first line, and
    can't be saved without them. What differs from that version is the agent's change; everything
    else stays as it's stored. When both changed one field or note, the command fails, and the error
    ends with the part as it is now, ready to change and send back.
  - Text that gad has no place for is refused, with its line, never dropped.
- **gad never opens a file named in `[json]`.** Anything else is rejected with a hint to redirect
  the file (`< task.json`), and a `.md` argument also points to `sync push`. This keeps a
  mistyped ID from being read as a path, and keeps file access in the shell, where the caller can
  see it. Five exceptions, all explicit about the files they touch:
  - `plans convert [file.md]` reads a markdown file.
  - `plans validate <file.md>…` reads markdown files, each path ending in `.md`. It writes no
    file, and never opens `--db` or `$GAD_DB`: it stores the plans in a fresh in-memory
    database.
  - `plans files [<plan-id>] [--dir plans]` reads the directory: `<dir>/<slug>.md` for its links,
    and the names of the files in `<dir>`'s subfolders (with no `<plan-id>`, every plan file there, the
    artifact files they link to, and the first lines of notes and research, for `gad:no-plan`). It
    writes nothing and stores nothing; the database gives it the plans' slugs and artifacts. `sync push` reads the same files of the
    directory it pushes from, to warn about the ones that aren't an artifact of any plan.
  - The sync commands: `sync push <dir>/<slug>.md` reads the file and its hidden base,
    `<dir>/.<slug>.gad.base.json`, and writes back the file, the base and the hidden working
    copy, `<dir>/.<slug>.gad.json`; `sync pull <id> [--dir plans]` writes those three. Apart
    from `config init`, `gad update` and `gad uninstall`, they're the only commands that write files, and the only path they take must end in `.md`, so an ID
    can't be mistaken for one. With `--all`, the argument is a directory instead (default `plans`), and
    the command covers every plan, all or none. Each write goes through a temporary file and a rename. It replaces `plans pull` and `plans apply`.
  - `skills install` takes no path either: it writes `~/.claude/skills/`, or with `--scope repo` the git root's
    `.claude/skills/`, one folder a skill, replacing one that differs only with `--replace`, and writing only with
    `--yes`.
  - `config init` takes no path. It writes `config.example.toml` (always) and `config.toml` (only
    when missing) in the global config dir; with `--repo` it writes `<git root>/.config/gad/config.toml`,
    refusing to replace one.
- **Empty stdin with no other input is a usage error** (exit 2), not "invalid JSON". So
  `gad tasks update < /dev/null` prints the one-line usage error.
- **A terminal on stdin counts as empty,** so a command run without its input says what it wants
  instead of waiting. An explicit `-` still reads what's typed or pasted there, up to Ctrl-D. Read
  stdin with `readInput`, `markdownInput` or `readStdin`, which do this.

### Shapes

Every JSON input is a single object. Which kind of object it is depends on its keys:

| Shape                                  | Used by                         | How gad tells it apart                  |
|----------------------------------------|---------------------------------|-----------------------------------------|
| One task's fields                      | `tasks create`, `update`, `delete` | the default                          |
| `{"task": {…}}`, as `tasks get` prints it | `tasks update`, `delete`     | a `task` key, and no other key           |
| A bulk body, `{"tasks": [<item>, …]}`  | `tasks create`, `update`, `delete` | a `tasks` key, and no other key       |
| A whole plan document                  | `plans create`, `plans update`  | a `plan` key                             |
| Plan header fields                     | `plans create`, `plans update`  | no `plan` key                            |

- **A bare array is never input.** Several items always go in the `{"tasks": […]}` wrapper, the
  same shape `tasks list` prints. A bare array is rejected with
  `want a JSON object, not an array. For several tasks, wrap them: {"tasks": [...]}`.
- **Output goes back in as input.** `tasks list` and `tasks get` output can be piped to
  `tasks update` or `tasks delete`, and `delete` output can be piped to `create`. A new output
  shape must keep this working.
- **No version field.** Documents have no `schema_version`. The project is young, and the CLI
  and the web app ship together. If a breaking format change ever needs one, add it then.
- **Each update or delete item names its own task**, with `id`. A single-object update can take
  the ID as an argument instead. A bulk body together with a `<task-id>` argument is a usage error.

### Validation

- **Strict.** An unknown field is an error that lists the allowed fields. gad never ignores a
  field silently, because an agent that misspells `stauts` needs to find out.
- **Every value is decoded into a Go type and written field by field** with bound parameters.
  There is no SQL in input (`--where`, raw filters): an agent fetches IDs with `list` or `get`,
  then sends a body.
- **Ownership and links are checked.** A task's `phase_id` must be a phase of its plan,
  `plan_id` must match, an ID can't be taken twice, and a slug can't clash with another task's.
- **Some fields can't change on update:** `id`, a task's `plan_id`, and `created_at`. They may be
  left out, or sent with their stored value so that `get` output goes back unchanged. Any other
  value is an error.
- **Timestamps are gad's to set.** `create` ignores `created_at` and `updated_at`. On `update` and
  `delete`, `updated_at` turns on the stale-write check: if the stored value differs, meaning
  someone changed the task after it was read, the item fails and nothing is saved.
- **Single and bulk input give the same messages.** Both run the same Go checks, so one mistake
  reads the same either way. The JSON Schema
  (`go/schema/tasks-{create,update,delete}.v1.json`) is checked last, as a backstop in case the Go
  checks and the schema drift apart.

## Output

- **Commands about gad itself print text; `--json` prints JSON.** These are `gad version`, `gad update`, `gad uninstall`,
  `gad config show`/`init`/`logs`, `gad daemon start`/`stop`/`status` and `gad skills install`: people run them, not agents.
  Each builds a plain struct, and prints it only at the end with `presented` (`go/cli/present.go`): as
  text, or with `--json` as that struct's JSON (`config logs --json`: the log's own JSON Lines). A script
  that reads one passes `--json`. The commands about plans and their work print JSON only.
- **stdout carries only JSON documents** in every other command, except `plans render`, and `tasks get`
  and `notes get` with `--markdown`, which print markdown. They're indented two spaces, end with a newline, and
  leave HTML characters as they are. Each document matches a schema in `go/schema/`. Summaries,
  warnings and dry-run notes go to stderr, so `gad … | jq` and `gad … > out.json` always get pure
  JSON.
- **A whole plan is read as markdown.** `plans render` is how to read one: it costs about two thirds of the tokens
  of the JSON. So `plans get` refuses without `--json`, and says to use `plans render`; scripts and `jq` pass
  `--json`. Hints that say how to see a result name `plans render <slug>`.

  | Command                         | stdout                                    | stderr                                                   |
  |---------------------------------|-------------------------------------------|----------------------------------------------------------|
  | `tasks get <id>`                | `{"task": {…}}` (`task.v1.json`)          |                                                          |
  | `tasks get <id> <id>`, `tasks list`, any bulk command | `{"tasks": […]}` (`tasks.v1.json`) |                                     |
  | `plans get --json`, `create`, `update` | the plan document (`plan.v1.json`) | `create`/`update`: `saved <slug> (<id>): 2 phases, 4 tasks …` |
  | `plans search`                  | `{"matches": […], "total"}` (`search.v1.json`) | how many of the lines are shown, when that isn't all |
  | `plans replace`                 | `{"plan_id", "slug", "replaced", …}` (`plan-replace.v1.json`) | what changed |
  | `tasks` and `notes` `create`, `update`, with markdown | as with JSON; `notes` always prints a list: the notes that changed | what changed |
  | `plans list`                    | `{"plans": […]}` (`plans.v1.json`)        |                                                          |
  | `plans delete <id>…`            | one plan document per plan, one after another | `deleted <slug> (<id>): …` per plan                  |
  | `plans convert`                 | the plan document                         | warnings, with markdown line numbers                     |
  | `sync push`, `sync pull`        | `{"plan_id", "slug", "cache", …}` (`plan-files.v1.json`) | `push`: each conflict, and each deletion, one line |
  | `sync push --all`, `sync pull --all` | `{"plans": […]}` (`plan-files-all.v1.json`) | as above, and how many files failed |
  | `phases get <id>`, `create`, `update` | `{"phase": {…}}` (`phase.v1.json`)  | `update` with a new slug: the renumbering, as a warning  |
  | `phases list`, several IDs, any bulk phases command | `{"phases": […]}` (`phases.v1.json`); `delete --force` adds `"tasks"` |   |
  | `plans render`, `tasks get --markdown`, `notes get --markdown` | **markdown**, the one exception |                                                          |
  | `plans validate`                | `{"plans": [{"file", "slug", "ok", "warnings", "errors"}]}` (`plans-validate.v1.json`), even on exit 1 or 4 | `validated N plans: …`; on exit 4, each draft |
  | `log create`, and the old `notes get <id>`, `create`, `update` | `{"note": {…}}` (`note.v1.json`) |                                                          |
  | `notes list`, several IDs, any bulk notes command | `{"notes": […]}` (`notes.v1.json`) |                                       |
  | `changes list [<plan-id>]`      | `{"changes": […], "change_items": […]}` (`changes.v1.json`) |                        |
  | `changes undo <change-id>…`     | `{"change_id", "undone", "rows", "kept", "started"}` (`undo.v1.json`) | what was undone, what later work was kept, and the tasks started since |
  | `db backup [<suffix>]`          | `{"backup", "count", "limit", "deleted"}` (`backup.v1.json`) | from 60% of the limit, how many there are |
  | `db backup-ls`                  | `{"backups": […]}` (`backups.v1.json`)     |                                         |
  | `db backup-restore <name>`      | `{"restored", "plans", "saved"}` (`restore.v1.json`) | the backup of what was there before |
  | `workspaces get <workspace>`    | `{"workspace": {…}}` (`workspace.v1.json`) |                                         |
  | `workspaces list`, several IDs  | `{"workspaces": […]}` (`workspaces.v1.json`) |                                       |
  | `machines get <machine>`, `update` | `{"machine": {…}}` (`machine.v1.json`)  |                                         |
  | `machines list`, several IDs    | `{"machines": […]}` (`machines.v1.json`)  |                                         |
  | `tasks start <task>`            | `{"task", "notes", "artifacts", "steps"}` (`tasks-start.v1.json`) |                  |
  | `tasks finish <task>`           | `{"task", "log", "next"}` (`tasks-finish.v1.json`) | the command that starts the next task, or that none is ready |
  | `runs start <task or question>` | `{"run": {…}}` (`run.v1.json`)            |                                         |
  | `runs list [<plan-id>]`         | `{"runs": […]}` (`runs.v1.json`)          |                                         |
  | any write with `--dry-run`      | what a real run would print               | `dry run: nothing saved`                                 |

- **Order is stable.** Lists are in plan order (by phase, then task slug) or in the order the
  input gave. Fields come in a fixed order: `id` first, `created_at` and `updated_at` last.
- **Stored tasks carry timestamps; plan documents don't.** Task output ends with `created_at` and
  `updated_at`, in fixed-width microseconds, so that sending `updated_at` back can detect a
  write made within the same second. Plan documents are what `convert` makes from markdown, and
  they stay equal to it.
- **Lists leave out long text unless asked.** A field that can run to a kilobyte or more per item
  (a task's Task Breakdown fields: `design`, `relevant_files`, `unknowns`, `verification`) is
  printed by the commands about one item (`get`, `create`, `update`, `tasks next`'s pick) and left
  out of lists (`tasks list`, the tasks `tasks next` passed over) unless a flag asks for it
  (`tasks list --fields`). Agents list often to see status; they open one item to read its design.
- **Nothing on stdout when a command fails.** Output is built inside the transaction and written
  only after the commit. A failed command prints nothing to stdout, so a pipe never sees half a
  result. The one exception is `plans validate`, whose report is the result: it saves nothing,
  so it prints the report and exits 1 (or 4) when a plan fails.

## Errors and exit codes

| Exit | Meaning                                        | What the caller should do                                    |
|------|------------------------------------------------|--------------------------------------------------------------|
| 0    | Done                                           | Read stdout                                                  |
| 1    | Failed, nothing saved                          | Fix the input from the message, then retry                   |
| 2    | Usage error: unknown command, wrong arguments  | Run the `see:` command printed under the message             |
| 3    | Saved, but the output couldn't be written      | Don't retry. Run the command stderr suggests to see the result |
| 4    | The input needs a fix stderr describes          | Fix it as stderr says (for `plans convert`: append the drafted `## Blockers` and `## Links`, checked), then retry |
| 5    | `gad inbox wait` only: nothing came within its limit | Wait again; stdout has its JSON, which needn't be read |

Exit 4 is for input that is well formed but incomplete in a way gad can describe and partly
draft, so an agent can tell "fix the plan and retry" from a real failure. Nothing is printed on
stdout and nothing is saved, as for 1.

Exit 5 lets a session that `gad inbox wait` woke, when the wait ended in the background, tell from the
exit code alone that nothing came, which is all the notice of its end carries: it waits again without
spending a model call to read the output.

### Messages

- **One line on stderr, starting `gad: `.** A usage error adds a second line naming the help to
  read next, `  see: gad tasks get --help`, and never prints the whole help: agents make these
  mistakes often, and each one would cost the full help in tokens. A bad flag reads the same
  (`gad: tasks list: flag provided but not defined: -stat`), not the flag package's listing.
- **Errors about input name where the input came from, then the item:**
  `gad: <stdin>: tasks[1] (<id>): unknown status "done" (want todo, in_progress, …)`. The index
  and ID appear for single objects too, as `tasks[0]`, and the ID is `null` for an item that has
  none, such as a create. IDs given as arguments don't get an index: `gad: task not found: <id>`.
- **Say what was wanted, and what to do.** List the allowed values or fields, name the value
  that was given, and add the fix when there is one ("redirect it: < file.json", "convert it
  first: gad plans convert …", "use gad plans update <id>"). Never show Go internals such as type
  names.
- **The same mistake gets the same message** wherever it's made. When a check is added for one
  form of input, add it to the others too.

### All or nothing

- **Each command is one transaction.** Writes start with `BEGIN IMMEDIATE`, so they take the
  write lock before their first read, and two agents can't both read a task and then overwrite
  each other's changes. Reads use a read-only snapshot.
- **A bulk body is applied completely or not at all.** The first failing item rolls back the
  whole body, and the error names that item. Checks that span items, such as slug clashes, run
  after every item and blame the later item.
- **`--dry-run` runs the real checks and writes, then rolls back.** Its output is exactly what a
  real run would print, because it comes from the same code path.

### Output failures after a commit (exit 3)

Once the change is committed, gad can't undo it, so a failure to write stdout is reported, not
hidden:

```text
gad: saved, but couldn't write the output: write /dev/stdout: broken pipe
  to see the result: gad tasks get <id> <id>
```

- This happens with a full disk, or when a reader closes the pipe early, as `| head` does. gad
  ignores SIGPIPE, so a closed pipe becomes this error instead of killing the process silently.
- The hint says how to print the result again: `tasks get` with the IDs for up to five tasks,
  else `tasks list` for each plan. A delete's output can't be printed again, so its
  hint suggests `--dry-run` first or redirecting to a file.
- Before a commit, an output failure is an ordinary exit 1, and nothing is saved.

## Principles for commands

They apply to every command.

1. **Refuse only what is clearly illogical.** Block a write only when it's certain to be nonsense,
   such as setting 🚫 on a task with no open blocker, or starting a task while blockers it had are
   open. Don't try to list every bad case, and don't refuse gray areas. Every such refusal can be
   overridden with `--force`, because the data can be wrong (a task can be blocked by mistake).
   Integrity errors (a loop of blockers, a target that doesn't exist) aren't overridable.
   A disagreement between two copies isn't a refusal of this kind: `sync push` settles
   conflicts with `--resolve=file` or `--resolve=db`, never `--force`, which keeps its one meaning.
   A value the markdown can't hold changes only through a command that names it: a plan's
   `status` is set by `plans update <id> '{"status": …}'` and left alone by every save, so a
   push or a stale document can't reset a closed plan to active.
2. **Keep each command small.** A command does what it was asked. When it notices something out
   of date, it warns rather than fixing it (deleting a 🚫 task's last blocker leaves the task 🚫,
   with a warning).
3. **Reads don't reconcile.** `list` and `get` show what's stored. If they notice something stale
   at no extra cost (the rows are already loaded), they warn; they never run extra queries to look
   for it, and never write.
4. **Writes may fix what they find on the way.** A write command, and `tasks next`, brings 🚫
   statuses up to date in every plan, and says so on stderr: `gad: warning: basic:1.2: 🚫 → ⬜:
   its blockers have closed`.
5. **Report nonsensical state back.** When gad finds data that doesn't make sense, it says so in
   an error or a warning that names the rows, instead of passing over it.

Warnings go to stderr as `gad: warning: …`, after the commit, and never change the exit code.

One warning is about other sessions. When a session writes to a plan, gad says which of the tasks it has in progress
there someone else changed since its write before that, and in which fields: `gad: warning: basic:1.2, which you have in progress, was
changed by someone else since your last change to this plan: design. Read it again before you go on: gad tasks get basic:1.2`. It
comes once for each change, blocks nothing, and isn't for `GAD_SESSION=human`.

## Help

gad's help comes in levels, so an agent reads only as much as it needs: most runs need the
first level or none, and each level names the next.

| Level | Asked for with                                | Prints                                                          | Source                                   |
|-------|-----------------------------------------------|-----------------------------------------------------------------|------------------------------------------|
| 1     | `gad`, `gad --help`, `gad help`               | The nouns by group, each with a description and `[Verbs: …]`    | `helpGroups`, `nounDescriptions` in `help.go`; verbs from `commands` |
| 2     | `gad <noun>`, `gad <noun> --help`             | One line per verb: its arguments, main flags and a short note   | `help/nouns/<noun>.txt`                  |
| 3     | `gad <noun> <verb> --help`, `gad help <noun> <verb>` | Everything about one command: fields, values, flags, output, examples | `help/commands/<noun>-<verb>.txt` |
| topic | `gad help <topic>`                            | A rule every command shares (refs, json-input, bulk, session, concurrency, exit-codes) | `help/topics/<topic>.txt` |

- **Help goes to stderr**, since stdout carries only JSON. Asking for help exits 0. `gad` or
  `gad <noun>` with nothing after it prints that level and exits 2.
- **`--help` is answered before the session check**, so it works on a command that writes
  without a session. Only a whole `-h`/`--help` argument before `--` counts; one inside a JSON
  argument is data.
- **Keep each level small.** `help_test.go` fails when a noun, verb or topic has no help file,
  when a file belongs to nothing, and when a level grows past its budget: the top level 2,150 bytes, a
  noun file 1.2 KB, a command or topic file 2 KB, and lines past 100 characters.
- **A new noun** needs an entry in `helpGroups` and `nounDescriptions`. **A new shared rule**
  goes in a topic, which the command files point to with `see also:`, not into every command.
- Retired commands aren't listed; their error points at the replacement's help. A word people type for a command,
  such as `gad upgrade`, goes in `lookalikes` in `cli.go`: its error asks whether they meant that command.
- **The help is a reminder, not the manual.** A noun file lists the commands, then, after a blank line, a line or two
  on what most people need, and ends by naming the doc with the rest (`More: docs/cli.md, "Updates"`). Settings few
  people change, such as update channels, belong in the docs.
- The data model isn't in the help files: the top level points at `gad schema <name>`, which
  reads it from `go/schema/*.json`.

## Adding a command

1. Fit it into `gad <noun> <verb>`. Reuse a CRUD verb if one fits.
2. Name rows by ID or reference: add the command's positional table to `posTables` and any
   new reference field to `itemFields` in `resolve.go`, and parse flags with `env.parseFlags`.
   Read JSON with `readInput`, which takes inline JSON or stdin, never a path.
3. Reject unknown fields, and check ownership and links in Go before writing anything.
4. Do the work in `Store.Update` (or `Store.View` for a read), and support `--dry-run` if it
   writes.
5. Encode the output inside the transaction, then write it with `writeSaved`, with a hint for
   exit 3.
6. Print JSON that matches a schema in `go/schema/`, and make sure it can go back in as input.
7. Write its help: `go/cli/help/commands/<noun>-<verb>.txt` and a line in
   `help/nouns/<noun>.txt` (see Help). Add it to the table in `docs/cli.md`, with tests for each error
   message.
