-- +goose Up

-- When each plan was made, to the second: created_at is only the day its
-- **Created** line says. gad sets it once, when it inserts the plan, and it never changes. NULL: the plan was stored
-- before this column existed; the page then reads the time from its ID, a UUIDv7, when that's on its Created day.
ALTER TABLE plans ADD COLUMN inserted_at TEXT;  -- when gad inserted the row (RFC 3339, UTC); NULL for plans stored before it

-- The history triggers list every column, so they're made again with inserted_at.
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose Down

DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

ALTER TABLE plans DROP COLUMN inserted_at;
