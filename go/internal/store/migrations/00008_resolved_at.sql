-- +goose Up

-- A blocker is resolved, not cleared. The open_blockers view and the history triggers name the column too,
-- and the triggers also as a key in the JSON they write, so they're made again.
DROP TRIGGER blockers_history_insert;
DROP TRIGGER blockers_history_update;
DROP TRIGGER blockers_history_delete;
DROP VIEW open_blockers;
ALTER TABLE blockers RENAME COLUMN cleared_at TO resolved_at;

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

-- The history says resolved_at too, so that undo and old versions of a plan need one name.
UPDATE change_items SET row = json_set(json_remove(row, '$.cleared_at'), '$.resolved_at', json_extract(row, '$.cleared_at'))
WHERE entity = 'blockers' AND json_type(row, '$.cleared_at') IS NOT NULL;
UPDATE change_pending SET row = json_set(json_remove(row, '$.cleared_at'), '$.resolved_at', json_extract(row, '$.cleared_at'))
WHERE entity = 'blockers' AND json_type(row, '$.cleared_at') IS NOT NULL;

-- +goose Down

DROP TRIGGER blockers_history_insert;
DROP TRIGGER blockers_history_update;
DROP TRIGGER blockers_history_delete;
DROP VIEW open_blockers;
ALTER TABLE blockers RENAME COLUMN resolved_at TO cleared_at;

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

UPDATE change_items SET row = json_set(json_remove(row, '$.resolved_at'), '$.cleared_at', json_extract(row, '$.resolved_at'))
WHERE entity = 'blockers' AND json_type(row, '$.resolved_at') IS NOT NULL;
UPDATE change_pending SET row = json_set(json_remove(row, '$.resolved_at'), '$.cleared_at', json_extract(row, '$.resolved_at'))
WHERE entity = 'blockers' AND json_type(row, '$.resolved_at') IS NOT NULL;
