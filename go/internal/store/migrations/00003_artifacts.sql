-- +goose Up

-- A plan's artifacts: its supporting files (logs, mocks, notes, research,
-- task and to-do documents) and the web pages it uses, such as Claude artifacts. gad stores where each one
-- is, never what it says. They show in the Task List's Brief comments as short links: "Note 1", "Mock 2".
--
-- Exception to docs/guidelines/schema.md: artifact_tasks has no slug or title, since nothing names a row of
-- it but its two ends.

-- One file or web page of a plan. A file that two plans use has a row in each.
CREATE TABLE artifacts (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  slug        TEXT NOT NULL,         -- its short link's label, as "<kind>-<number>": "note-1" shows as "Note 1". Given by gad, and not used again; only a clash between two branches changes the number
  title       TEXT NOT NULL,         -- what it is, as markdown (one line): "Two worktrees pushing one plan"
  kind        TEXT NOT NULL,         -- log, mock, note, research, task_doc, todo_doc, or link for any other web page (no CHECK: see guideline)
  target      TEXT NOT NULL,         -- a file's path relative to the plan's file ("notes/2026-12-02-x.md"), never absolute; or an http(s) URL
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- One artifact per label within a plan. Its index (plan_id first) also serves listing a plan's
  -- artifacts and the cascade from plans.
  UNIQUE (plan_id, slug),
  -- One label per file or page within a plan, so "Note 1" and "Note 2" are never the same file.
  UNIQUE (plan_id, target)
);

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

-- History: copy each row write into change_pending, as for the other tables.
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_insert AFTER INSERT ON artifacts BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_update AFTER UPDATE ON artifacts
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.target IS NEW.target AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_delete AFTER DELETE ON artifacts BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'target', OLD.target, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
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

-- +goose Down

-- Dropping a table drops its triggers and indexes. History keeps the rows' past versions.
DROP TABLE artifact_tasks;
DROP TABLE artifacts;
