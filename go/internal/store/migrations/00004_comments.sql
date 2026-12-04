-- +goose Up

-- Comments: what the user and agents write to each other on a question or
-- another blocker: an answer, an agent's review of it, the next answer. They show on the plan page of `gad serve`
-- and in `gad comments`, and never in the plan's markdown. Not to be confused with tasks.comments, the Brief
-- comments cell, which for a decision holds the user's current answer. That cell is what counts, and what the
-- markdown shows. The rows here are how it came about.
--
-- Exception to docs/guidelines/schema.md: no slug or title. Nothing names a comment but its ID, and created_at
-- puts them in order.

-- One comment on a task or a blocker, which may reply to another comment.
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

-- History: copy each row write into change_pending, as for the other tables.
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

-- +goose Down

-- Dropping the table drops its triggers and indexes. History keeps the rows' past versions.
DROP TABLE comments;
