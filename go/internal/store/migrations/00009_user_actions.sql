-- +goose Up

-- What only the user can do is a blocker of its own, with a number, its steps and any number of tasks that wait on it
-- It was a line of text
-- on one task, of kind user. Questions, which are tasks of kind decision, follow in the next migration.
--
-- Exception to docs/guidelines/schema.md: blocker_waits has no slug or title, since nothing names a row of it but its two
-- ends.

DROP TRIGGER tasks_before_delete;
DROP VIEW open_blockers;
-- gad empties change_pending after each command, so what's there after this is the migration's own.
CREATE TEMP TABLE old_pending AS SELECT coalesce(max(seq), 0) AS seq FROM change_pending;
-- The rows are kept aside while the table is replaced. Dropping it also deletes the comments on it, and the replies to
-- them, so those too. ORDER BY id restores each before its replies, since IDs are UUIDv7.
CREATE TEMP TABLE old_blockers AS SELECT * FROM blockers;
CREATE TEMP TABLE old_comments AS
WITH RECURSIVE staged(id) AS (
  SELECT id FROM comments WHERE blocker_id IS NOT NULL
  UNION
  SELECT c.id FROM comments c JOIN staged s ON c.parent_id = s.id
) SELECT * FROM comments WHERE id IN (SELECT id FROM staged);
DROP TABLE blockers;
CREATE TABLE blockers (
  id                TEXT PRIMARY KEY,  -- UUIDv7
  plan_id           TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it's in; goes with the plan
  task_id           TEXT REFERENCES tasks(id) ON DELETE CASCADE,  -- the blocked task; goes with it. NULL for the two user kinds: blocker_waits has what they hold up, and what they wait on
  blocking_task_id  TEXT REFERENCES tasks(id),  -- kind task: the task it waits on, in any plan. NULL otherwise. Deleting that task makes this blocker external (trigger below)
  slug              TEXT NOT NULL,     -- for the two user kinds its number, B1, B2 and so on, which never changes; one that was a decision keeps its task number. Otherwise derived by gad at every save from what it waits on: "task_1.2_1.1"
  title             TEXT NOT NULL,     -- what it waits for, as markdown (one line); for a question, the question; "" for a task blocker
  kind              TEXT NOT NULL,     -- task, user_question (you pick an answer), user_action (only you can do it), date, external (no CHECK: see guideline)
  body              TEXT,              -- the two user kinds: the background, options and recommendation, or the steps to take, as markdown. NULL otherwise
  relevant_files    TEXT,              -- the two user kinds: what to look at first, as markdown; NULL when there's nothing
  not_before        TEXT,              -- kind date: YYYY-MM-DD, the day it opens by itself. NULL otherwise
  outcome           TEXT,              -- how it was resolved ("picked A"), as markdown; NULL while open or when resolved without one. On an open user_question: why you sent it back
  resolved_at       TEXT,              -- when someone resolved it (RFC 3339, UTC); NULL while not resolved by hand
  created_at        TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at        TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- One blocker per slug within a plan. Its index (plan_id first) also serves listing a plan's
  -- blockers and the cascade from plans.
  UNIQUE (plan_id, slug)
);

INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, not_before, outcome, resolved_at, created_at, updated_at)
  SELECT id, plan_id, task_id, blocking_task_id, slug, title, kind, not_before, outcome, resolved_at, created_at, updated_at FROM old_blockers WHERE kind <> 'user';
-- Why: list a task's blockers, and follow the cascade from tasks.
CREATE INDEX blockers_task_id ON blockers (task_id);
-- Why: find what a task holds up when it's finished or deleted.
CREATE INDEX blockers_blocking_task_id ON blockers (blocking_task_id);
-- +goose StatementBegin
CREATE TRIGGER blockers_history_insert AFTER INSERT ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_update AFTER UPDATE ON blockers
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocking_task_id IS NEW.blocking_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.body IS NEW.body AND OLD.relevant_files IS NEW.relevant_files AND OLD.not_before IS NEW.not_before AND OLD.outcome IS NEW.outcome AND OLD.resolved_at IS NEW.resolved_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_delete AFTER DELETE ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocking_task_id', OLD.blocking_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'body', OLD.body, 'relevant_files', OLD.relevant_files, 'not_before', OLD.not_before, 'outcome', OLD.outcome, 'resolved_at', OLD.resolved_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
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

