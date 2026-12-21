# Schema standards

Rules for every table in the SQLite database and every object in the JSON documents that the CLI
and the web app share. The two use the same field names, so a value reads the same in JSON, in the
`sqlite3` shell and in logs.

Example: `go/internal/store/migrations/00001_initial_public_release.sql` and `go/schema/plan.v1.json`.

## Standard columns

Every table has these. Put `id` first, foreign keys next, then `slug` and `title`:

| Column       | Type                    | Meaning                                                                 |
|--------------|-------------------------|-------------------------------------------------------------------------|
| `id`         | `TEXT PRIMARY KEY`      | UUIDv7, lowercase and hyphenated. Made by Go or JS, never by SQLite      |
| `slug`       | `TEXT NOT NULL`         | The human-readable key: a plan's filename, a phase label (`2B`), a task number (`1.1`) |
| `title`      | `TEXT NOT NULL`         | The display name                                                         |

And these two, last:

| Column       | Type            | Meaning                                                  |
|--------------|-----------------|----------------------------------------------------------|
| `created_at` | `TEXT NOT NULL` | When the row was inserted, RFC 3339 in UTC               |
| `updated_at` | `TEXT NOT NULL` | When the row's contents last changed, RFC 3339 in UTC    |

### `id`

- UUIDv7 (RFC 9562) sorts by creation time, and both Go (`github.com/google/uuid`) and JS (`uuid`)
  can make one. So any client can create rows without asking a server for an ID, and databases can
  be merged without IDs colliding.
- Stored as `TEXT`, not a 16-byte `BLOB`, so every tool shows the same value.
- Foreign keys are named `<table>_id` (`plan_id`, `phase_id`) and point at `id`.

### `slug` and `title`

- Use these two names for every entity's key and name. Don't add `name`, `label`, `number` or
  `key` columns that mean the same thing.
- A slug is unique within its parent: `UNIQUE (plan_id, slug)`. A top-level table makes it unique
  outright.

### `created_at` and `updated_at`

- Set by the code that saves the row, not by SQLite defaults, so Go and JS behave the same way.
- `updated_at` moves only when a field actually changes, so re-saving unchanged data leaves it
  alone.
- When the value comes from the source document instead of the clock (a plan's `**Created**`
  date), keep the same column name and document the format in a column comment. It may be
  nullable when the source can omit it (`plans.created_at`).
  When the row's own insert time is wanted too, keep it in `inserted_at` (RFC 3339, UTC), as `plans` does, since its
  `created_at` is the plan's day.

### Log tables

`changes`, `change_items` and `change_pending` are history, not entities, and
keep only the columns that fit: no `slug` or `title` (nothing names a change but its ID), and no
`updated_at` (their rows never change). `change_pending` is a scratch table filled by triggers
and emptied by the store at the end of each command, so its key is an integer sequence: SQLite
can't make a UUIDv7. A migration that adds a column to a table with history, or
rebuilds one, must also recreate that table's `*_history_*` triggers and the matching `StageAll*` and `Restore*`
queries in `queries/changes.sql`. `TestHistoryHasEveryColumn` fails and names what's missing. A new table without
history goes in its `noHistory` list, with the reason.

An undo is a change too, and each change it undid names it in `undone_by`, the one column of a change that's set
later. Undo writes rows back with the `Restore*` queries in `queries/changes.sql`, which also name every column.

A change points at its workspace (`workspaces`), where it was made. A workspace has no `title`, since its
`slug` is made from what it is: the host, directory and branch. Rows are never deleted, because the history points at them, and
workspaces have no history of their own.

`runs` is the log of what agents start on. It isn't history of a plan, so it has none of its own, and adding a row doesn't
move the `updated_at` of what it's about. It names that by table and ID, as `change_items` does, so a new kind of
thing needs no new column. Whether a start still matters is never stored: the view `unfinished_runs` works it out, and a new
kind of thing is added there.

`run_stages` has a row for each stage (queued, drafting, checking, rewriting) of a run that gad itself started, and names what
it's about as `runs` does. The one that's live (`ended_at` is NULL) also says that a server has the work, so others leave it
alone. Only one can be live for each thing and kind. A question's work is kept by its start in `runs` instead, as sessions
in a terminal start on questions too: there a new run ends the stage that another left live. The check of a question that an agent
filed (kind `filed`) has no start in `runs`, since nobody works on the question itself: there the live stage is the claim.
A stage isn't in `DataVersion`, or each one would make every open page load all it shows again: a page that has work going on
asks for the stages itself (`go/api/work.go`).

