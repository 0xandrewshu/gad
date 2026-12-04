-- The whole gad schema: plans, their phases, tasks and notes; history (changes); blockers and
-- links. Follows docs/guidelines/schema.md. Merged on 2026-12-01 from seven migrations (00001_init
-- to 00007_plan_status); databases made before the merge were reset.
--
-- IDs are UUIDv7 strings made by Go or JS, never by SQLite. Row order isn't stored: phases and
-- tasks sort by slug in natural order (1, 2, 2B, 10; 1.1, 1.2, 1.2B, 1.10), in Go; notes and
-- to-dos by `rank`.
--
-- Column order matches what the seven migrations left (columns they added with ALTER TABLE come
-- last), so a new database and a migrated one are the same.
--
-- History: each gad command that
-- writes records one `changes` row, and one `change_items` row per row it created, updated or
-- deleted, with that row as JSON. A plan as of any change can be rebuilt from them
-- (store.Tx.PlanAsOf). Triggers on plans, phases, tasks, notes, blockers and links copy every row
-- write into change_pending, cascades included. When a command's work succeeds, the store
-- (internal/store/history.go) turns the pending rows into one change with IDs made in Go, and
-- empties change_pending. A write from outside gad (the sqlite3 shell) is left pending, and the
-- next gad command records it first as its own change, command "outside gad".
--
-- A later migration that adds a column to one of those tables must recreate its three
-- *_history_* triggers with it, and one that rebuilds a table (DROP TABLE drops its triggers) must
-- recreate them; the baseline queries in queries/changes.sql list the columns too.
--
-- Exceptions to docs/guidelines/schema.md:
-- - changes, change_items, change_pending are logs, not entities: no slug or title (nothing names
--   a change but its ID), no updated_at (rows never change), and change_pending's key is an
--   integer sequence, since SQLite can't make a UUIDv7 and its rows never outlive a command.
--   Neither changes nor change_items references plans, so a plan's history outlives it.
-- - The `rank` columns (fractional indexes) order notes and to-dos.
-- - The BEFORE DELETE triggers on plans and tasks set updated_at in SQL: the row changed, and
--   updated_at is the stale-write token. SQLite's %f has milliseconds, so '000' pads it to the
--   guideline's fixed-width microseconds.

-- +goose Up