-- What waits on a question or an action, and what one waits on. One task that waits on another stays a row of blockers, of kind task.
CREATE TABLE blocker_waits (
  id                   TEXT PRIMARY KEY,  -- UUIDv7
  plan_id              TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan of what waits; goes with the plan
  task_id              TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- what waits, when it's a task. Goes with it
  blocker_id           TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- what waits, when it's a question or an action: it isn't the user's turn yet. Goes with it
  blocking_task_id     TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- what it waits on, when that's a task, in any plan. Goes with it
  blocking_blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- what it waits on, when that's a question or an action, in any plan. Goes with it: gad only deletes one that nothing waits on
  created_at           TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at           TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- One thing waits on one other thing, and at least one of them is a blocker. Longer loops are refused in Go.
  CHECK ((task_id IS NULL) <> (blocker_id IS NULL)),
  CHECK ((blocking_task_id IS NULL) <> (blocking_blocker_id IS NULL)),
  CHECK (blocker_id IS NOT NULL OR blocking_blocker_id IS NOT NULL),
  CHECK (blocker_id IS NOT blocking_blocker_id)
);
-- Why: the same wait is there once. It also lists what a task or a blocker waits on.
CREATE UNIQUE INDEX blocker_waits_once ON blocker_waits (coalesce(task_id, blocker_id), coalesce(blocking_task_id, blocking_blocker_id));
-- Why: list a plan's waits when it loads, and follow the cascade from plans.
CREATE INDEX blocker_waits_plan_id ON blocker_waits (plan_id);
-- Why: follow the cascades from tasks and blockers, and find what one holds up.
CREATE INDEX blocker_waits_task_id ON blocker_waits (task_id);
CREATE INDEX blocker_waits_blocker_id ON blocker_waits (blocker_id);
CREATE INDEX blocker_waits_blocking_task_id ON blocker_waits (blocking_task_id);
CREATE INDEX blocker_waits_blocking_blocker_id ON blocker_waits (blocking_blocker_id);
-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_insert AFTER INSERT ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'blocking_task_id', NEW.blocking_task_id, 'blocking_blocker_id', NEW.blocking_blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_update AFTER UPDATE ON blocker_waits
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.blocking_task_id IS NEW.blocking_task_id AND OLD.blocking_blocker_id IS NEW.blocking_blocker_id AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'blocking_task_id', NEW.blocking_task_id, 'blocking_blocker_id', NEW.blocking_blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_delete AFTER DELETE ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocker_id', OLD.blocker_id, 'blocking_task_id', OLD.blocking_task_id, 'blocking_blocker_id', OLD.blocking_blocker_id, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- Each user blocker's number, by age, then that of each deleted one, which the history still has.
CREATE TEMP TABLE numbers AS
  SELECT id, 'B' || row_number() OVER (PARTITION BY plan_id ORDER BY gone, created_at, id) AS slug FROM (
    SELECT id, plan_id, created_at, 0 AS gone FROM old_blockers WHERE kind = 'user'
    UNION ALL
    SELECT row_id, plan_id, min(json_extract(row, '$.created_at')), 1 FROM change_items
    WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user' AND row_id NOT IN (SELECT id FROM old_blockers) GROUP BY row_id, plan_id);
-- Each user blocker: the same row, and its task waits on it.
INSERT INTO blockers (id, plan_id, slug, title, kind, outcome, resolved_at, created_at, updated_at)
  SELECT id, plan_id, (SELECT n.slug FROM numbers n WHERE n.id = old_blockers.id), title, 'user_action', outcome, resolved_at, created_at, updated_at
  FROM old_blockers WHERE kind = 'user';
-- The wait's ID is the blocker's with its last digit one higher (plan.OldWaitID), since no two rows of a plan share one.
INSERT INTO blocker_waits (id, plan_id, task_id, blocking_blocker_id, created_at, updated_at)
  SELECT substr(id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(id, 36, 1)), 1), plan_id, task_id, id, created_at, updated_at FROM old_blockers WHERE kind = 'user';