`copied_work` names, by table and ID, what waited for the shared database's agents when this database was copied from it
(`store.CopyFile`), so that the agents here leave it alone. It keeps the row's `updated_at` instead of a state, so a later change
of that row needs no write here: a mark counts only while the two are equal.

### Tables that tie two others together

`artifact_tasks` ties an artifact to each task it matters to. Nothing names one of its rows but its two
ends, so it has no `slug` or `title`. It keeps `plan_id`, which history needs on every row.

### Comments

`comments` has no `slug` or `title` either: nothing names a comment but its ID, and `created_at` puts them
in order. Comments aren't in a plan document, and are saved one by one. A comment has a column for each kind of
thing it can be on (`task_id`, `blocker_id`), so that SQLite deletes it with that thing, and a `CHECK` that
exactly one is set. A new kind of thing needs a migration that rebuilds the table.

## JSON documents are flat

A JSON document lists each kind of object at the top level, side by side, and doesn't nest
children inside parents:

```json
{ "plan": {…}, "phases": […], "tasks": […] }
```

Each object has the same fields as its row, foreign keys included (a task has `plan_id` and
`phase_id`), so the lists map one-to-one onto tables and join the same way. The validator checks
that every foreign key points at an object in the document.

One exception: row timestamps. A plan document is what `gad plans convert` makes from markdown,
which has no insert or change times, so its phases and tasks carry no `created_at` or
`updated_at`, and a stored plan reads back equal to the markdown it came from. Output about stored
rows that agents edit and send back does carry them: a stored task
(`plan.v1.json#/$defs/storedTask`, in `task.v1.json` and `tasks.v1.json`) ends with `created_at`
and `updated_at`, and `updated_at` is the token for the stale-write check. Both definitions
`$ref` the shared `taskFields`, closed with `unevaluatedProperties: false`.

A second exception: optional long text is left out when it's empty. A task's Task Breakdown fields
(`design`, `relevant_files`, `unknowns`, `verification`) are nullable columns that most tasks
leave NULL, so the JSON leaves out a NULL one instead of writing `null`. Readers treat a missing
field as null; input takes either. A plan document without them stays byte for byte what it was
before they existed.

Timestamps that gad sets are RFC 3339 in UTC with fixed-width microseconds
(`2026-11-28T12:00:00.123456Z`), so two writes in one second differ and values sort as text.

A third exception: rows that only tie two others together are a list on one of them. A plan document
has no `artifact_tasks`; each artifact has `task_ids`, in plan order.

Write fields in the same order as the table's columns: `id`, foreign keys, `slug`, `title`, the
rest. Store-only columns (`rank`) stay out of documents.

A `kind` column tells apart rows of one table that render differently: `tasks.kind` is `task` (a
Task List row) or `todo` (a Future to-do, with `phase_id` NULL); `notes.kind` names the section a
note renders in. Like any enum, it has no CHECK; the column comment lists the values. The slugs of
notes, blockers and links (`log_task_1.2`, `task_1.2_1.1`, `related_plan_plan-b`) say what the
row is, not where it sits: gad derives them at every save, so a renumbered task or a retargeted
blocker renames them, and a slug given in input is ignored. The row's ID is its identity.

## No `position` columns

