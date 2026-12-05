-- +goose Up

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
  created_at    TEXT NOT NULL      -- when it happened (RFC 3339, UTC)
);

-- Why: every start looks up the last action on one thing, and the page does for each task and question it shows. Without
-- it, each scans the whole log, which only grows.
CREATE INDEX runs_row ON runs (entity, row_id, id);

-- The last start on each thing that isn't finished. How long ago is too long is for the reader: a view with a clock
-- can't say "recent" and "a while ago" apart. Requests join it in the migration that adds them.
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
    ELSE 0 END;

-- +goose Down

DROP VIEW unfinished_runs;
DROP TABLE runs;