INSERT INTO comments SELECT * FROM old_comments ORDER BY id;
-- The history reads as if they had always been so. Otherwise the next change would also hold this migration's, and
-- undoing it, or an older one, would bring back rows that gad no longer knows.
DELETE FROM change_pending WHERE seq > (SELECT seq FROM old_pending);
INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
  SELECT substr(i.id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(i.id, 36, 1)), 1), i.change_id, i.plan_id, 'blocker_waits', substr(i.row_id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(i.row_id, 36, 1)), 1), i.op,
    json_object('id', substr(i.row_id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(i.row_id, 36, 1)), 1), 'plan_id', i.plan_id, 'task_id', json_extract(i.row, '$.task_id'), 'blocker_id', NULL, 'blocking_task_id', NULL, 'blocking_blocker_id', i.row_id, 'created_at', json_extract(i.row, '$.created_at'), 'updated_at', json_extract(i.row, '$.updated_at')), i.created_at
  FROM change_items i WHERE i.entity = 'blockers' AND i.op <> 'update' AND json_extract(i.row, '$.kind') = 'user';
UPDATE change_items SET row = json_set(row, '$.kind', 'user_action', '$.task_id', NULL, '$.slug', (SELECT n.slug FROM numbers n WHERE n.id = row_id))
WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user';
DROP TABLE old_pending;
DROP TABLE numbers;
DROP TABLE old_comments;
DROP TABLE old_blockers;

-- The blockers that are open now, by the rule for each kind: a task blocker until its task is completed or skipped; a
-- date blocker until its day (local time); the two user kinds and external until resolved. Any blocker resolved by hand
-- is closed. Everything that asks "is this task blocked?" reads this view, so the rule lives in one place.
-- One row for each task that a blocker holds up, in task_id. A question or an action that holds up two tasks is here
-- twice, and one that holds up none is here once, with no task: count DISTINCT id.
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, coalesce(b.task_id, w.task_id) AS task_id, b.blocking_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.not_before, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.blocking_task_id
LEFT JOIN blocker_waits w ON w.blocking_blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'))
  AND (b.kind <> 'date' OR b.not_before IS NULL OR b.not_before > date('now', 'localtime'));

-- +goose Down

-- An action becomes a user blocker of each task that waits on it. Lost: its steps and files, what it waits on, and an
-- action that no task waits on.
DROP TRIGGER tasks_before_delete;
DROP VIEW open_blockers;
CREATE TEMP TABLE old_pending AS SELECT coalesce(max(seq), 0) AS seq FROM change_pending;
CREATE TEMP TABLE old_waits AS
  SELECT w.*, row_number() OVER (PARTITION BY w.blocking_blocker_id ORDER BY w.created_at, w.id) AS n
  FROM blocker_waits w WHERE w.task_id IS NOT NULL AND w.blocking_blocker_id IS NOT NULL;
DROP TABLE blocker_waits;
-- The rows are kept aside while the table is replaced. Dropping it also deletes the comments on it, so those too.
CREATE TEMP TABLE old_blockers AS SELECT * FROM blockers;
CREATE TEMP TABLE old_comments AS SELECT * FROM comments WHERE blocker_id IS NOT NULL;
DROP TABLE blockers;
CREATE TABLE blockers (
  id                TEXT PRIMARY KEY,  -- UUIDv7
  plan_id           TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it's in; goes with the plan
  task_id           TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,  -- the blocked task; goes with it
  blocking_task_id  TEXT REFERENCES tasks(id),  -- kind task: the task it waits on, in any plan. NULL otherwise. Deleting that task makes this blocker external (trigger below)
  slug              TEXT NOT NULL,     -- derived by gad at every save from what it waits on: "task_1.2_1.1"
  title             TEXT NOT NULL,     -- what it waits for, as markdown (one line); "" for a task blocker
  kind              TEXT NOT NULL,     -- task, user, date, external (no CHECK: see guideline)
  not_before        TEXT,              -- kind date: YYYY-MM-DD, the day it opens by itself. NULL otherwise
  outcome           TEXT,              -- how it was resolved ("picked A"), as markdown; NULL while open or when resolved without one
  resolved_at       TEXT,              -- when someone resolved it (RFC 3339, UTC); NULL while not resolved by hand
  created_at        TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at        TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- One blocker per slug within a plan. Its index (plan_id first) also serves listing a plan's
  -- blockers and the cascade from plans.
  UNIQUE (plan_id, slug)
);

INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, not_before, outcome, resolved_at, created_at, updated_at)
  SELECT id, plan_id, task_id, blocking_task_id, slug, title, kind, not_before, outcome, resolved_at, created_at, updated_at FROM old_blockers WHERE kind NOT IN ('user_question', 'user_action');
-- Why: list a task's blockers, and follow the cascade from tasks.
CREATE INDEX blockers_task_id ON blockers (task_id);
-- Why: find what a task holds up when it's finished or deleted.
CREATE INDEX blockers_blocking_task_id ON blockers (blocking_task_id);
-- +goose StatementBegin
CREATE TRIGGER blockers_history_insert AFTER INSERT ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_update AFTER UPDATE ON blockers
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocking_task_id IS NEW.blocking_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.not_before IS NEW.not_before AND OLD.outcome IS NEW.outcome AND OLD.resolved_at IS NEW.resolved_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocking_task_id', NEW.blocking_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'not_before', NEW.not_before, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_delete AFTER DELETE ON blockers BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocking_task_id', OLD.blocking_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'not_before', OLD.not_before, 'outcome', OLD.outcome, 'resolved_at', OLD.resolved_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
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

-- The first keeps the action's ID, and with it the comments. The slug is one gad would give it.
INSERT INTO blockers (id, plan_id, task_id, slug, title, kind, outcome, resolved_at, created_at, updated_at)
  SELECT iif(w.n = 1, b.id, w.id), w.plan_id, w.task_id,
    'user_' || t.slug || '_' || row_number() OVER (PARTITION BY w.task_id ORDER BY b.created_at, b.id),
    b.title, 'user', b.outcome, b.resolved_at, b.created_at, b.updated_at
  FROM old_waits w JOIN old_blockers b ON b.id = w.blocking_blocker_id JOIN tasks t ON t.id = w.task_id
  WHERE b.kind = 'user_action';
INSERT INTO comments SELECT * FROM old_comments WHERE blocker_id IN (SELECT id FROM blockers) ORDER BY id;
-- The same in the history. An action there that no task ever waited on goes, and so do the waits.
DELETE FROM change_pending WHERE seq > (SELECT seq FROM old_pending);
CREATE TEMP TABLE held AS
  SELECT json_extract(i.row, '$.blocking_blocker_id') AS id, min(json_extract(i.row, '$.task_id')) AS task_id
  FROM change_items i WHERE i.entity = 'blocker_waits' GROUP BY 1 HAVING min(json_extract(i.row, '$.task_id')) IS NOT NULL;
DELETE FROM held WHERE id IN (SELECT id FROM blockers);
INSERT INTO held SELECT id, task_id FROM blockers WHERE kind = 'user';
DELETE FROM change_items WHERE entity = 'blocker_waits';
DELETE FROM change_items WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user_action' AND row_id NOT IN (SELECT id FROM held);
UPDATE change_items SET row = json_remove(json_set(row, '$.kind', 'user', '$.task_id', (SELECT h.task_id FROM held h WHERE h.id = row_id),
  '$.slug', coalesce((SELECT b.slug FROM blockers b WHERE b.id = row_id), json_extract(row, '$.slug'))), '$.body', '$.relevant_files')
WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user_action';
UPDATE change_items SET row = json_remove(row, '$.body', '$.relevant_files') WHERE entity = 'blockers';
DROP TABLE held;
DROP TABLE old_pending;
DROP TABLE old_comments;
DROP TABLE old_waits;
DROP TABLE old_blockers;

-- The blockers that are open now, by the rule for each kind: a task blocker until its task is
-- completed or skipped; a date blocker until its day (local time); user and external until
-- resolved. Any blocker resolved by hand is closed. Everything that asks "is this task blocked?"
-- reads this view, so the rule lives in one place.
CREATE VIEW open_blockers AS
SELECT b.*
FROM blockers b
LEFT JOIN tasks t ON t.id = b.blocking_task_id
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'))
  AND (b.kind <> 'date' OR b.not_before IS NULL OR b.not_before > date('now', 'localtime'));