Don't store order. Sort by `slug` in natural order, comparing digit runs as numbers: `1 < 2 < 2B <
10` and `1.1 < 1.2 < 1.2B < 1.10`. SQL's text sort gets this wrong (`10` before `2`), so sort in
code after reading.

Add a `position` column only when there's no slug to sort by and the order really matters, and say
why in the migration.

**The exception: `rank`.** Notes and to-dos (`notes.rank`, `tasks.rank` for `kind` todo) have no
slug that means an order: a Work Log entry or a Background paragraph sits where someone put it.
They store a `rank`, a fractional index (`go/internal/rank`): a base-62 string that sorts as plain
text, so inserting between two items writes one row and renumbers nothing (unlike an integer
`position`, which would move every later row's `updated_at`). Nobody writes ranks: JSON
documents carry no rank, array order is the order, and the store works ranks out on save,
keeping every stored rank it can (`rank.Assign`). Moving an item changes its rank but not its
`updated_at`, since its contents didn't change.

## No enum constraints in SQL

Don't put `CHECK (x IN (...))` on columns such as `status` or `priority`. We prefer flexibility: a
new value then needs no migration, and the web app can try one out before the CLI knows it.

- List the expected values in a column comment.
- Validate them where the data comes in: the JSON Schema and the Go validation.
- Keep the constraints that protect integrity: `NOT NULL`, `UNIQUE`, `PRIMARY KEY` and
  `REFERENCES … ON DELETE CASCADE`.

## References across plans: blockers and links

Most rows belong to one plan and point only inside it. `blockers` and `links`
are the two tables whose rows may point into **another** plan, so they follow three extra rules.

- **Rules that depend on time or on other rows live in a view.** A blocker is open by a rule per
  kind: a `task` blocker until its task is completed or skipped, a `date` blocker until its day,
  `user_question`, `user_action` and `external` until resolved, and any blocker resolved by hand is closed. That rule is the
  `open_blockers` view, and everything that asks "is this task blocked?" reads it. Don't copy the
  rule into Go or into another query.
- **A status that ends at a time is worked out when it's read.** A question being checked is `not_ready` until
  `blockers.checking_until`, and no write happens at that moment. The stored `status` can be behind, so read it through
  `Tx.BlockerStamps` or `open_blockers`, which both compare the time, and never from `blockers` itself.
- **A target that isn't stored is an orphan, not an error.** A link to something gad doesn't store
  (`PR #12`, a plan in another repo) has `orphan = 1`, its target as text in `to_ref`, and no
  target IDs. A `CHECK` keeps the two shapes apart: an orphan has `to_ref` and no IDs, a stored
  link has `to_plan_id` and no `to_ref`. This one CHECK is integrity, not an enum. When a plan
  whose slug the text names is saved, gad links the orphan.
- **Deleting a target never fails and never loses the reference.** `BEFORE DELETE` triggers on
  `plans` and `tasks` turn blockers that wait on the deleted task into open `external` blockers
  titled with its name (`plan-b:1.1 (deleted)`), and links into orphans with the name in
  `to_ref`, before the foreign keys would refuse the delete. These triggers set `updated_at` in
  SQL, an exception to "code sets timestamps": the row changed, and `updated_at` is its
  stale-write token.