-- A plan: one markdown plan file, or one plan made in the web app.
--
-- status lives only here: the markdown has no line for it, so `gad sync push` leaves it alone
-- (UpdatePlan doesn't name the column) and only `gad plans update <id> '{"status": …}'` changes
-- it. When /plan-complete archives a plan, its file moves to a separate plans repo but the plan stays.
CREATE TABLE plans (
  id          TEXT PRIMARY KEY,      -- UUIDv7, lowercase hyphenated
  slug        TEXT NOT NULL UNIQUE,  -- filename without .md; UNIQUE: `gad read plan <slug>` finds one plan
  title       TEXT NOT NULL,         -- the H1
  objective   TEXT,                  -- paragraph(s) under the H1, as markdown; NULL if there are none
  created_at  TEXT,                  -- YYYY-MM-DD, from **Created**; NULL if the plan has no such line
  updated_at  TEXT NOT NULL,         -- when the plan, or any of its phases or tasks, last changed (RFC 3339, UTC)
  status      TEXT NOT NULL DEFAULT 'active'  -- active (being worked), completed (done and archived) or shelved (archived unfinished). No CHECK: see guideline. gad always writes it
);

-- A phase of a plan's Task List: one `|| **Phase <slug>: <title>** ||||` row in the markdown.
CREATE TABLE phases (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  slug        TEXT NOT NULL,         -- the phase label: "1", "2B"
  title       TEXT NOT NULL,         -- the phase name after the colon
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- One phase per label within a plan. Its index (plan_id first) also serves listing a plan's
  -- phases and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- A task (one row of a plan's Task List), or a Future to-do (kind todo), which sits under no phase.
--
-- The Task Breakdown fields (design .. verification):
-- a task's Task Breakdown entry, when it's one task with only the four labelled fields, is stored
-- in them instead of as one breakdown note's body. The note stays for the entry's heading. Other
-- entries (a phase, several tasks, extra labels) stay verbatim notes. Each is markdown, as written
-- after the label; NULL when the entry has no such label. Never "": validation refuses it.
CREATE TABLE tasks (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,   -- the plan it belongs to; goes with the plan
  phase_id    TEXT REFERENCES phases(id) ON DELETE CASCADE,           -- the phase it sits under; goes with the phase. NULL for a todo
  slug        TEXT NOT NULL,         -- the task number: "1.1", "3.1B"; for a todo, "todo-1", "todo-2"
  title       TEXT NOT NULL,         -- the Task cell, or the to-do's text, as markdown (one line)
  kind        TEXT NOT NULL DEFAULT 'task',  -- task (a Task List row), decision (a Task List row that is a question for the user: design holds the question, comments the answer) or todo (a Future to-dos item); no CHECK: see guideline
  status      TEXT NOT NULL,         -- todo, in_progress, completed, skipped, paused, blocked (no CHECK: see guideline)
  priority    TEXT NOT NULL,         -- high, medium, low (no CHECK: see guideline)
  comments    TEXT,                  -- the Brief comments cell, or a to-do's nested lines, as markdown; NULL when empty
  rank        TEXT,                  -- a todo's place in Future to-dos (fractional index, sorts as text); NULL for a task, which sorts by slug
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  design          TEXT,              -- the **Design** field: the approach, decisions and tradeoffs, as markdown; NULL when absent
  relevant_files  TEXT,              -- the **Relevant files** field: paths to touch or read, as markdown; NULL when absent
  unknowns        TEXT,              -- the **Unknowns / risks** field (also read from "Unknowns / blockers"), as markdown; NULL when absent
  verification    TEXT,              -- the **Verification** field: how to confirm the task is done, as markdown; NULL when absent
  -- One task (or todo) per slug within a plan. Its index (plan_id first) also serves listing a
  -- plan's tasks and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- Why: deleting a phase (`gad sync push` drops phases that left the document) cascades to tasks
-- by phase_id. SQLite has no index on a foreign key's child column unless one is made, so without
-- this every phase delete scans the tasks of every plan. The cost is one small index on a
-- write-light table; SQLite's foreign-key docs recommend it for this reason.
CREATE INDEX tasks_phase_id ON tasks (phase_id);

-- A block of a plan's text: a section heading, a Task Breakdown entry, a Work Log entry, a
-- paragraph of Project Background, and so on. Each section renders its notes in rank order.
CREATE TABLE notes (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  task_id     TEXT REFERENCES tasks(id) ON DELETE SET NULL,          -- the task it's about (a Breakdown entry, a Work Log entry); NULL if none. Kept when the task goes
  slug        TEXT NOT NULL,         -- derived by gad at every save from what the note is: "log_task_1.2", "background_1"
  title       TEXT NOT NULL,         -- the heading the note starts with, without its #s (H2 for a section, H3 otherwise); "" for a note with no heading
  kind        TEXT NOT NULL,         -- which section it renders in: section, header, workflow, task_list, background, breakdown, log, additional, todos (no CHECK: see guideline)
  body        TEXT NOT NULL,         -- the note's markdown, without its heading; "" when it has none
  rank        TEXT NOT NULL,         -- its place among the plan's notes of the same kind (fractional index, sorts as text)
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- One note per slug within a plan. Its index (plan_id first) also serves listing a plan's notes
  -- and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- Why: deleting a task sets notes.task_id to NULL, and SQLite finds those notes by scanning
-- notes.task_id. A plan can hold hundreds of notes, and a re-import can delete many tasks, so
-- without this each task delete scans every note of every plan. The cost is one small index.
CREATE INDEX notes_task_id ON notes (task_id);

-- One gad command that wrote something: who ran it, which command, when, and where.
--
-- Privacy: host and user name the machine and the person, and cwd is a path (with the home
-- directory written as ~, so it doesn't repeat the username). They show in `gad changes list`
-- output. gad.db is gitignored, so they stay on the machine unless someone copies the database.
-- Kept forever: there's no command to clear them (`gad changes prune` is a Future to-do).
--
-- agent .. session are nullable: changes recorded before they existed have none, and the store's
-- own changes ("baseline", "outside gad") have no session. The CLI requires a session for every
-- new change it writes; that rule lives in Go.
CREATE TABLE changes (
  id          TEXT PRIMARY KEY,      -- UUIDv7; sorts in the order changes were made
  actor       TEXT NOT NULL,         -- who ran it: --actor, else $GAD_ACTOR, else "unknown". A label, not proof of identity
  command     TEXT NOT NULL,         -- the command: "tasks update", "plans apply"; "baseline" for rows that predate history
  created_at  TEXT NOT NULL,         -- when the command's transaction wrote (RFC 3339, UTC)
  agent       TEXT,                  -- the coding agent that ran gad: $AI_AGENT ("claude-code"); NULL when unset or recorded before provenance
  host        TEXT,                  -- the machine's hostname (os.Hostname); NULL when recorded before provenance
  user        TEXT,                  -- the OS user: $USER; NULL when unset or recorded before provenance
  cwd         TEXT,                  -- the working directory (os.Getwd), home directory written as ~ ("~/code/gad"); NULL when recorded before provenance
  session     TEXT                   -- the session: --session, else $GAD_SESSION, else $CLAUDE_CODE_SESSION_ID; "human" by convention for a person. NULL for the store's own changes and those recorded before provenance
);

-- Why: `gad changes list --session <id>` finds one session's changes, across plans. Without this
-- it scans every change. changes only grows and gets one insert per command, so the extra write
-- is small.
CREATE INDEX changes_session ON changes (session);

-- One row a change created, updated or deleted, as it was afterward (before, for a delete). A
-- change has at most one item per row: several writes to one row in a command become one item.
CREATE TABLE change_items (
  id          TEXT PRIMARY KEY,      -- UUIDv7; sorts in write order within a change
  change_id   TEXT NOT NULL REFERENCES changes(id),  -- the command that made it. Changes are never deleted, so no cascade
  plan_id     TEXT NOT NULL,         -- the plan the row belongs to (the row's own id, for a plans row). Not a foreign key: history outlives the plan
  entity      TEXT NOT NULL,         -- which table: plans, phases, tasks, notes, blockers, links (no CHECK: see guideline)
  row_id      TEXT NOT NULL,         -- the row's id
  op          TEXT NOT NULL,         -- create, update or delete (no CHECK: see guideline)
  row         TEXT NOT NULL,         -- every column of the row, as a JSON object keyed by column name
  created_at  TEXT NOT NULL          -- the change's created_at (RFC 3339, UTC)
);

-- Why: `gad changes list <plan-id>` and rebuilding a plan as of a change (PlanAsOf) both read a
-- plan's items in change order. Without it each scans every plan's history. change_id needs no
-- index of its own: changes are never deleted, so nothing cascades through it.
CREATE INDEX change_items_plan_change ON change_items (plan_id, change_id);

-- Row writes not yet recorded as a change: filled by the *_history_* triggers, emptied by the
-- store at the end of each command's transaction. Empty between gad commands, unless something
-- outside gad wrote.
CREATE TABLE change_pending (
  seq         INTEGER PRIMARY KEY,   -- write order; not a UUID (see the header)
  entity      TEXT NOT NULL,         -- which table: plans, phases, tasks, notes, blockers, links
  plan_id     TEXT NOT NULL,         -- the plan the row belongs to
  row_id      TEXT NOT NULL,         -- the row's id
  op          TEXT NOT NULL,         -- create, update or delete
  row         TEXT NOT NULL          -- every column of the row, as a JSON object (before the write, for a delete)
);

-- Blockers and links.
--
-- blockers: what stops a task from starting. A task is blocked while it has an open blocker (the
-- open_blockers view); gad keeps tasks.status at 'blocked' in step with it.
-- links: records that never block: a plan's origin, related plans and references, and where a
-- task's work went. A link whose target isn't stored is an orphan, with the target as text.
--
-- Deleting a task or plan that something in another plan points at: the BEFORE DELETE triggers
-- below turn task blockers into open external ones, and links into orphans, so nothing is lost
-- and the delete isn't refused by the foreign keys on blocking_task_id, to_task_id and
-- to_plan_id.

-- Something that stops a task from starting.
CREATE TABLE blockers (
  id                TEXT PRIMARY KEY,  -- UUIDv7
  plan_id           TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the blocked task's plan; goes with the plan
  task_id           TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,  -- the blocked task; goes with it
  blocking_task_id  TEXT REFERENCES tasks(id),  -- kind task: the task it waits on, in any plan. NULL otherwise. Deleting that task makes this blocker external (trigger below)
  slug              TEXT NOT NULL,     -- derived by gad at every save from what it waits on: "task_1.2_1.1", "user_1.4_1"
  title             TEXT NOT NULL,     -- what it waits for, as markdown (one line): "User picks the D3 option"; "" for a task blocker
  kind              TEXT NOT NULL,     -- task, user, date, external (no CHECK: see guideline)
  not_before        TEXT,              -- kind date: YYYY-MM-DD, the day it opens by itself. NULL otherwise
  outcome           TEXT,              -- how it was cleared ("picked A"), as markdown; NULL while open or when cleared without one
  cleared_at        TEXT,              -- when someone cleared it (RFC 3339, UTC); NULL while not cleared by hand
  created_at        TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at        TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- One blocker per slug within a plan. Its index (plan_id first) also serves listing a plan's
  -- blockers and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- Why: every task row shown asks whether it's blocked (open_blockers by task_id), and deleting a
-- task cascades to its blockers. Without it, both scan every blocker.
CREATE INDEX blockers_task_id ON blockers (task_id);

-- Why: the delete triggers find the blockers that wait on a task, and the foreign key check on
-- deleting a task looks up blocking_task_id. Without it, every task delete scans every blocker.
CREATE INDEX blockers_blocking_task_id ON blockers (blocking_task_id);

-- A record that never blocks: where a plan came from, what it relates to, where a task's work went.
CREATE TABLE links (
  id            TEXT PRIMARY KEY,    -- UUIDv7
  plan_id       TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan on the "from" side; goes with the plan
  from_task_id  TEXT REFERENCES tasks(id) ON DELETE CASCADE,           -- the task on the "from" side; NULL for a plan-level link. Goes with the task
  to_plan_id    TEXT REFERENCES plans(id),  -- the target plan when stored (a task target's plan too); NULL for an orphan
  to_task_id    TEXT REFERENCES tasks(id),  -- the target task when stored; NULL for a plan target or an orphan
  slug          TEXT NOT NULL,       -- derived by gad at every save from its ends: "related_plan_plan-b", "replaced_by_1.2_plan-b:3.1"
  title         TEXT NOT NULL,       -- the wording written with it, as markdown (one line): "spun off 2026-11-22", "moved"; "" if none
  kind          TEXT NOT NULL,       -- origin, related, replaced_by (no CHECK: see guideline)
  orphan        INTEGER NOT NULL DEFAULT 0,  -- 1 when the target isn't a stored row: to_ref holds it and to_plan_id, to_task_id are NULL; else 0
  to_ref        TEXT,                -- an orphan's target as text: "old-plans/…md Task 3.2", "PR #12"; NULL when stored
  created_at    TEXT NOT NULL,       -- when the row was inserted (RFC 3339, UTC)
  updated_at    TEXT NOT NULL,       -- when the row's contents last changed (RFC 3339, UTC)
  -- One link per slug within a plan. Its index (plan_id first) also serves listing a plan's links
  -- and the cascade from plans.
  UNIQUE (plan_id, slug),
  -- Integrity, not an enum: an orphan has only text, a stored link only IDs (at least the plan).
  CHECK (CASE WHEN orphan = 1 THEN to_ref IS NOT NULL AND to_plan_id IS NULL AND to_task_id IS NULL
              ELSE to_ref IS NULL AND to_plan_id IS NOT NULL END)
);

-- Why: deleting a task cascades to the links it starts, and a task's links are listed with it.
-- Without it, both scan every link.
CREATE INDEX links_from_task_id ON links (from_task_id);

-- Why: the delete triggers find the links into a task, and the foreign key check on deleting a
-- task looks up to_task_id. Without it, every task delete scans every link.
CREATE INDEX links_to_task_id ON links (to_task_id);

-- Why: the same for plans, and listing a plan's related links from the other end reads
-- to_plan_id. Without it, every plan delete and that listing scan every link.
CREATE INDEX links_to_plan_id ON links (to_plan_id);

-- The blockers that are open now, by the rule for each kind: a task blocker until its task is
-- completed or skipped; a date blocker until its day (local time); user and external until
-- cleared. Any blocker cleared by hand is closed. Everything that asks "is this task blocked?"
-- reads this view, so the rule lives in one place.
CREATE VIEW open_blockers AS
SELECT b.*
FROM blockers b
LEFT JOIN tasks t ON t.id = b.blocking_task_id
WHERE b.cleared_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'))
  AND (b.kind <> 'date' OR b.not_before IS NULL OR b.not_before > date('now', 'localtime'));

-- Before a plan goes: blockers and links in OTHER plans that point into it become external
-- blockers and orphans, named while the plan's slug can still be read ("plan-b:1.1", the form
-- plan.TaskRef writes). (Its own blockers and
-- links go with it by cascade. The tasks trigger below can't do this part: during the cascade
-- the plan row is already gone, so the slug would read as NULL.)
-- +goose StatementBegin
CREATE TRIGGER plans_before_delete BEFORE DELETE ON plans BEGIN
  UPDATE blockers SET
    kind = 'external',
    title = OLD.slug || ':' || (SELECT slug FROM tasks WHERE id = blockers.blocking_task_id) || ' (deleted)',
    blocking_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE plan_id <> OLD.id
    AND blocking_task_id IN (SELECT id FROM tasks WHERE plan_id = OLD.id);
  UPDATE links SET
    orphan = 1,
    to_ref = OLD.slug || coalesce(':' || (SELECT slug FROM tasks WHERE id = links.to_task_id), ''),
    to_plan_id = NULL,
    to_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE plan_id <> OLD.id
    AND to_plan_id = OLD.id;
END;
-- +goose StatementEnd

-- Before a task goes on its own (its plan stays): blockers waiting on it become external, and
-- links to it become orphans. Skipped during a plan's cascade (the plan row is gone by then), as
-- plans_before_delete has handled the other plans and the rest goes with the plan.
-- +goose StatementBegin
CREATE TRIGGER tasks_before_delete BEFORE DELETE ON tasks
WHEN EXISTS (SELECT 1 FROM plans WHERE id = OLD.plan_id)
BEGIN
  UPDATE blockers SET
    kind = 'external',
    title = (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug || ' (deleted)',
    blocking_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE blocking_task_id = OLD.id;
  UPDATE links SET
    orphan = 1,
    to_ref = (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug,
    to_plan_id = NULL,
    to_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE to_task_id = OLD.id;
END;
-- +goose StatementEnd

-- History: copy each row write into change_pending. An update that changes only updated_at (a
-- plan's, when one of its tasks changes) isn't copied.

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER phases_history_insert AFTER INSERT ON phases BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('phases', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER phases_history_update AFTER UPDATE ON phases
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('phases', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER phases_history_delete AFTER DELETE ON phases BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('phases', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'slug', OLD.slug, 'title', OLD.title, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tasks_history_insert AFTER INSERT ON tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'phase_id', NEW.phase_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'status', NEW.status, 'priority', NEW.priority, 'comments', NEW.comments, 'design', NEW.design, 'relevant_files', NEW.relevant_files, 'unknowns', NEW.unknowns, 'verification', NEW.verification, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tasks_history_update AFTER UPDATE ON tasks
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.phase_id IS NEW.phase_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.status IS NEW.status AND OLD.priority IS NEW.priority AND OLD.comments IS NEW.comments AND OLD.design IS NEW.design AND OLD.relevant_files IS NEW.relevant_files AND OLD.unknowns IS NEW.unknowns AND OLD.verification IS NEW.verification AND OLD.rank IS NEW.rank AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'phase_id', NEW.phase_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'status', NEW.status, 'priority', NEW.priority, 'comments', NEW.comments, 'design', NEW.design, 'relevant_files', NEW.relevant_files, 'unknowns', NEW.unknowns, 'verification', NEW.verification, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tasks_history_delete AFTER DELETE ON tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'phase_id', OLD.phase_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'status', OLD.status, 'priority', OLD.priority, 'comments', OLD.comments, 'design', OLD.design, 'relevant_files', OLD.relevant_files, 'unknowns', OLD.unknowns, 'verification', OLD.verification, 'rank', OLD.rank, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER notes_history_insert AFTER INSERT ON notes BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER notes_history_update AFTER UPDATE ON notes
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.body IS NEW.body AND OLD.rank IS NEW.rank AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER notes_history_delete AFTER DELETE ON notes BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'body', OLD.body, 'rank', OLD.rank, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_insert AFTER INSERT ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'cleared_at', NEW.cleared_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_update AFTER UPDATE ON blockers
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocking_task_id IS NEW.blocking_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.not_before IS NEW.not_before AND OLD.outcome IS NEW.outcome AND OLD.cleared_at IS NEW.cleared_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'cleared_at', NEW.cleared_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_delete AFTER DELETE ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocking_task_id', OLD.blocking_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'not_before', OLD.not_before, 'outcome', OLD.outcome, 'cleared_at', OLD.cleared_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER links_history_insert AFTER INSERT ON links BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('links', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'from_task_id', NEW.from_task_id, 'to_plan_id', NEW.to_plan_id, 'to_task_id', NEW.to_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'orphan', NEW.orphan, 'to_ref', NEW.to_ref, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER links_history_update AFTER UPDATE ON links
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.from_task_id IS NEW.from_task_id AND OLD.to_plan_id IS NEW.to_plan_id AND OLD.to_task_id IS NEW.to_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.orphan IS NEW.orphan AND OLD.to_ref IS NEW.to_ref AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('links', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'from_task_id', NEW.from_task_id, 'to_plan_id', NEW.to_plan_id, 'to_task_id', NEW.to_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'orphan', NEW.orphan, 'to_ref', NEW.to_ref, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER links_history_delete AFTER DELETE ON links BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('links', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'from_task_id', OLD.from_task_id, 'to_plan_id', OLD.to_plan_id, 'to_task_id', OLD.to_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'orphan', OLD.orphan, 'to_ref', OLD.to_ref, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose Down

-- Undoes the whole schema: every table and every plan in it. Dropping a table drops its indexes
-- and triggers.
DROP VIEW open_blockers;
DROP TABLE links;
DROP TABLE blockers;
DROP TABLE change_pending;
DROP TABLE change_items;
DROP TABLE changes;
DROP TABLE notes;
DROP TABLE tasks;
DROP TABLE phases;
DROP TABLE plans;
