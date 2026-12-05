-- +goose Up

-- Requests : the user asks to close, archive, combine or spin off plans. An agent that can only read
-- checks it and proposes the changes, and gad makes them. What it can't settle is an issue: a comment on the request,
-- which the user answers.
--
-- Requests outlive the plans they were about, so nothing here goes with a plan. They have no history: a request's comments
-- say what happened, and changes.request_id says what gad changed for it.
--
-- Exceptions to docs/guidelines/schema.md: request_plans and request_tasks have no slug or title of their own. They
-- tie a request to a plan or task, and keep what that was called.

-- One thing the user, or an agent, asked for.
CREATE TABLE requests (
  id            TEXT PRIMARY KEY,      -- UUIDv7
  undo_of_id    TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- kind undo: the request to undo; goes with it. NULL otherwise
  slug          TEXT NOT NULL UNIQUE,  -- its number, from 1 ("12"); UNIQUE: `gad requests get 12` finds one
  title         TEXT NOT NULL,         -- what it asks, in one line: "Close 2026-12-01-github-actions-ci"
  kind          TEXT NOT NULL,         -- close, archive, combine, spin_off or undo (no CHECK: see guideline)
  status        TEXT NOT NULL,         -- queued, checking, waiting (an issue has no answer yet), done, checked (done with a request that only checks), failed or cancelled (no CHECK: see guideline)
  body          TEXT,                  -- what the user wrote with it, as markdown; NULL when nothing
  check_only    INTEGER NOT NULL DEFAULT 0,  -- 1 to stop after the check and only show what would change; else 0
  new_title     TEXT,                  -- kind combine or spin_off: the new plan's title; NULL when the agent may name it
  proposal      TEXT,                  -- the changes the last check proposed, as JSON that gad checks before it makes them; NULL before the first check
  error         TEXT,                  -- status failed: what went wrong, for the user; NULL otherwise
  actor         TEXT NOT NULL,         -- who asked, as in changes: user, agent, or another --actor
  session       TEXT,                  -- the session that asked, as in changes; NULL when not known
  check_session TEXT,                  -- the session of the agent that last checked it, to read or resume; NULL before the first check
  finished_at   TEXT,                  -- when it became done, checked, failed or cancelled (RFC 3339, UTC); NULL while open
  created_at    TEXT NOT NULL,         -- when it was asked (RFC 3339, UTC)
  updated_at    TEXT NOT NULL          -- when the row's contents last changed (RFC 3339, UTC)
);

-- Why: undo looks for an earlier undo of the same request, and deleting a request cascades to its undo. Without it, both scan every request.
CREATE INDEX requests_undo_of_id ON requests (undo_of_id);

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

-- The request a change was made for. Not a foreign key, as elsewhere in history.
ALTER TABLE changes ADD COLUMN request_id TEXT;  -- NULL for a change that no request made

-- Why: the Requests page shows what was changed for a request, and undo puts it back. Without it, both scan every change. Few changes have a request, and only those are in it.
CREATE INDEX changes_request_id ON changes (request_id) WHERE request_id IS NOT NULL;

-- Comments can be on a request too. SQLite can't change a CHECK or a NOT NULL, so the table is made again. The old one is
-- renamed first: its replies then point at the renamed table. With a new table that's renamed at the end, dropping the old
-- one would delete every reply in the new one (ON DELETE CASCADE of parent_id).
DROP TRIGGER comments_history_insert;
DROP TRIGGER comments_history_update;
DROP TRIGGER comments_history_delete;
DROP INDEX comments_plan_id;
DROP INDEX comments_task_id;
DROP INDEX comments_blocker_id;
DROP INDEX comments_parent_id;
ALTER TABLE comments RENAME TO comments_old;

