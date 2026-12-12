-- +goose Up

-- Priorities: plans, blockers and requests get the one tasks have, and it's Medium until
-- someone changes it. Tasks need no change: their column has no CHECK, so highest and lowest fit it.
ALTER TABLE plans ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium';  -- how much the plan matters, for the user and agents to read: highest, high, medium, low or lowest (no CHECK: see guideline)
ALTER TABLE blockers ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium';  -- its own, whatever the tasks it holds up have, so blockers can be ranked: highest, high, medium, low or lowest (no CHECK: see guideline)
ALTER TABLE requests ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium';  -- shown and sorted by; the order requests are worked through doesn't follow it: highest, high, medium, low or lowest (no CHECK: see guideline)
-- The requests that aren't at medium, few, so that each poll of an open page sees a changed priority without reading every
-- request: a request's priority is in no change, and moving its updated_at would throw away a check under way.
CREATE INDEX requests_priority ON requests (priority) WHERE priority <> 'medium';
-- The same for the blockers on requests, which are in no change either.
CREATE INDEX blockers_request_priority ON blockers (priority) WHERE request_id IS NOT NULL AND priority <> 'medium';

-- The history triggers list every column, so they're made again with priority. So are the two that split a deleted
-- task's blocker into one for each thing that waited on it: each keeps the priority. Requests have no history.
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
DROP TRIGGER blockers_history_insert;
DROP TRIGGER blockers_history_update;
DROP TRIGGER blockers_history_delete;
DROP TRIGGER tasks_before_delete;
DROP TRIGGER plans_before_delete;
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

-- +goose Down

DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
DROP TRIGGER blockers_history_insert;
DROP TRIGGER blockers_history_update;
DROP TRIGGER blockers_history_delete;
DROP TRIGGER tasks_before_delete;
DROP TRIGGER plans_before_delete;
-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_insert AFTER INSERT ON blockers WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'watched_task_id', NEW.watched_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_update AFTER UPDATE ON blockers
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.request_id IS NEW.request_id AND OLD.watched_task_id IS NEW.watched_task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.body IS NEW.body AND OLD.relevant_files IS NEW.relevant_files AND OLD.outcome IS NEW.outcome AND OLD.resolved_at IS NEW.resolved_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'watched_task_id', NEW.watched_task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'relevant_files', NEW.relevant_files, 'outcome', NEW.outcome, 'resolved_at', NEW.resolved_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blockers_history_delete AFTER DELETE ON blockers WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blockers', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'request_id', OLD.request_id, 'watched_task_id', OLD.watched_task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'body', OLD.body, 'relevant_files', OLD.relevant_files, 'outcome', OLD.outcome, 'resolved_at', OLD.resolved_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tasks_before_delete BEFORE DELETE ON tasks
WHEN EXISTS (SELECT 1 FROM plans WHERE id = OLD.plan_id)
BEGIN
  DELETE FROM blocker_waits WHERE waiting_blocker_id IS NOT NULL
    AND blocker_id IN (SELECT id FROM blockers WHERE watched_task_id = OLD.id);
  INSERT INTO blockers (id, plan_id, slug, title, kind, created_at, updated_at)
  SELECT w.id, b.plan_id, 'external_' || w.id,
    (SELECT slug FROM plans WHERE id = OLD.plan_id) || ':' || OLD.slug || ' (deleted)', 'external',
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
-- +goose StatementBegin
CREATE TRIGGER plans_before_delete BEFORE DELETE ON plans BEGIN
  DELETE FROM blocker_waits WHERE waiting_blocker_id IS NOT NULL AND plan_id <> OLD.id
    AND blocker_id IN (SELECT b.id FROM blockers b JOIN tasks t ON t.id = b.watched_task_id WHERE t.plan_id = OLD.id);
  INSERT INTO blockers (id, plan_id, slug, title, kind, created_at, updated_at)
  SELECT w.id, b.plan_id, 'external_' || w.id, OLD.slug || ':' || t.slug || ' (deleted)', 'external',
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

DROP INDEX blockers_request_priority;
DROP INDEX requests_priority;
ALTER TABLE requests DROP COLUMN priority;
ALTER TABLE blockers DROP COLUMN priority;
ALTER TABLE plans DROP COLUMN priority;
