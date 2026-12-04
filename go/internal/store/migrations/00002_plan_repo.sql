-- +goose Up

-- Where each plan was first stored, so that one database can hold every repo's plans and still say
-- which are whose. gad sets them once, and they never change: they say where the plan started, not where
-- it's worked on now. NULL: the plan was stored before these columns existed, or outside a git repo.
ALTER TABLE plans ADD COLUMN repo TEXT;      -- the repo: its origin remote as host/owner/name ("github.com/acme/shop"), else the main checkout's folder name
ALTER TABLE plans ADD COLUMN branch TEXT;    -- the branch checked out; NULL on a detached HEAD
ALTER TABLE plans ADD COLUMN worktree TEXT;  -- the checkout's root, home directory written as ~ ("~/code/shop-search")

-- The history triggers list every column, so they're made again with the new ones.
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

-- +goose Down

DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
ALTER TABLE plans DROP COLUMN worktree;
ALTER TABLE plans DROP COLUMN branch;
ALTER TABLE plans DROP COLUMN repo;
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