In JSON, a reference into another plan also carries a **read-only display ref**
(`blocking_task_ref`, a stored link's `to_ref`): `"<plan-slug>:<task-slug>"`, filled when a
plan is loaded so it can be rendered without the database, and ignored on save. A document
converted from markdown may give a blocker's task only as that ref; the store then looks it up by
the two slugs.

## Comment everything in a migration

Every table, column and index in a migration gets a SQL comment (`--`) where it's defined:

- **Table:** a comment line above `CREATE TABLE` saying what one row is.
- **Column:** a trailing comment saying what the value means, its format (UUIDv7, RFC 3339,
  `YYYY-MM-DD`) and, for columns without an enum constraint, the expected values. Standard columns
  get one too; keep it short (`-- UUIDv7`).
- **Index:** a comment above `CREATE INDEX` justifying it: which query or cascade it speeds up, and
  why that matters more than what the index costs (slower writes, more disk, one more thing to keep
  in step). An index without a reason to exist is left out. Indexes SQLite makes for you
  (`PRIMARY KEY`, `UNIQUE`) don't need a separate justification, but the `UNIQUE` still gets a
  comment saying what it guarantees.

```sql
-- A task in a plan's Task List. One row per task row in the markdown.
CREATE TABLE tasks (
  id        TEXT PRIMARY KEY,  -- UUIDv7
  phase_id  TEXT NOT NULL REFERENCES phases(id) ON DELETE CASCADE,  -- the phase it sits under
  ...
);

-- Deleting a phase cascades to its tasks, and SQLite finds them by scanning tasks.phase_id.
-- Without this index every phase delete is a full scan of tasks.
CREATE INDEX tasks_phase_id ON tasks (phase_id);
```

SQLite doesn't keep comments from `ALTER TABLE … ADD COLUMN`: the new column shows in `.schema`
without one, spliced onto the last column's line, under that line's comment. The comment in the
migration file is the one that counts. Rebuilding a table just to keep `.schema` tidy isn't worth
recreating every trigger and foreign key that names it.

## Migrations

- One goose migration per change, numbered, in `go/internal/store/migrations/`. Never edit a
  migration that has been merged or applied anywhere shared; add a new one.
- One exception, at the maintainer's request: before the first public release, the 24 migrations were replaced by
  `00001_initial_public_release.sql`. A database made before that (version 23 or 24) is renumbered by hand: stop every
  gad that uses it, back it up and check the copy (`PRAGMA integrity_check`), and then in one transaction add
  `run_stages.claude_session` (TEXT) if it's at 23, and delete the `goose_db_version` rows with `version_id > 1`.
  On 2026-12-17, also before that release, `00002_invite_for_machine.sql` was folded into it the same way: a database
  without `machine_invites.for_machine_id` gets it, as `ALTER TABLE machine_invites ADD COLUMN for_machine_id TEXT
  REFERENCES machines(id)`, in that transaction.
- The same exception, for one migration a release: on 2026-12-21, before v0.23.0, the three migrations that only
  prereleases had shipped (`00002_listeners.sql`, `00003_copied_work.sql` and
  `00004_additional_notes_to_artifacts.sql`, which moves each plan's Additional Notes into a note artifact) were folded,
  unchanged and in that order, into `00002_release_v0_23_0.sql`. `go/internal/store/fold_test.go` checks that it gives
  the same schema and rows as the three, and that the renumbering below gives them too. A database that ran them is at
  version 3 or 4, and v0.23.0 refuses it as newer until it's renumbered by hand. For the shared database (a checkout's
  own, `.config/gad/gad.db`, the same way):
  1. Stop every gad that uses it: `gad daemon stop`, and any `gad serve` or `gad inbox wait` in a terminal.
  2. Back it up, check the copy (it prints `ok`) and read the version:

     ```sh
     sqlite3 ~/.config/gad/gad.db ".backup '$HOME/.config/gad/gad.db.bak-renumber'"
     sqlite3 ~/.config/gad/gad.db.bak-renumber 'PRAGMA integrity_check'
     sqlite3 ~/.config/gad/gad.db 'SELECT max(version_id) FROM goose_db_version'
     ```

  3. At version 4, it has all three: delete goose's rows past 2.

     ```sh
     sqlite3 -bail ~/.config/gad/gad.db 'BEGIN; DELETE FROM goose_db_version WHERE version_id > 2; COMMIT;'
     ```

  4. At version 3, it lacks 00004's move of the Additional Notes. In one transaction, run that step of the folded
     file (from its line `-- ---- Additional Notes into note artifacts` to `-- +goose Down`) and delete goose's rows
     past 2. In a checkout of v0.23.0 (the `case` stops it, changing nothing, if `sed` didn't find the step):

     ```sh
     step=$(sed -n '/^-- ---- Additional Notes into note artifacts$/,/^-- +goose Down$/p' \
       go/internal/store/migrations/00002_release_v0_23_0.sql)
     case $step in *'INSERT INTO artifacts'*) ;; *) echo 'no Additional Notes step found'; false ;; esac &&
       printf 'BEGIN;\n%s\nDELETE FROM goose_db_version WHERE version_id > 2; COMMIT;\n' "$step" |
       sqlite3 -bail ~/.config/gad/gad.db
     ```

  5. At version 2, check that it has `copied_work` (this prints 1). No prerelease shipped `00002_listeners.sql`
     alone, but one whose `00003` failed stopped there, and v0.23.0 would take it for the folded migration. If it
     prints 0, take out what `00002_listeners.sql` added, so that `gad db migrate` runs the folded one whole (the
     listeners it drops come back with the next `gad inbox wait`):

     ```sh
     sqlite3 ~/.config/gad/gad.db "SELECT count(*) FROM sqlite_master WHERE name = 'copied_work'"
     sqlite3 -bail ~/.config/gad/gad.db 'BEGIN; DROP INDEX listeners_repo_seen; DROP TABLE listeners;
       DELETE FROM goose_db_version WHERE version_id > 1; COMMIT;'
     ```

  6. `gad db migrate`, run by v0.23.0, then says it's up to date at version 2 (or, after step 5, migrates it there).
     Then start what step 1 stopped.

  Backups need the same care before `gad db backup-restore`, which opens a copy of the backup and migrates it: one at
  version 3 or 4 (a daily one, say) is refused as newer, and one at version 2 without `copied_work` would be restored
  without it. Renumber a copy of such a backup the same way first. One from before `gad db migrate` (version 1)
  needs nothing.
- Every `-- +goose Up` has a matching `-- +goose Down`.
