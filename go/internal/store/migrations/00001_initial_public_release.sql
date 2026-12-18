-- +goose Up

-- The whole gad schema. Follows docs/guidelines/schema.md.
--
-- IDs are UUIDv7 strings made by Go or JS, never by SQLite. Row order isn't stored: phases and tasks sort by slug
-- in natural order (1, 2, 2B, 10; 1.1, 1.2, 1.2B, 1.10), in Go; notes and to-dos by `rank` (a fractional index).
--
-- History: each gad command that writes records one `changes` row, and one `change_items` row per row it created,
-- updated or deleted, with that row as JSON. A plan as of any change can be rebuilt from them (store.Tx.PlanAsOf).
-- *_history_* triggers on the tables of a plan copy every row write into change_pending, cascades included. When a
-- command's work succeeds, the store (internal/store/history.go) turns the pending rows into one change with IDs made
-- in Go, and empties change_pending. A write from outside gad (the sqlite3 shell) is left pending, and the next gad
-- command records it first as its own change, command "outside gad".
--
-- A later migration that adds a column to one of those tables must recreate its three *_history_* triggers with it,
-- and one that rebuilds a table (DROP TABLE drops its triggers) must recreate them; the queries in
-- queries/changes.sql list the columns too.
--
-- Requests and machines have no history. Requests outlive the plans they were about, so nothing of theirs goes with a
-- plan: a request's comments say what happened, and changes.request_id says what gad changed for it. Machines are
-- never deleted (a revoked one keeps its rows, since the history points at them), and rows name a machine by its ID,
-- so a rename shows everywhere.
--
-- Deleting a task or plan that something in another plan points at: the BEFORE DELETE triggers turn task blockers
-- into external ones, and links into orphans, so nothing is lost and the foreign keys don't refuse the delete. They
-- set updated_at in SQL: the row changed, and updated_at is the stale-write token. SQLite's %f has milliseconds, so
-- '000' pads it to the guideline's fixed-width microseconds.
--
-- Exceptions to docs/guidelines/schema.md:
-- - changes, change_items and change_pending are logs, not entities: no slug or title (nothing names a change but
--   its ID), no updated_at (rows never change), and change_pending's key is an integer sequence, since SQLite can't
--   make a UUIDv7 and its rows never outlive a command. Neither changes nor change_items references plans, so a
--   plan's history outlives it.
-- - blocker_waits, artifact_tasks, request_plans and request_tasks have no slug or title: each only ties two things.
-- - comments have no slug or title: nothing names a comment but its ID, and created_at puts them in order.
-- - workspaces have no title: the slug is made from what a workspace is.

-- A plan: one markdown plan file, or one plan made in the web app.
--
-- status lives only here: the markdown has no line for it, so `gad sync push` leaves it alone
-- (UpdatePlan doesn't name the column) and only `gad plans update <id> '{"status": …}'` changes
-- it.
--
-- repo, branch and worktree say where the plan was first stored, so that one database can hold every repo's plans.
-- gad sets them once: they say where the plan started, not where it's worked on now. NULL: stored outside a git repo.
CREATE TABLE plans (
  id          TEXT PRIMARY KEY,      -- UUIDv7, lowercase hyphenated
  slug        TEXT NOT NULL UNIQUE,  -- filename without .md; UNIQUE: `gad read plan <slug>` finds one plan
  title       TEXT NOT NULL,         -- the H1
  objective   TEXT,                  -- paragraph(s) under the H1, as markdown; NULL if there are none
  created_at  TEXT,                  -- YYYY-MM-DD, from **Created**; NULL if the plan has no such line
  updated_at  TEXT NOT NULL,         -- when the plan, or any of its phases or tasks, last changed (RFC 3339, UTC)
  status      TEXT NOT NULL DEFAULT 'active',  -- active (being worked), completed (done) or archived (stopped unfinished; it keeps its open tasks). No CHECK: see guideline. gad always writes it
  repo TEXT,      -- the repo: its origin remote as host/owner/name ("github.com/acme/shop"), else the main checkout's folder name
  branch TEXT,    -- the branch checked out; NULL on a detached HEAD
  worktree TEXT,  -- the checkout's root, home directory written as ~ ("~/code/shop-search")
  inserted_at TEXT,  -- when gad inserted the row (RFC 3339, UTC); NULL for plans stored before it
  tags TEXT,  -- the plan's tags, as a JSON array of strings, sorted and each once (["batch-2","ui"]); each is lower-case letters, digits and hyphens, 1 to 32 characters. NULL when it has none
  priority TEXT NOT NULL DEFAULT 'medium'  -- how much the plan matters, for the user and agents to read: highest, high, medium, low or lowest (no CHECK: see guideline)
);

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags AND OLD.priority IS NEW.priority)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'priority', OLD.priority, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_before_delete BEFORE DELETE ON plans BEGIN
  DELETE FROM blocker_waits WHERE waiting_blocker_id IS NOT NULL AND plan_id <> OLD.id
    AND blocker_id IN (SELECT b.id FROM blockers b JOIN tasks t ON t.id = b.watched_task_id WHERE t.plan_id = OLD.id);
  INSERT INTO blockers (id, plan_id, slug, title, kind, priority, created_at, updated_at)
  SELECT w.id, b.plan_id, 'external_' || w.id, OLD.slug || ':' || t.slug || ' (deleted)', 'external', b.priority,
    b.created_at, strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id JOIN tasks t ON t.id = b.watched_task_id
  WHERE t.plan_id = OLD.id AND b.plan_id <> OLD.id
    AND w.id > (SELECT min(k.id) FROM blocker_waits k WHERE k.blocker_id = b.id);
  UPDATE blocker_waits SET blocker_id = id, updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE plan_id <> OLD.id
    AND blocker_id IN (SELECT b.id FROM blockers b JOIN tasks t ON t.id = b.watched_task_id WHERE t.plan_id = OLD.id)
    AND id > (SELECT min(k.id) FROM blocker_waits k WHERE k.blocker_id = blocker_waits.blocker_id);
  DELETE FROM blockers WHERE plan_id <> OLD.id
    AND watched_task_id IN (SELECT id FROM tasks WHERE plan_id = OLD.id)
    AND NOT EXISTS (SELECT 1 FROM blocker_waits w WHERE w.blocker_id = blockers.id);
  UPDATE blockers SET
    kind = 'external',
    title = OLD.slug || ':' || (SELECT slug FROM tasks WHERE id = blockers.watched_task_id) || ' (deleted)',
    watched_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE plan_id <> OLD.id
    AND watched_task_id IN (SELECT id FROM tasks WHERE plan_id = OLD.id);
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
  worked_in_workspace_id TEXT REFERENCES workspaces(id),  -- the checkout the task was worked in (repo, directory, machine and branch), as recorded by gad tasks update; NULL when not recorded, and then worked_in comes from the history
  worked_in_at TEXT,  -- when that work was done (RFC 3339, UTC), as recorded with it; NULL when not recorded or not known
  -- One task (or todo) per slug within a plan. Its index (plan_id first) also serves listing a
  -- plan's tasks and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- Why: deleting a phase (`gad sync push` drops phases that left the document) cascades to tasks
