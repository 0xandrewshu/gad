-- +goose Up

-- A plan's files are kept in the database, with no copy in a plans repo. Each
-- artifact row has its own text, so history, undo and a plan's copy treat it as any other field.
ALTER TABLE artifacts ADD COLUMN text TEXT;  -- a file's text (UTF-8, at most 1 MB, checked in Go); NULL for a web page, or a file gad has no text of

-- The history triggers list the columns, so they're made again with text.
DROP TRIGGER artifacts_history_insert;
DROP TRIGGER artifacts_history_update;
DROP TRIGGER artifacts_history_delete;

-- +goose StatementBegin
CREATE TRIGGER artifacts_history_insert AFTER INSERT ON artifacts BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_update AFTER UPDATE ON artifacts
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.target IS NEW.target AND OLD.text IS NEW.text AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_delete AFTER DELETE ON artifacts BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'target', OLD.target, 'text', OLD.text, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose Down

DROP TRIGGER artifacts_history_insert;
DROP TRIGGER artifacts_history_update;
DROP TRIGGER artifacts_history_delete;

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

ALTER TABLE artifacts DROP COLUMN text;
