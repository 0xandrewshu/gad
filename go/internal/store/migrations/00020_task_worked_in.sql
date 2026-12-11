-- +goose Up

-- Where a task was worked, recorded by someone after the fact. A task's worked_in is otherwise worked out from the history: the change that gave it its
-- status, and where that change was made. Work done before a plan reached gad, or on a machine that wasn't connected,
-- isn't in the history, and rewriting the history to say so would record changes that never happened. So it's stored
-- as itself, on the task, by gad tasks update, and is history like any other column: who recorded it and when shows in
-- gad changes list, and undo takes it back. A later change of the task's status clears both columns, since the new
-- status is then worked where gad sees it.
ALTER TABLE tasks ADD COLUMN worked_in_workspace_id TEXT REFERENCES workspaces(id);  -- the checkout the task was worked in (repo, directory, machine and branch), as recorded by gad tasks update; NULL when not recorded, and then worked_in comes from the history
ALTER TABLE tasks ADD COLUMN worked_in_at TEXT;  -- when that work was done (RFC 3339, UTC), as recorded with it; NULL when not recorded or not known
-- No index on worked_in_workspace_id: nothing looks a task up by it. A plan's workspaces read the plan's own tasks, by
-- the index on (plan_id, slug); and workspaces are never deleted, so no delete has to find the tasks that point at one.

-- tasks has history, so its triggers name the new columns (docs/guidelines/schema.md, Log tables). StageAllTasks and
-- RestoreTask in queries/changes.sql name them too. These are 00001's triggers with them after rank.
DROP TRIGGER tasks_history_insert;
DROP TRIGGER tasks_history_update;
DROP TRIGGER tasks_history_delete;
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

-- +goose Down
-- 00001's triggers again, without the columns. History recorded since keeps them in its rows; RestoreTask before this
-- migration doesn't read them.
DROP TRIGGER tasks_history_insert;
DROP TRIGGER tasks_history_update;
DROP TRIGGER tasks_history_delete;
ALTER TABLE tasks DROP COLUMN worked_in_at;
ALTER TABLE tasks DROP COLUMN worked_in_workspace_id;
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