-- One comment on a task, a blocker or a request, which may reply to another comment.
CREATE TABLE comments (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan of what it's on (checked in Go); goes with the plan. NULL on a request, which can be about several plans and outlives them
  task_id     TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- the task it's on; a question for the user is a task, of kind decision. NULL when it's on something else. Goes with the task
  blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- the blocker it's on, for one with no question: kind user, date or external. NULL when it's on something else. Goes with the blocker
  request_id  TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it's on. NULL when it's on something else. Goes with the request
  parent_id   TEXT REFERENCES comments(id) ON DELETE CASCADE,  -- the comment it replies to, in the same plan or request (checked in Go): an agent's review replies to the answer it's about. NULL when it starts a thread. Goes with that comment
  kind        TEXT NOT NULL,         -- from the user: answer (what they decided) or send_back (what they want clarified or changed). From an agent: rewrite (a question was rewritten, and this says how), review (of the answer in parent_id), raised (on a new question: the review in parent_id filed it) or answer (to a question the user asked). On a request, from an agent: check (something it looked at), issue (a question for the user, in the format of a decision's design; open until an answer replies to it) or step (something gad changed). From either: comment. No CHECK: see guideline
  verdict     TEXT,                  -- kind review: fine or concern. Kind check: fine, or fix when the agent can settle it. NULL otherwise (no CHECK: see guideline)
  body        TEXT NOT NULL,         -- what it says, as markdown
  actor       TEXT NOT NULL,         -- who posted it, as in changes: agent, user, or another --actor. A label, not proof of identity
  agent       TEXT,                  -- the coding agent ("claude-code"); NULL when there was none
  session     TEXT,                  -- the session that wrote it: for a run that gad started, the run's own and not gad serve's; NULL when not known
  host        TEXT,                  -- the machine's hostname; NULL when not known
  repo        TEXT,                  -- the repo it was working in, as in plans.repo ("github.com/acme/shop"); NULL outside a git repo
  cwd         TEXT,                  -- the directory it was working in, home directory written as ~ ("~/code/shop"); NULL when not known
  started_at  TEXT,                  -- when the agent started on it (RFC 3339, UTC), so that created_at says how long it took; NULL when gad didn't start it
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- A comment is on exactly one thing, also when it's a reply.
  CHECK ((task_id IS NOT NULL) + (blocker_id IS NOT NULL) + (request_id IS NOT NULL) = 1),
  -- Only a comment on a request has no plan.
  CHECK ((plan_id IS NULL) = (request_id IS NOT NULL))
);

-- Oldest first, so that a comment is there before its replies.
INSERT INTO comments (id, plan_id, task_id, blocker_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at)
SELECT id, plan_id, task_id, blocker_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at
FROM comments_old ORDER BY created_at, id;
DROP TABLE comments_old;

-- Why: every load of the plan page reads a plan's comments, and deleting a plan finds them by plan_id. Without
-- it, both scan every plan's comments.
CREATE INDEX comments_plan_id ON comments (plan_id);

-- Why: deleting a task cascades to its comments by task_id. Without it, every task delete scans every comment.
CREATE INDEX comments_task_id ON comments (task_id);

-- Why: deleting a blocker cascades the same way, and a push deletes one for each row taken out of ## Blockers.
CREATE INDEX comments_blocker_id ON comments (blocker_id);

-- Why: deleting a comment cascades to its replies by parent_id, and deleting a plan or a task deletes many.
-- Without it, each of those scans every comment.
CREATE INDEX comments_parent_id ON comments (parent_id);

-- Why: the Requests page reads a request's comments, and deleting a request cascades to them. Without it, both scan every comment.
CREATE INDEX comments_request_id ON comments (request_id);

-- History: as before, but not for comments on a request. History is kept by plan, and they have none. request_id is always NULL
-- in the rows it does keep, and is there so that every column is (docs/guidelines/schema.md, Log tables).
-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.request_id IS NEW.request_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocker_id', OLD.blocker_id, 'request_id', OLD.request_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- The last start on each thing that isn't finished, now with requests.
DROP VIEW unfinished_runs;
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
    -- A request, until it's finished: done, checked, failed or cancelled.
    WHEN 'requests' THEN EXISTS (SELECT 1 FROM requests r WHERE r.id = a.row_id AND r.finished_at IS NULL)
    ELSE 0 END;

-- +goose Down

DROP VIEW unfinished_runs;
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

-- Comments on requests are lost, as the requests are.
DROP INDEX comments_request_id;
DROP TRIGGER comments_history_insert;
DROP TRIGGER comments_history_update;
DROP TRIGGER comments_history_delete;
DROP INDEX comments_plan_id;
DROP INDEX comments_task_id;
DROP INDEX comments_blocker_id;
DROP INDEX comments_parent_id;
ALTER TABLE comments RENAME TO comments_old;
CREATE TABLE comments (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan of what it's on (checked in Go); goes with the plan
  task_id     TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- the task it's on; a question for the user is a task, of kind decision. NULL when it's on a blocker. Goes with the task
  blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- the blocker it's on, for one with no question: kind user, date or external. NULL when it's on a task. Goes with the blocker
  parent_id   TEXT REFERENCES comments(id) ON DELETE CASCADE,  -- the comment it replies to, in the same plan (checked in Go): an agent's review replies to the answer it's about. NULL when it starts a thread. Goes with that comment
  kind        TEXT NOT NULL,         -- from the user: answer (what they decided) or send_back (what they want clarified or changed). From an agent: rewrite (a question was rewritten, and this says how), review (of the answer in parent_id), raised (on a new question: the review in parent_id filed it) or answer (to a question the user asked). From either: comment. No CHECK: see guideline
  verdict     TEXT,                  -- kind review: fine or concern (no CHECK: see guideline). NULL otherwise
  body        TEXT NOT NULL,         -- what it says, as markdown
  actor       TEXT NOT NULL,         -- who posted it, as in changes: agent, user, or another --actor. A label, not proof of identity
  agent       TEXT,                  -- the coding agent ("claude-code"); NULL when there was none
  session     TEXT,                  -- the session that wrote it: for a run that gad started, the run's own and not gad serve's; NULL when not known
  host        TEXT,                  -- the machine's hostname; NULL when not known
  repo        TEXT,                  -- the repo it was working in, as in plans.repo ("github.com/acme/shop"); NULL outside a git repo
  cwd         TEXT,                  -- the directory it was working in, home directory written as ~ ("~/code/shop"); NULL when not known
  started_at  TEXT,                  -- when the agent started on it (RFC 3339, UTC), so that created_at says how long it took; NULL when gad didn't start it
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- A comment is on exactly one thing, also when it's a reply.
  CHECK ((task_id IS NULL) <> (blocker_id IS NULL))
);
INSERT INTO comments (id, plan_id, task_id, blocker_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at)
SELECT id, plan_id, task_id, blocker_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at
FROM comments_old WHERE request_id IS NULL ORDER BY created_at, id;
DROP TABLE comments_old;
CREATE INDEX comments_plan_id ON comments (plan_id);

CREATE INDEX comments_task_id ON comments (task_id);

CREATE INDEX comments_blocker_id ON comments (blocker_id);

CREATE INDEX comments_parent_id ON comments (parent_id);
-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'blocker_id', NEW.blocker_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'blocker_id', OLD.blocker_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
DROP INDEX changes_request_id;
ALTER TABLE changes DROP COLUMN request_id;
DROP TABLE request_tasks;
DROP TABLE request_plans;
DROP TABLE requests;