-- by phase_id. SQLite has no index on a foreign key's child column unless one is made, so without
-- this every phase delete scans the tasks of every plan. The cost is one small index on a
-- write-light table; SQLite's foreign-key docs recommend it for this reason.
CREATE INDEX tasks_phase_id ON tasks (phase_id);

-- +goose StatementBegin
CREATE TRIGGER tasks_history_insert AFTER INSERT ON tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'phase_id', NEW.phase_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'status', NEW.status, 'priority', NEW.priority, 'comments', NEW.comments, 'design', NEW.design, 'relevant_files', NEW.relevant_files, 'unknowns', NEW.unknowns, 'verification', NEW.verification, 'rank', NEW.rank, 'worked_in_workspace_id', NEW.worked_in_workspace_id, 'worked_in_at', NEW.worked_in_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER tasks_history_update AFTER UPDATE ON tasks
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.phase_id IS NEW.phase_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.status IS NEW.status AND OLD.priority IS NEW.priority AND OLD.comments IS NEW.comments AND OLD.design IS NEW.design AND OLD.relevant_files IS NEW.relevant_files AND OLD.unknowns IS NEW.unknowns AND OLD.verification IS NEW.verification AND OLD.rank IS NEW.rank AND OLD.worked_in_workspace_id IS NEW.worked_in_workspace_id AND OLD.worked_in_at IS NEW.worked_in_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'phase_id', NEW.phase_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'status', NEW.status, 'priority', NEW.priority, 'comments', NEW.comments, 'design', NEW.design, 'relevant_files', NEW.relevant_files, 'unknowns', NEW.unknowns, 'verification', NEW.verification, 'rank', NEW.rank, 'worked_in_workspace_id', NEW.worked_in_workspace_id, 'worked_in_at', NEW.worked_in_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER tasks_history_delete AFTER DELETE ON tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('tasks', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'phase_id', OLD.phase_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'status', OLD.status, 'priority', OLD.priority, 'comments', OLD.comments, 'design', OLD.design, 'relevant_files', OLD.relevant_files, 'unknowns', OLD.unknowns, 'verification', OLD.verification, 'rank', OLD.rank, 'worked_in_workspace_id', OLD.worked_in_workspace_id, 'worked_in_at', OLD.worked_in_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER tasks_before_delete BEFORE DELETE ON tasks
WHEN EXISTS (SELECT 1 FROM plans WHERE id = OLD.plan_id)
BEGIN
  DELETE FROM blocker_waits WHERE waiting_blocker_id IS NOT NULL
    AND blocker_id IN (SELECT id FROM blockers WHERE watched_task_id = OLD.id);
  INSERT INTO blockers (id, plan_id, slug, title, kind, priority, created_at, updated_at)
  SELECT w.id, b.plan_id, 'external_' || w.id,
    (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug || ' (deleted)', 'external', b.priority,
    b.created_at, strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id
  WHERE b.watched_task_id = OLD.id
    AND w.id > (SELECT min(k.id) FROM blocker_waits k WHERE k.blocker_id = b.id);
  UPDATE blocker_waits SET blocker_id = id, updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE blocker_id IN (SELECT id FROM blockers WHERE watched_task_id = OLD.id)
    AND id > (SELECT min(k.id) FROM blocker_waits k WHERE k.blocker_id = blocker_waits.blocker_id);
  DELETE FROM blockers WHERE watched_task_id = OLD.id
    AND NOT EXISTS (SELECT 1 FROM blocker_waits w WHERE w.blocker_id = blockers.id);
  UPDATE blockers SET
    kind = 'external',
    title = (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug || ' (deleted)',
    watched_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE watched_task_id = OLD.id;
  UPDATE links SET
    orphan = 1,
    to_ref = (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug,
    to_plan_id = NULL,
    to_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE to_task_id = OLD.id;
END;
-- +goose StatementEnd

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

-- Something that holds work up until it's met: a task finished, an answer or an action from the user, or something
-- outside gad. What waits on it is in blocker_waits.
CREATE TABLE blockers (
  id               TEXT PRIMARY KEY,  -- UUIDv7
  plan_id          TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan it's in; goes with the plan. NULL when it's a request's
  request_id       TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it's on; goes with the request. NULL when it's a plan's
  watched_task_id  TEXT REFERENCES tasks(id),  -- kind task: the task to finish, in any plan; open until it's completed or skipped. NULL otherwise. Deleting that task makes this blocker external (trigger tasks_before_delete)
  slug             TEXT NOT NULL,     -- a question or an action: its number, B1, B2 and so on within its plan or request, which never changes. Kind task: derived by gad from the task, "task_1.3", or "task_<plan>:1.3" in another plan. Kind external: "external_" and its number
  title            TEXT NOT NULL,     -- what it waits for, as markdown (one line); for a question, the question; "" for kind task
  kind             TEXT NOT NULL,     -- task, user_question (you pick an answer), user_action (only you can do it) or external (something outside gad); a request's is user_question or user_action (no CHECK: see guideline)
  body             TEXT,              -- a question or an action: the background, options and recommendation, or the steps to take, as markdown. NULL otherwise
  relevant_files   TEXT,              -- a question or an action: what to look at first, as markdown; NULL when there's nothing
  outcome          TEXT,              -- how it was resolved ("picked A"), as markdown; NULL while open or when resolved without one. On an open user_question: why you sent it back
  resolved_at      TEXT,              -- when someone resolved it (RFC 3339, UTC); NULL while not resolved by hand
  created_at       TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at       TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  status TEXT NOT NULL DEFAULT 'open',  -- not_ready, open, ready, review, done or dropped (no CHECK: see guideline)
  step TEXT,  -- open: failed; ready and review: clarify or changes when the reply sends it back. NULL otherwise
  priority TEXT NOT NULL DEFAULT 'medium',  -- its own, whatever the tasks it holds up have, so blockers can be ranked: highest, high, medium, low or lowest (no CHECK: see guideline)
  checking_until TEXT,  -- the user isn't asked before this time (RFC 3339, UTC), unless the check ends first; NULL when it isn't being checked
  -- A blocker is a plan's or a request's.
  CHECK ((plan_id IS NULL) <> (request_id IS NULL)),
  -- One blocker per slug within a plan. Its index (plan_id first) also serves listing a plan's blockers and the
  -- cascade from plans.
  UNIQUE (plan_id, slug),
  -- The same within a request. Its index also serves listing a request's blockers and the cascade from requests.
  UNIQUE (request_id, slug)
);

-- Why: one blocker per task to finish within a plan, so that whatever waits on 1.3 shares it. Its index (the task
-- first) also finds what a finished or deleted task held up.
CREATE UNIQUE INDEX blockers_watched_task_id ON blockers (watched_task_id, plan_id) WHERE watched_task_id IS NOT NULL;

-- Why: each poll of an open page looks for a changed priority on requests' blockers, which is in no change. It holds only
-- the few that aren't at medium, so the poll doesn't read every blocker, and writes to the others don't pay for it.
CREATE INDEX blockers_request_priority ON blockers (priority) WHERE request_id IS NOT NULL AND priority <> 'medium';

-- +goose StatementBegin
CREATE TRIGGER blockers_history_insert AFTER INSERT ON blockers WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'watched_task_id', NEW.watched_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'priority', NEW.priority, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER blockers_history_update AFTER UPDATE ON blockers
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.request_id IS NEW.request_id AND OLD.watched_task_id IS NEW.watched_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.body IS NEW.body AND OLD.relevant_files IS NEW.relevant_files AND OLD.outcome IS NEW.outcome AND OLD.resolved_at IS NEW.resolved_at AND OLD.priority IS NEW.priority AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'watched_task_id', NEW.watched_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'priority', NEW.priority, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER blockers_history_delete AFTER DELETE ON blockers WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'request_id', OLD.request_id, 'watched_task_id', OLD.watched_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'body', OLD.body, 'relevant_files', OLD.relevant_files, 'outcome', OLD.outcome, 'resolved_at', OLD.resolved_at, 'priority', OLD.priority, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- Why: gad serve looks every few seconds for questions to check, and an open page for whether one's check ended. Without
-- it, each look scans every blocker there ever was.
CREATE INDEX blockers_checking ON blockers (checking_until) WHERE checking_until IS NOT NULL;

-- One thing that waits on a blocker: a task, or a question or an action that isn't the user's turn yet.
CREATE TABLE blocker_waits (
  id                  TEXT PRIMARY KEY,  -- UUIDv7
  plan_id             TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan of what waits; goes with the plan
  task_id             TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- what waits, when it's a task. Goes with it
  waiting_blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- what waits, when it's a question or an action. Goes with it
  blocker_id          TEXT NOT NULL REFERENCES blockers(id) ON DELETE CASCADE,  -- what it waits on, in any plan. Goes with it: gad only deletes a question or an action that nothing waits on
  created_at          TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at          TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- What waits is a task or a blocker. Longer loops are refused in Go.
  CHECK ((task_id IS NULL) <> (waiting_blocker_id IS NULL)),
  CHECK (waiting_blocker_id IS NOT blocker_id)
);

-- Why: the same wait is there once. It also lists what a task or a blocker waits on.
CREATE UNIQUE INDEX blocker_waits_once ON blocker_waits (coalesce(task_id, waiting_blocker_id), blocker_id);

-- Why: list a plan's waits when it loads, and follow the cascade from plans.
CREATE INDEX blocker_waits_plan_id ON blocker_waits (plan_id);

-- Why: deleting a task cascades to its waits, and gad looks up what a task waits on. Without it, both scan every wait.
CREATE INDEX blocker_waits_task_id ON blocker_waits (task_id);

-- Why: deleting a question or an action cascades to its own waits, and gad looks up what it waits on. Without it, both
-- scan every wait.
CREATE INDEX blocker_waits_waiting_blocker_id ON blocker_waits (waiting_blocker_id);

-- Why: deleting a blocker cascades to the waits on it, and gad looks up what a blocker holds up. Without it, both scan
-- every wait.
CREATE INDEX blocker_waits_blocker_id ON blocker_waits (blocker_id);

-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_insert AFTER INSERT ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'waiting_blocker_id', NEW.waiting_blocker_id, 'blocker_id', NEW.blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_update AFTER UPDATE ON blocker_waits
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.waiting_blocker_id IS NEW.waiting_blocker_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'waiting_blocker_id', NEW.waiting_blocker_id, 'blocker_id', NEW.blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_delete AFTER DELETE ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'waiting_blocker_id', OLD.waiting_blocker_id, 'blocker_id', OLD.blocker_id, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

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

-- A plan's or a request's supporting file (log, mock, note, research, task or to-do document), whose text gad keeps,
-- or a web page it uses. A request's plans are in request_plans, not here.
CREATE TABLE artifacts (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan it belongs to; goes with the plan. NULL when it's a request's
  request_id  TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it belongs to; goes with the request. NULL when it's a plan's
  slug        TEXT NOT NULL,         -- its short link's label, as "<kind>-<number>": "note-1" shows as "Note 1". Given by gad, and not used again
  title       TEXT NOT NULL,         -- what it is, as markdown (one line): "Two worktrees pushing one plan"
  kind        TEXT NOT NULL,         -- log, mock, note, research, task_doc, todo_doc, or link for any other web page (no CHECK: see guideline)
  target      TEXT NOT NULL,         -- a file's path relative to the plan's file ("notes/2026-12-02-x.md"), never absolute; or an http(s) URL
  text        TEXT,                  -- a file's text, as markdown, kept in gad; NULL for a web page
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- An artifact is a plan's or a request's. Only a plan's is tied to tasks (artifact_tasks; checked in Go).
  CHECK ((plan_id IS NULL) <> (request_id IS NULL)),
  -- One artifact per label, and one label per file or page, within a plan. The first index (plan_id first) also
  -- serves listing a plan's artifacts and the cascade from plans.
  UNIQUE (plan_id, slug),
  UNIQUE (plan_id, target),
  -- The same two within a request; the first also serves listing a request's artifacts and the cascade.
  UNIQUE (request_id, slug),
  UNIQUE (request_id, target)
);

-- +goose StatementBegin
CREATE TRIGGER artifacts_history_insert AFTER INSERT ON artifacts WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER artifacts_history_update AFTER UPDATE ON artifacts
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.request_id IS NEW.request_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.target IS NEW.target AND OLD.text IS NEW.text AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER artifacts_history_delete AFTER DELETE ON artifacts WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'request_id', OLD.request_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'target', OLD.target, 'text', OLD.text, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- A task that an artifact matters to: the one that made it, or one that needs it. An artifact with no rows
-- here belongs to the plan as a whole. The task is in the artifact's own plan (checked in Go).
CREATE TABLE artifact_tasks (
  id           TEXT PRIMARY KEY,     -- UUIDv7
  plan_id      TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,      -- the plan of both ends; history needs it on every row
  artifact_id  TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,  -- the artifact; goes with it
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,      -- the task; goes with it, and the artifact stays
  created_at   TEXT NOT NULL,        -- when the row was inserted (RFC 3339, UTC)
  updated_at   TEXT NOT NULL,        -- same as created_at: a tie is added or deleted, never changed
  -- An artifact is tied to a task once. Its index (artifact_id first) also serves listing an
  -- artifact's tasks and the cascade from artifacts.
  UNIQUE (artifact_id, task_id)
);

-- Why: loading or deleting a plan finds its ties by plan_id. Without it, both scan every plan's ties.
CREATE INDEX artifact_tasks_plan_id ON artifact_tasks (plan_id);

-- Why: deleting a task cascades to its ties by task_id. Without it, every task delete scans every tie.
CREATE INDEX artifact_tasks_task_id ON artifact_tasks (task_id);

-- +goose StatementBegin
CREATE TRIGGER artifact_tasks_history_insert AFTER INSERT ON artifact_tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifact_tasks', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'artifact_id', NEW.artifact_id, 'task_id', NEW.task_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER artifact_tasks_history_update AFTER UPDATE ON artifact_tasks
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.artifact_id IS NEW.artifact_id AND OLD.task_id IS NEW.task_id AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifact_tasks', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'artifact_id', NEW.artifact_id, 'task_id', NEW.task_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER artifact_tasks_history_delete AFTER DELETE ON artifact_tasks BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifact_tasks', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'artifact_id', OLD.artifact_id, 'task_id', OLD.task_id, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- One comment on a blocker (a question's or an action's thread) or on a request (its Conversation), which may reply
-- to another comment.
CREATE TABLE comments (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan of the blocker it's on (checked in Go); goes with the plan. NULL on a request, or on a request's blocker
  blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- the blocker it's on. NULL on a request. Goes with the blocker
  request_id  TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it's on. NULL on a blocker. Goes with the request
  parent_id   TEXT REFERENCES comments(id) ON DELETE CASCADE,  -- the comment it replies to, on the same thing (checked in Go). NULL when it starts a thread. Goes with that comment
  kind        TEXT NOT NULL,         -- from the user: answer or send_back. From an agent: rewrite, review (of the answer in parent_id), raised or answer; on a request, check (something it looked at) or step (something gad changed). From either: comment. No CHECK: see guideline
  verdict     TEXT,                  -- kind review: fine or concern. Kind check: fine, or fix. NULL otherwise (no CHECK: see guideline)
  body        TEXT NOT NULL,         -- what it says, as markdown
  actor       TEXT NOT NULL,         -- who posted it, as in changes: agent, user, or another --actor. A label, not proof of identity
  agent       TEXT,                  -- the coding agent ("claude-code"); NULL when there was none
  session     TEXT,                  -- the session that wrote it; NULL when not known
  host        TEXT,                  -- the machine's hostname; NULL when not known
  repo        TEXT,                  -- the repo it was working in, as in plans.repo; NULL outside a git repo
  cwd         TEXT,                  -- the directory it was working in, home directory written as ~; NULL when not known
  started_at  TEXT,                  -- when the agent started on it (RFC 3339, UTC); NULL when gad didn't start it
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  machine_id TEXT REFERENCES machines(id),  -- the machine it was written on, as in changes; the page shows it beside host. NULL when not known
  -- A comment is on a blocker or a request, also when it's a reply. One on a request has no plan.
  CHECK ((blocker_id IS NULL) <> (request_id IS NULL)),
  CHECK (request_id IS NULL OR plan_id IS NULL)
);

-- Why: every load of the plan page reads a plan's comments, and deleting a plan finds them by plan_id.
CREATE INDEX comments_plan_id ON comments (plan_id);

-- Why: deleting a blocker cascades to its comments, and the Blockers tab reads each question's thread.
CREATE INDEX comments_blocker_id ON comments (blocker_id);

-- Why: deleting a comment cascades to its replies by parent_id.
CREATE INDEX comments_parent_id ON comments (parent_id);

-- Why: the request page reads a request's comments, and deleting a request cascades to them.
CREATE INDEX comments_request_id ON comments (request_id);

-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'machine_id', NEW.machine_id, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.request_id IS NEW.request_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.machine_id IS NEW.machine_id AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'machine_id', NEW.machine_id, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'blocker_id', OLD.blocker_id, 'request_id', OLD.request_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'machine_id', OLD.machine_id, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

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
  session     TEXT,                   -- the session: --session, else $GAD_SESSION, else $CLAUDE_CODE_SESSION_ID; "human" by convention for a person. NULL for the store's own changes and those recorded before provenance
  workspace_id TEXT REFERENCES workspaces(id),  -- where it was made; NULL outside a git repo or recorded before this column
  commit_hash TEXT,                             -- the commit checked out then, in full, or the one named with `gad tasks finish --commit`; NULL as for workspace_id, and in a repo with no commits
  undone_by TEXT REFERENCES changes(id),  -- the change that undid this one, the newest if there were several; NULL if none did
  request_id TEXT,  -- NULL for a change that no request made
  machine_id TEXT REFERENCES machines(id)  -- the machine it came from: on a server, the one its token names; a change outside a git repo has no workspace but has one. NULL for the store's own changes (a baseline) and for those recorded before machines with no host
);

-- Why: `gad changes list --session <id>` finds one session's changes, across plans. Without this
-- it scans every change. changes only grows and gets one insert per command, so the extra write
-- is small.
CREATE INDEX changes_session ON changes (session);

-- Why: a workspace's last use and its changes are read by workspace_id, for `gad workspaces list` and the page. Without
-- it, both scan every change ever made. The id gives the newest one without a sort.
CREATE INDEX changes_workspace_id ON changes (workspace_id, id);

-- Why: what an undo undid is read by this, for the history. Nearly every change has none, so those aren't in it.
CREATE INDEX changes_undone_by ON changes (undone_by) WHERE undone_by IS NOT NULL;

-- Why: the Requests page shows what was changed for a request, and undo puts it back. Without it, both scan every change. Few changes have a request, and only those are in it.
CREATE INDEX changes_request_id ON changes (request_id) WHERE request_id IS NOT NULL;

-- Why: `gad changes list --machine` and a machine's last activity on the page read a machine's changes, newest first.
-- Without it, both scan every change ever made. changes gets one insert per command, so the extra write is small.
CREATE INDEX changes_machine_id ON changes (machine_id, id);

-- One row a change created, updated or deleted, as it was afterward (before, for a delete). A
-- change has at most one item per row: several writes to one row in a command become one item.
CREATE TABLE change_items (
  id          TEXT PRIMARY KEY,      -- UUIDv7; sorts in write order within a change
  change_id   TEXT NOT NULL REFERENCES changes(id),  -- the command that made it. Changes are never deleted, so no cascade
  plan_id     TEXT NOT NULL,         -- the plan the row belongs to (the row's own id, for a plans row). Not a foreign key: history outlives the plan
  entity      TEXT NOT NULL,         -- which table: plans, phases, tasks, notes, blockers, links and the others with *_history_* triggers (no CHECK: see guideline)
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
  entity      TEXT NOT NULL,         -- which table, as in change_items
  plan_id     TEXT NOT NULL,         -- the plan the row belongs to
  row_id      TEXT NOT NULL,         -- the row's id
  op          TEXT NOT NULL,         -- create, update or delete
  row         TEXT NOT NULL          -- every column of the row, as a JSON object (before the write, for a delete)
);

-- Where gad was run: one branch, checked out in one directory of one machine. gad adds a row at the first write from
-- there, and never deletes one. When it was first used is created_at, and when it was last used is its newest change.
-- Whether the directory and the branch still exist isn't stored: gad looks when it's asked.
CREATE TABLE workspaces (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  slug        TEXT NOT NULL UNIQUE,  -- host, directory and branch joined by "_", lowercase, other characters than a-z, 0-9, _ and - as one "-" ("sams-macbook-pro-local_code-shop-search_feat-search"); "detached" for no branch. Made once, in Go. Ends in "-2", "-3"... when another workspace has it
  host        TEXT NOT NULL,         -- the machine's hostname, as in changes
  repo        TEXT NOT NULL,         -- the repo, as in plans.repo ("github.com/acme/shop"). Outside a git repo there's no workspace
  directory   TEXT NOT NULL,         -- the checkout's root, home directory written as ~, as in plans.worktree ("~/code/shop-search")
  branch      TEXT,                  -- the branch checked out ("feat/search"), during a rebase the one being rebased; NULL on a detached HEAD
  created_at  TEXT NOT NULL,         -- when gad first wrote from there (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,          -- when the row's contents last changed (RFC 3339, UTC)
  machine_id TEXT REFERENCES machines(id)  -- the machine the checkout is on; gad always sets it. host stays, as the hostname seen when it was first used
);

-- UNIQUE: one workspace for each repo, directory, machine and branch. A detached HEAD has no branch, and SQLite treats
-- NULLs as different, so COALESCE makes all of them one. Also how a write finds its workspace.
CREATE UNIQUE INDEX workspaces_place ON workspaces (repo, directory, machine_id, COALESCE(branch, ''));

-- A computer that gad runs on. gad makes the row at the first write from a machine it doesn't know, with the ID in that
-- machine's ~/.config/gad/machine.toml.
CREATE TABLE machines (
  id            TEXT PRIMARY KEY,      -- UUIDv7, the machine's ID, as in its ~/.config/gad/machine.toml
  slug          TEXT NOT NULL UNIQUE,  -- its name in commands and workspace slugs, from the hostname at first: lowercase, ".local" dropped, other characters than a-z, 0-9 and - as "-" ("sams-macbook-pro"). Ends in "-2", "-3"... when another machine has it. UNIQUE: `gad machines get <slug>` finds one
  title         TEXT NOT NULL,         -- its name for people, from the hostname at first with ".local" dropped ("Sams-MacBook-Pro"); `gad machines rename` changes it and the slug
  host          TEXT NOT NULL,         -- the hostname it was first seen with, as os.Hostname gave it; never changes. A machine without a machine.toml takes the row with its hostname, once
  token_hash    TEXT,                  -- hex SHA-256 of the token `gad machines join` gave it; the server keeps no token itself. NULL for a machine that has never joined this server (every machine in a local database)
  joined_at     TEXT,                  -- when it last joined (RFC 3339, UTC): a join again after a lost token replaces token_hash and sets this. NULL as for token_hash
  last_seen_at  TEXT,                  -- when it last ran a command here (RFC 3339, UTC). Not a change of its contents: setting it leaves updated_at alone. NULL before its first command
  revoked_at    TEXT,                  -- when `gad machines revoke` stopped its token (RFC 3339, UTC); a join with a new invite clears it. NULL while it may run commands
  created_at    TEXT NOT NULL,         -- when gad first saw it (RFC 3339, UTC)
  updated_at    TEXT NOT NULL,          -- when the row's contents last changed (RFC 3339, UTC)
  polled_at TEXT,  -- when its daemon last polled for jobs (RFC 3339, UTC); last_seen_at is set by any command, so can't say a daemon is up. Leaves updated_at alone. NULL before the first poll
  reviewer_at TEXT  -- when a gad serve on it that has a reviewer last said that it runs (RFC 3339, UTC). Leaves updated_at alone, as polled_at does. NULL before the first time
);

-- A one-time code that `gad machines invite` printed on the server, for one `gad machines join`. A log table
-- (docs/guidelines/schema.md): no slug or title, since nothing names an invite but its code. Rows are kept after use,
-- so the server can say which invite let a machine in.
CREATE TABLE machine_invites (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  machine_id  TEXT REFERENCES machines(id),  -- the machine that joined with it; NULL until it's used. Machines are never deleted, so no cascade
  code_hash   TEXT NOT NULL UNIQUE,  -- hex SHA-256 of the code; the code itself is shown once and not kept. UNIQUE: a join finds its invite by the code
  expires_at  TEXT NOT NULL,         -- after this a join with it is refused (RFC 3339, UTC)
  used_at     TEXT,                  -- when a machine joined with it (RFC 3339, UTC); a second join with it is refused. NULL until then
  created_at  TEXT NOT NULL,         -- when it was made (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed: when it was used (RFC 3339, UTC)
  for_machine_id TEXT REFERENCES machines(id)  -- the machine this invite may rejoin (a lost token, or after a revoke); NULL: only a new machine may join with it. Last, where ALTER TABLE put it in databases made before. Machines are never deleted, so no cascade
);

-- What agents did, one row for each action, oldest first. Rows are only ever added. An agent reads it before it starts on
-- something, and adds a row when it starts. Nothing is assigned, so nothing has to be unassigned: whether a start still
-- matters follows from the thing itself (the view below).
--
-- A log table (docs/guidelines/schema.md): no slug, title or updated_at. It isn't part of a plan: no history, no markdown,
-- and adding a row doesn't change the updated_at of what it's about.
CREATE TABLE runs (
  id            TEXT PRIMARY KEY,  -- UUIDv7; sorts in the order things happened
  plan_id       TEXT,              -- the plan of what it's about; NULL for a request, which can be about several. Not a foreign key: the log outlives the plan
  workspace_id  TEXT REFERENCES workspaces(id),  -- where the agent runs: host, directory and branch; NULL outside a git repo
  entity        TEXT NOT NULL,     -- which table it's about, as in change_items: tasks, blockers, later requests (no CHECK: see guideline)
  row_id        TEXT NOT NULL,     -- the id of the row it's about. Not a foreign key, as in change_items
  action        TEXT NOT NULL,     -- started, or ended (only for an agent that gad runs itself, when it stops for any reason) (no CHECK: see guideline)
  session       TEXT NOT NULL,     -- who, as in changes.session; "serve-<request id>" for an agent that gad serve runs
  agent         TEXT,              -- the coding agent ("claude-code"), as in changes.agent; NULL when not known
  created_at    TEXT NOT NULL,      -- when it happened (RFC 3339, UTC)
  machine_id TEXT REFERENCES machines(id)  -- the machine the agent runs on, as in changes. NULL when not known
);

-- Why: every start looks up the last action on one thing, and the page does for each task and question it shows. Without
-- it, each scans the whole log, which only grows.
CREATE INDEX runs_row ON runs (entity, row_id, id);

-- One send of a blocker or request to an agent that the server doesn't run itself. A daemon's poll finds its jobs here,
-- and a job outlives a server restart. It's run state, not part of a plan: it has no history (noHistory), and no slug or
-- title, since nothing names a job but its ID. An ended job stays, to say why the item came back.
CREATE TABLE agent_jobs (
  id              TEXT PRIMARY KEY,  -- UUIDv7; the run's session is "serve-<id>"
  plan_id         TEXT REFERENCES plans(id) ON DELETE CASCADE,  -- the blocker's plan; NULL for a request, which can be about several
  entity          TEXT NOT NULL,     -- the table of what it's about: blockers or requests (no CHECK: see guideline)
  row_id          TEXT NOT NULL,     -- the id of that row. Not a foreign key, as in runs
  machine_id      TEXT REFERENCES machines(id),  -- the machine it's addressed to; NULL when none could take it, and error says why
  kind            TEXT NOT NULL,     -- clarify, review, check or reply (no CHECK: see guideline)
  comment_id      TEXT,              -- the user's comment that the reply goes under; NULL when there's none
  sent_updated_at TEXT NOT NULL,     -- the row's updated_at when sent (RFC 3339, UTC): a reply to a row that changed since is dropped
  take_over       INTEGER NOT NULL,  -- 1 when the user said to start though another agent has it
  claimed_at      TEXT,              -- when the daemon was handed it (RFC 3339, UTC); NULL until then
  seen_at         TEXT,              -- when the daemon last said it's running it (RFC 3339, UTC); NULL until claimed
  ended_at        TEXT,              -- when it was done, stopped or given up (RFC 3339, UTC); NULL while it's live
  error           TEXT,              -- why it came back to the user; NULL when it didn't
  created_at      TEXT NOT NULL,     -- when it was sent (RFC 3339, UTC)
  updated_at      TEXT NOT NULL      -- when the row's contents last changed, seen_at aside (RFC 3339, UTC)
);

-- UNIQUE: one live job for each thing and kind, so two sends can't both run. Also what a send, a stop and a reply look up.
CREATE UNIQUE INDEX agent_jobs_live ON agent_jobs (entity, row_id, kind) WHERE ended_at IS NULL;

-- Why: every daemon asks for its live jobs every 15 seconds. Ended jobs pile up, and aren't in the index.
CREATE INDEX agent_jobs_machine ON agent_jobs (machine_id) WHERE ended_at IS NULL;

-- Why: the page shows each item's latest job, to say why it came back.
CREATE INDEX agent_jobs_row ON agent_jobs (entity, row_id, id);

-- Why: deleting a plan finds its jobs by plan_id. Without it, each delete scans every job.
CREATE INDEX agent_jobs_plan_id ON agent_jobs (plan_id);

-- One stage of a run that gad itself started, on its server or on a client machine: waiting for its turn, writing,
-- being checked by a second agent, or being rewritten. The page shows the live one, and an audit compares models by what
-- became of their work. The row that's live (ended_at NULL) is also the claim on what the run is about: another server
-- leaves it alone, unless the row is older than a run can be. Run state, not part of a plan: it has no history
-- (noHistory), and no slug or title, since nothing names a stage but its ID. Rows stay after the run.
CREATE TABLE run_stages (
  id          TEXT PRIMARY KEY,  -- UUIDv7, so a run's stages sort in the order they began
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,  -- the blocker's plan; NULL for a request, which can be about several
  machine_id  TEXT REFERENCES machines(id),  -- the machine that runs it; NULL when not known
  entity      TEXT NOT NULL,     -- the table of what it's about, as in runs: blockers or requests (no CHECK: see guideline)
  row_id      TEXT NOT NULL,     -- the id of that row. Not a foreign key, as in runs
  session     TEXT NOT NULL,     -- the run's session, "serve-<id>", as in runs and changes; one for all the run's stages
  batch       TEXT,              -- shared by everything one Submit sent, to say "3 of 5 ready"; NULL when it wasn't sent by a Submit
  kind        TEXT NOT NULL,     -- what the run is for, as agent_jobs.kind: clarify, review, check, reply or filed, a question checked before the user is asked (no CHECK: see guideline)
  stage       TEXT NOT NULL,     -- queued, drafting, checking or rewriting; a run can have one more than once (no CHECK: see guideline)
  model       TEXT,              -- the model it was started with, such as claude-opus-5-5; NULL when queued, or left to Claude Code
  effort      TEXT,              -- the effort it was started with, such as high; NULL as for model
  ended_at    TEXT,              -- when it ended (RFC 3339, UTC); NULL while it's live
  outcome     TEXT,              -- how it ended: done, or for checking passed or flagged; failed, stopped, changed (what it's about changed meanwhile) or lost (its server went away). NULL while it's live (no CHECK: see guideline)
  note        TEXT,              -- for the user, in a line: what a check found, or why a stage failed; NULL when there's nothing to say
  created_at  TEXT NOT NULL,     -- when the stage began (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,      -- when the row's contents last changed (RFC 3339, UTC)
  claude_session TEXT  -- Claude Code's session ID (UUID) of the stage's last agent; NULL when queued, when its client machine sent none back, or from before gad kept it
);

-- UNIQUE: one live stage for each thing and kind, so of two servers that take the same request, one is refused. Also
-- what a stage's end and a claim look up.
CREATE UNIQUE INDEX run_stages_live ON run_stages (entity, row_id, kind) WHERE ended_at IS NULL;

-- Why: a question's and a request's page show the stages of their last run, in order. Without it, each look scans every
-- stage there ever was.
CREATE INDEX run_stages_row ON run_stages (entity, row_id, id);

-- Why: a plan's page finds its batch by plan_id, and deleting a plan finds its stages. Without it, both scan every stage.
CREATE INDEX run_stages_plan_id ON run_stages (plan_id);

-- One thing the user, or an agent, asked for: to close, archive, combine or spin off plans, among others. An agent that
-- can only read checks it and proposes the changes, and gad makes them. What it can't settle is a question or a comment
-- on the request, which the user answers.
--
-- Requests and blockers share one status, named by whose turn it is: not_ready (nobody yet), open (the user's), ready
-- (replied, not sent), review (an agent's), done, dropped. step says why or how far. A blocker's status follows from
-- the rest of its row and from what it waits on, so the history records neither: gad works it out again after every
-- write (blockers_stale_status). resolved_at is set exactly when a question or an action is done or dropped.
CREATE TABLE requests (
  id            TEXT PRIMARY KEY,      -- UUIDv7
  undo_of_id    TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- kind undo: the request to undo; goes with it. NULL otherwise
  slug          TEXT NOT NULL UNIQUE,  -- its number, from 1 ("12"); UNIQUE: `gad requests get 12` finds one
  title         TEXT NOT NULL,         -- what it asks, in one line: "Close 2026-12-01-github-actions-ci"
  kind          TEXT NOT NULL,         -- close, archive, combine, spin_off, undo or general (no CHECK: see guideline)
  status        TEXT NOT NULL,         -- not_ready, open, ready, review, done or dropped (no CHECK: see guideline)
  body          TEXT,                  -- what the user wrote with it, as markdown; NULL when nothing
  check_only    INTEGER NOT NULL DEFAULT 0,  -- 1 to stop after the check and only show what would change; else 0
  new_title     TEXT,                  -- kind combine or spin_off: the new plan's title; NULL when the agent may name it
  proposal      TEXT,                  -- the changes the last check proposed, as JSON that gad checks before it makes them; NULL before the first check
  error         TEXT,                  -- step failed: what went wrong, for the user; NULL otherwise
  actor         TEXT NOT NULL,         -- who asked, as in changes: user, agent, or another --actor
  session       TEXT,                  -- the session that asked, as in changes; NULL when not known
  check_session TEXT,                  -- the session of the agent that last checked it, to read or resume; NULL before the first check
  finished_at   TEXT,                  -- when it became done or dropped (RFC 3339, UTC); NULL while open
  created_at    TEXT NOT NULL,         -- when it was asked (RFC 3339, UTC)
  updated_at    TEXT NOT NULL,          -- when the row's contents last changed (RFC 3339, UTC)
  action TEXT,  -- the user's words from the form's Action field: "Update", "New plan"; NULL when left empty. Kind general is a new value of requests.kind, which needs no change here
  folders TEXT,  -- the folders the user opened to its agent, as a JSON array of absolute paths with the home directory written as ~ (["~/co"]); NULL when none
  step TEXT,  -- open: questions, draft or failed; ready: answers; review: queued, checking or applying; done: changed or unchanged. NULL when dropped (no CHECK: see guideline)
  priority TEXT NOT NULL DEFAULT 'medium'  -- shown and sorted by; the order requests are worked through doesn't follow it: highest, high, medium, low or lowest (no CHECK: see guideline)
);

-- Why: undo looks for an earlier undo of the same request, and deleting a request cascades to its undo. Without it, both scan every request.
CREATE INDEX requests_undo_of_id ON requests (undo_of_id);

-- The requests that aren't at medium, few, so that each poll of an open page sees a changed priority without reading every
-- request: a request's priority is in no change, and moving its updated_at would throw away a check under way.
CREATE INDEX requests_priority ON requests (priority) WHERE priority <> 'medium';

-- A plan that a request is about, or that it made.
CREATE TABLE request_plans (
  id            TEXT PRIMARY KEY,      -- UUIDv7
  request_id    TEXT NOT NULL REFERENCES requests(id) ON DELETE CASCADE,  -- the request; goes with it
  plan_id       TEXT NOT NULL,         -- the plan. Not a foreign key: the request outlives it
  plan_slug     TEXT NOT NULL,         -- what the plan was called when it was asked, to show once it's renamed or gone
  role          TEXT NOT NULL,         -- source (asked about) or new (made by the request) (no CHECK: see guideline)
  plan_version  TEXT,                  -- the plan's updated_at when it was last checked: gad checks again when it has changed since. NULL before the first check, and for a new plan
  created_at    TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at    TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- A plan is in a request once. Its index (request_id first) also serves the cascade from requests, and listing its plans.
  UNIQUE (request_id, plan_id)
);

-- Why: the Plans page shows each plan's open request, and a new one is refused while there is one. Without it, both scan the plans of every request ever made.
CREATE INDEX request_plans_plan_id ON request_plans (plan_id);

-- A task that a spin-off moves.
CREATE TABLE request_tasks (
  id            TEXT PRIMARY KEY,      -- UUIDv7
  request_id    TEXT NOT NULL REFERENCES requests(id) ON DELETE CASCADE,  -- the request; goes with it
  task_id       TEXT NOT NULL,         -- the task to move. Not a foreign key: the request outlives it
  task_slug     TEXT NOT NULL,         -- its number when it was asked ("3.2"), to show once it has moved
  created_at    TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at    TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- A task is in a request once. Its index (request_id first) also serves the cascade from requests, and listing its tasks.
  UNIQUE (request_id, task_id)
);

CREATE VIEW unfinished_runs AS
SELECT a.id, a.plan_id, a.workspace_id, a.entity, a.row_id, a.session, a.agent, a.created_at
FROM runs a
WHERE a.action = 'started'
  AND a.id = (SELECT max(l.id) FROM runs l WHERE l.entity = a.entity AND l.row_id = a.row_id)
  AND CASE a.entity
    -- A task, until it's done, paused, blocked or put back.
    WHEN 'tasks' THEN EXISTS (SELECT 1 FROM tasks t WHERE t.id = a.row_id AND t.status = 'in_progress')
    -- A question, until it's changed: asked again, answered or sent back with other words.
    WHEN 'blockers' THEN EXISTS (SELECT 1 FROM blockers b WHERE b.id = a.row_id AND b.updated_at <= a.created_at)
    -- A request, until it's finished: done or dropped.
    WHEN 'requests' THEN EXISTS (SELECT 1 FROM requests r WHERE r.id = a.row_id AND r.finished_at IS NULL)
    ELSE 0 END;

-- What holds work up: each unresolved blocker, with the tasks that wait on it. status and step are what they are now:
-- one whose time to be checked has passed is open, though no write has stored that yet.
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body, b.relevant_files,
  CAST(CASE WHEN b.step = 'checking' AND b.checking_until <= strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN 'open' ELSE b.status END AS TEXT) AS status,
  CAST(CASE WHEN b.step IS NULL OR b.step = 'checking' AND b.checking_until <= strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN '' ELSE b.step END AS TEXT) AS step,  -- "" for none
  b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));

-- The blockers whose stored status or step isn't what it should be, for gad to write. A question being checked is
-- not_ready with the step checking, until checking_until. A reply, or another blocker it waits on, comes first. Time alone can now put a row here, so a read takes the status from here too
-- (Tx.BlockerStamps), and doesn't count on the last write.
CREATE VIEW blockers_stale_status AS
SELECT w.id,
  w.status,  -- what it should be
  w.step     -- what it should be; "" for none, stored as NULL
FROM (
  SELECT x.id,
    CAST(CASE WHEN x.status = 'checking' THEN 'not_ready' ELSE x.status END AS TEXT) AS status,
    CAST(CASE
      WHEN x.status = 'checking' THEN 'checking'
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Clarify:%' THEN 'clarify'
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Request changes:%' THEN 'changes'
      WHEN x.status = 'open' AND x.was_step = 'failed' THEN 'failed'
      ELSE ''
    END AS TEXT) AS step,
    x.was_status, x.was_step
  FROM (
    SELECT b.id, b.outcome, b.status AS was_status, b.step AS was_step,
      CAST(CASE
        WHEN b.resolved_at IS NOT NULL THEN CASE WHEN b.outcome LIKE 'Dropped:%' THEN 'dropped' ELSE 'done' END  -- reviewed or not: nothing finished reopens
        WHEN b.kind = 'task' THEN CASE WHEN t.status IN ('completed', 'skipped') THEN 'done' ELSE 'not_ready' END
        WHEN b.kind = 'external' THEN 'not_ready'
        WHEN b.outcome IS NOT NULL THEN CASE  -- a reply: not sent (ready), its review failed (open), else an agent's
          WHEN b.status = 'ready' THEN 'ready' WHEN b.status = 'open' AND b.step = 'failed' THEN 'open' ELSE 'review' END
        WHEN EXISTS (SELECT 1 FROM blocker_waits bw JOIN open_blockers o ON o.id = bw.blocker_id WHERE bw.waiting_blocker_id = b.id) THEN 'not_ready'
        WHEN b.checking_until > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN 'checking'  -- not a status: it's made not_ready above, with this as its step
        ELSE 'open'
      END AS TEXT) AS status
    FROM blockers b LEFT JOIN tasks t ON t.id = b.watched_task_id
    WHERE b.request_id IS NULL
  ) x
) w
WHERE w.status IS NOT w.was_status OR w.step IS NOT coalesce(w.was_step, '');

-- +goose Down
-- Triggers first: they name other tables, which SQLite checks while it drops the one they are on.
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
DROP TRIGGER plans_before_delete;
DROP TRIGGER phases_history_insert;
DROP TRIGGER phases_history_update;
DROP TRIGGER phases_history_delete;
DROP TRIGGER tasks_history_insert;
DROP TRIGGER tasks_history_update;
DROP TRIGGER tasks_history_delete;
DROP TRIGGER tasks_before_delete;
DROP TRIGGER notes_history_insert;
DROP TRIGGER notes_history_update;
DROP TRIGGER notes_history_delete;
DROP TRIGGER blockers_history_insert;
DROP TRIGGER blockers_history_update;
DROP TRIGGER blockers_history_delete;
DROP TRIGGER blocker_waits_history_insert;
DROP TRIGGER blocker_waits_history_update;
DROP TRIGGER blocker_waits_history_delete;
DROP TRIGGER links_history_insert;
DROP TRIGGER links_history_update;
DROP TRIGGER links_history_delete;
DROP TRIGGER artifacts_history_insert;
DROP TRIGGER artifacts_history_update;
DROP TRIGGER artifacts_history_delete;
DROP TRIGGER artifact_tasks_history_insert;
DROP TRIGGER artifact_tasks_history_update;
DROP TRIGGER artifact_tasks_history_delete;
DROP TRIGGER comments_history_insert;
DROP TRIGGER comments_history_update;
DROP TRIGGER comments_history_delete;
DROP VIEW blockers_stale_status;
DROP VIEW open_blockers;
DROP VIEW unfinished_runs;
DROP TABLE request_tasks;
DROP TABLE request_plans;
DROP TABLE run_stages;
DROP TABLE agent_jobs;
DROP TABLE runs;
DROP TABLE machine_invites;
DROP TABLE change_pending;
DROP TABLE change_items;
DROP TABLE comments;
DROP TABLE artifact_tasks;
DROP TABLE links;
DROP TABLE blocker_waits;
DROP TABLE notes;
DROP TABLE changes;
DROP TABLE artifacts;
DROP TABLE blockers;
DROP TABLE tasks;
DROP TABLE requests;
DROP TABLE workspaces;
DROP TABLE phases;
DROP TABLE machines;
DROP TABLE plans;
