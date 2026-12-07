-- +goose Up

-- Free-form requests, variation 2: what variation 1 does for requests,
-- with fewer kinds of things.
--
-- - Only a blocker blocks. A blocker is a condition: a task to finish (kind task, watched_task_id), a question or an
--   action for the user, or something outside gad. blocker_waits says what waits on it: a task, or a question that
--   isn't the user's turn yet. Its far end is always a blocker. "2.1 waits on 1.3" is the blocker task_1.3, which
--   2.1 waits on; everything else in the plan that waits on 1.3 shares it.
-- - A request has blockers and artifacts (request_id beside a nullable plan_id), but no waits: its questions are open
--   or answered, and there is no Later group.
-- - Comments are on a blocker or a request. One on a task (none in the shared database) becomes a note in its plan's
--   Additional Notes, "Comment on task 1.2 (<who>, <day>)", about that task.
-- - Gone: the kind date and not_before (no rows), and blockers.task_id and blocking_task_id (the waits have them).
-- - request_tasks stays: a spin-off's tasks by ID, which carry-out maps to their numbers then, so a plan renumbered
--   since can't make it move another task. Its body names them too, for the user to read.
-- - A task blocker that someone resolved by hand (49 in the shared database) no longer holds its task up, so it
--   becomes no wait at all. Its outcome stays in the history.
--
-- Made again: blockers, blocker_waits, artifacts and comments; every row of them and of artifact_tasks is kept aside
-- first, as in 00009. A new row that has no ID of its own takes one from the row it comes from, with the last hex digit
-- moved on by one, as 00009 does: still a UUIDv7, sorting where that row does.

CREATE TEMP TABLE old_blockers AS SELECT * FROM blockers;
CREATE TEMP TABLE old_waits AS SELECT * FROM blocker_waits;
CREATE TEMP TABLE old_artifacts AS SELECT * FROM artifacts;
CREATE TEMP TABLE old_artifact_tasks AS SELECT * FROM artifact_tasks;
CREATE TEMP TABLE old_comments AS SELECT * FROM comments;

-- A spin-off's tasks were only in request_tasks: they go in its body too, after what it says, for the user to read
--. request_tasks keeps them by ID, for the check and carry-out.
UPDATE requests SET body = coalesce(nullif(rtrim(body, char(10)), '') || char(10, 10), '') || 'Tasks to spin off: ' || (
  SELECT group_concat(task_slug, ', ') FROM (SELECT task_slug FROM request_tasks t WHERE t.request_id = requests.id ORDER BY t.created_at, t.task_slug)
)
WHERE id IN (SELECT request_id FROM request_tasks);

DROP VIEW open_blockers;
DROP TRIGGER tasks_before_delete;
DROP TRIGGER plans_before_delete;
DROP TABLE comments;
DROP TABLE blocker_waits;
DROP TABLE blockers;
DROP TABLE artifacts;  -- deletes every row of artifact_tasks, which are put back below

-- Something that holds work up until it's met: a task finished, an answer or an action from the user, or something
-- outside gad. What waits on it is in blocker_waits.
CREATE TABLE blockers (
  id               TEXT PRIMARY KEY,  -- UUIDv7
  plan_id          TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan it's in; goes with the plan. NULL when it's a request's
  request_id       TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it's on; goes with the request. NULL when it's a plan's
  watched_task_id  TEXT REFERENCES tasks(id),  -- kind task: the task to finish, in any plan; open until it's completed or skipped. NULL otherwise. Deleting that task makes this blocker external (trigger tasks_before_delete)
  slug             TEXT NOT NULL,     -- a question or an action: its number, B1, B2 and so on within its plan or request, which never changes. Kind task: derived by gad from the task, "task_1.3", or "task_<plan>:1.3" in another plan. Kind external: "external_" and its number
  title            TEXT NOT NULL,     -- what it waits for, as markdown (one line); for a question, the question; "" for kind task
  kind             TEXT NOT NULL,     -- task, user_question (you pick an answer), user_action (only you can do it) or external (something outside gad); a request's is user_question or user_action (no CHECK: see guideline)
  body             TEXT,              -- a question or an action: the background, options and recommendation, or the steps to take, as markdown. NULL otherwise
  relevant_files   TEXT,              -- a question or an action: what to look at first, as markdown; NULL when there's nothing
  outcome          TEXT,              -- how it was resolved ("picked A"), as markdown; NULL while open or when resolved without one. On an open user_question: why you sent it back
  resolved_at      TEXT,              -- when someone resolved it (RFC 3339, UTC); NULL while not resolved by hand
  created_at       TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at       TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- A blocker is a plan's or a request's.
  CHECK ((plan_id IS NULL) <> (request_id IS NULL)),
  -- One blocker per slug within a plan. Its index (plan_id first) also serves listing a plan's blockers and the
  -- cascade from plans.
  UNIQUE (plan_id, slug),
  -- The same within a request. Its index also serves listing a request's blockers and the cascade from requests.
  UNIQUE (request_id, slug)
);

-- Why: one blocker per task to finish within a plan, so that whatever waits on 1.3 shares it. Its index (the task
-- first) also finds what a finished or deleted task held up.
CREATE UNIQUE INDEX blockers_watched_task_id ON blockers (watched_task_id, plan_id) WHERE watched_task_id IS NOT NULL;

-- One thing that waits on a blocker: a task, or a question or an action that isn't the user's turn yet.
CREATE TABLE blocker_waits (
  id                  TEXT PRIMARY KEY,  -- UUIDv7
  plan_id             TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan of what waits; goes with the plan
  task_id             TEXT REFERENCES tasks(id) ON DELETE CASCADE,     -- what waits, when it's a task. Goes with it
  waiting_blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- what waits, when it's a question or an action. Goes with it
  blocker_id          TEXT NOT NULL REFERENCES blockers(id) ON DELETE CASCADE,  -- what it waits on, in any plan. Goes with it: gad only deletes a question or an action that nothing waits on
  created_at          TEXT NOT NULL,     -- when the row was inserted (RFC 3339, UTC)
  updated_at          TEXT NOT NULL,     -- when the row's contents last changed (RFC 3339, UTC)
  -- What waits is a task or a blocker. Longer loops are refused in Go.
  CHECK ((task_id IS NULL) <> (waiting_blocker_id IS NULL)),
  CHECK (waiting_blocker_id IS NOT blocker_id)
);

-- Why: the same wait is there once. It also lists what a task or a blocker waits on.
CREATE UNIQUE INDEX blocker_waits_once ON blocker_waits (coalesce(task_id, waiting_blocker_id), blocker_id);
-- Why: list a plan's waits when it loads, and follow the cascade from plans.
CREATE INDEX blocker_waits_plan_id ON blocker_waits (plan_id);
-- Why: follow the cascades from tasks and blockers, and find what a blocker holds up.
CREATE INDEX blocker_waits_task_id ON blocker_waits (task_id);
CREATE INDEX blocker_waits_waiting_blocker_id ON blocker_waits (waiting_blocker_id);
CREATE INDEX blocker_waits_blocker_id ON blocker_waits (blocker_id);

-- A file or a web page that a plan or a request links to. A request's plans are in request_plans, not here.
CREATE TABLE artifacts (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan it belongs to; goes with the plan. NULL when it's a request's
  request_id  TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it belongs to; goes with the request. NULL when it's a plan's
  slug        TEXT NOT NULL,         -- its short link's label, as "<kind>-<number>": "note-1" shows as "Note 1". Given by gad, and not used again
  title       TEXT NOT NULL,         -- what it is, as markdown (one line): "Two worktrees pushing one plan"
  kind        TEXT NOT NULL,         -- log, mock, note, research, task_doc, todo_doc, or link for any other web page (no CHECK: see guideline)
  target      TEXT NOT NULL,         -- a file's path relative to the plan's file ("notes/2026-12-02-x.md"), never absolute; or an http(s) URL
  text        TEXT,                  -- a file's text, as markdown, kept in gad; NULL for a web page
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- An artifact is a plan's or a request's. Only a plan's is tied to tasks (artifact_tasks; checked in Go).
  CHECK ((plan_id IS NULL) <> (request_id IS NULL)),
  -- One artifact per label, and one label per file or page, within a plan. The first index (plan_id first) also
  -- serves listing a plan's artifacts and the cascade from plans.
  UNIQUE (plan_id, slug),
  UNIQUE (plan_id, target),
  -- The same two within a request; the first also serves listing a request's artifacts and the cascade.
  UNIQUE (request_id, slug),
  UNIQUE (request_id, target)
);

-- One comment on a blocker (a question's or an action's thread) or on a request (its Conversation), which may reply
-- to another comment.
CREATE TABLE comments (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,     -- the plan of the blocker it's on (checked in Go); goes with the plan. NULL on a request, or on a request's blocker
  blocker_id  TEXT REFERENCES blockers(id) ON DELETE CASCADE,  -- the blocker it's on. NULL on a request. Goes with the blocker
  request_id  TEXT REFERENCES requests(id) ON DELETE CASCADE,  -- the request it's on. NULL on a blocker. Goes with the request
  parent_id   TEXT REFERENCES comments(id) ON DELETE CASCADE,  -- the comment it replies to, on the same thing (checked in Go). NULL when it starts a thread. Goes with that comment
  kind        TEXT NOT NULL,         -- from the user: answer or send_back. From an agent: rewrite, review (of the answer in parent_id), raised or answer; on a request, check (something it looked at) or step (something gad changed). From either: comment. No CHECK: see guideline
  verdict     TEXT,                  -- kind review: fine or concern. Kind check: fine, or fix. NULL otherwise (no CHECK: see guideline)
  body        TEXT NOT NULL,         -- what it says, as markdown
  actor       TEXT NOT NULL,         -- who posted it, as in changes: agent, user, or another --actor. A label, not proof of identity
  agent       TEXT,                  -- the coding agent ("claude-code"); NULL when there was none
  session     TEXT,                  -- the session that wrote it; NULL when not known
  host        TEXT,                  -- the machine's hostname; NULL when not known
  repo        TEXT,                  -- the repo it was working in, as in plans.repo; NULL outside a git repo
  cwd         TEXT,                  -- the directory it was working in, home directory written as ~; NULL when not known
  started_at  TEXT,                  -- when the agent started on it (RFC 3339, UTC); NULL when gad didn't start it
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- A comment is on a blocker or a request, also when it's a reply. One on a request has no plan.
  CHECK ((blocker_id IS NULL) <> (request_id IS NULL)),
  CHECK (request_id IS NULL OR plan_id IS NULL)
);

-- Why: every load of the plan page reads a plan's comments, and deleting a plan finds them by plan_id.
CREATE INDEX comments_plan_id ON comments (plan_id);
-- Why: deleting a blocker cascades to its comments, and the Blockers tab reads each question's thread.
CREATE INDEX comments_blocker_id ON comments (blocker_id);
-- Why: deleting a comment cascades to its replies by parent_id.
CREATE INDEX comments_parent_id ON comments (parent_id);
-- Why: the request page reads a request's comments, and deleting a request cascades to them.
CREATE INDEX comments_request_id ON comments (request_id);

-- Questions, actions and external blockers keep their rows. A date blocker (none in the shared database) becomes
-- external, with its day in its title.
INSERT INTO blockers (id, plan_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at)
SELECT id, plan_id, slug, iif(kind = 'date', 'Not before ' || not_before, title), iif(kind = 'date', 'external', kind),
  body, relevant_files, outcome, resolved_at, created_at, updated_at
FROM old_blockers WHERE kind <> 'task';

-- One task blocker per plan and task to finish. It takes the ID of the oldest row it comes from: a task blocker that
-- holds something up, or else a question's wait on that task (with its last digit moved on).
CREATE TEMP TABLE watched AS
SELECT plan_id, watched_task_id, min(id) AS id, min(created_at) AS created_at, max(updated_at) AS updated_at FROM (
  SELECT plan_id, blocking_task_id AS watched_task_id, id, created_at, updated_at
  FROM old_blockers WHERE kind = 'task' AND resolved_at IS NULL
  UNION ALL
  SELECT plan_id, blocking_task_id,
    substr(id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(id, 36, 1)), 1), created_at, updated_at
  FROM old_waits WHERE blocking_task_id IS NOT NULL
) GROUP BY plan_id, watched_task_id;
INSERT INTO blockers (id, plan_id, watched_task_id, slug, title, kind, created_at, updated_at)
SELECT w.id, w.plan_id, w.watched_task_id,
  'task_' || iif(t.plan_id = w.plan_id, t.slug, p.slug || ':' || t.slug), '', 'task', w.created_at, w.updated_at
FROM watched w JOIN tasks t ON t.id = w.watched_task_id JOIN plans p ON p.id = t.plan_id;

-- Each task blocker that holds a task up becomes that task's wait, under its own ID.
INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, created_at, updated_at)
SELECT b.id, b.plan_id, b.task_id, w.id, b.created_at, b.updated_at
FROM old_blockers b JOIN watched w ON w.plan_id = b.plan_id AND w.watched_task_id = b.blocking_task_id
WHERE b.kind = 'task' AND b.resolved_at IS NULL;
-- An external or date blocker held its task up itself; now it's a wait, with an ID made from the blocker's.
INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, created_at, updated_at)
SELECT substr(id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(id, 36, 1)), 1), plan_id, task_id, id, created_at, updated_at
FROM old_blockers WHERE kind IN ('external', 'date') AND task_id IS NOT NULL;
-- The waits that were already rows keep them. One on a task now waits on that task's blocker.
INSERT INTO blocker_waits (id, plan_id, task_id, waiting_blocker_id, blocker_id, created_at, updated_at)
SELECT o.id, o.plan_id, o.task_id, o.blocker_id, coalesce(o.blocking_blocker_id, w.id), o.created_at, o.updated_at
FROM old_waits o LEFT JOIN watched w ON w.plan_id = o.plan_id AND w.watched_task_id = o.blocking_task_id;

INSERT INTO artifacts (id, plan_id, slug, title, kind, target, text, created_at, updated_at)
SELECT id, plan_id, slug, title, kind, target, text, created_at, updated_at FROM old_artifacts;
INSERT INTO artifact_tasks SELECT * FROM old_artifact_tasks;
-- None is on a task: questions stopped being tasks in 00010. A reply on a blocker to a comment on a task, whose
-- parent becomes a note below, starts a thread on its blocker instead.
INSERT INTO comments (id, plan_id, blocker_id, request_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at)
SELECT id, plan_id, blocker_id, request_id,
  iif(parent_id IN (SELECT p.id FROM old_comments p WHERE p.task_id IS NOT NULL), NULL, parent_id),
  kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at
FROM old_comments WHERE task_id IS NULL ORDER BY created_at, id;
-- A comment on a task has no place in comments now: it becomes a note in its plan's Additional Notes, about that task,
-- after the notes there. The slug is gad's to derive at the next save; until then it's unique by the ID.
-- They join no history: the triggers' pending rows are cleared, as for rows that predate it.
INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at)
SELECT c.id, t.plan_id, t.id, 'additional_' || c.id,
  'Comment on task ' || t.slug || ' (' || c.actor || ', ' || substr(c.created_at, 1, 10) || ')',
  'additional', c.body,
  coalesce((SELECT max(n.rank) FROM notes n WHERE n.plan_id = t.plan_id AND n.kind = 'additional'), 'a')
    || 'z' || printf('%06d', row_number() OVER (PARTITION BY t.plan_id ORDER BY c.created_at, c.id)),
  c.created_at, c.updated_at
FROM old_comments c JOIN tasks t ON t.id = c.task_id;
DELETE FROM change_pending WHERE entity = 'notes' AND row_id IN (SELECT id FROM old_comments WHERE task_id IS NOT NULL);

-- A request's issue comments become its questions, as in variation 1.
INSERT INTO blockers (id, request_id, slug, title, kind, body, outcome, resolved_at, created_at, updated_at)
SELECT c.id, c.request_id,
  'B' || row_number() OVER (PARTITION BY c.request_id ORDER BY c.created_at, c.id),
  trim(replace(substr(c.body, 1, instr(c.body || char(10), char(10)) - 1), '**', '')),
  'user_question',
  nullif(trim(substr(c.body, instr(c.body || char(10), char(10)) + 1)), ''),
  coalesce(a.body, CASE WHEN r.finished_at IS NOT NULL THEN 'The request ended (' || r.status || ') before an answer.' END),
  coalesce(a.created_at, r.finished_at),
  c.created_at, c.updated_at
FROM comments c
JOIN requests r ON r.id = c.request_id
LEFT JOIN comments a ON a.id = (SELECT min(x.id) FROM comments x WHERE x.parent_id = c.id AND x.kind = 'answer')
WHERE c.kind = 'issue' AND c.parent_id IS NULL;
-- What was said on an issue is said on its question: the replies to it, and theirs.
CREATE TEMP TABLE issue_threads AS
WITH RECURSIVE down(id, root) AS (
  SELECT c.id, c.parent_id FROM comments c JOIN comments i ON i.id = c.parent_id
  WHERE i.kind = 'issue' AND i.request_id IS NOT NULL AND i.parent_id IS NULL
  UNION
  SELECT c.id, d.root FROM comments c JOIN down d ON c.parent_id = d.id
) SELECT * FROM down;
UPDATE comments SET
  blocker_id = (SELECT t.root FROM issue_threads t WHERE t.id = comments.id),
  request_id = NULL,
  parent_id = iif(parent_id = (SELECT t.root FROM issue_threads t WHERE t.id = comments.id), NULL, parent_id)
WHERE id IN (SELECT id FROM issue_threads);
DELETE FROM comments WHERE kind = 'issue' AND request_id IS NOT NULL;

-- A blocker is open by its own rule: a task blocker until its task is completed or skipped, any other until resolved.
-- One row for each task that waits on it, or one with task_id NULL when none does. A blocker that waits is still
-- open; whether it's the user's turn is for Go, as before.
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));

-- Deleting a task or a plan: as before, a task blocker on it becomes external, titled with its name, so that what
-- waited on it still waits, now on the user. Each task that waited on it gets an external blocker of its own, as when
-- each had its own row: one task's wait keeps the blocker, and each other one becomes a blocker under the wait's ID,
-- which the document shows it by, so that resolving one doesn't resolve the others. A question's wait on the task goes,
-- as the cascade did before: the document can't show a question's wait on something outside gad. A blocker that only
-- questions waited on goes with them.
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

-- History, as before: every column, and none for a request's rows, which have no plan. History is kept by plan.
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
CREATE TRIGGER blocker_waits_history_insert AFTER INSERT ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'waiting_blocker_id', NEW.waiting_blocker_id, 'blocker_id', NEW.blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_update AFTER UPDATE ON blocker_waits
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.waiting_blocker_id IS NEW.waiting_blocker_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'waiting_blocker_id', NEW.waiting_blocker_id, 'blocker_id', NEW.blocker_id, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER blocker_waits_history_delete AFTER DELETE ON blocker_waits BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('blocker_waits', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'waiting_blocker_id', OLD.waiting_blocker_id, 'blocker_id', OLD.blocker_id, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_insert AFTER INSERT ON artifacts WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_update AFTER UPDATE ON artifacts
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.request_id IS NEW.request_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.target IS NEW.target AND OLD.text IS NEW.text AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'request_id', NEW.request_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'target', NEW.target, 'text', NEW.text, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER artifacts_history_delete AFTER DELETE ON artifacts WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('artifacts', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'request_id', OLD.request_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'target', OLD.target, 'text', OLD.text, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.request_id IS NEW.request_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'blocker_id', OLD.blocker_id, 'request_id', OLD.request_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

ALTER TABLE requests ADD COLUMN action TEXT;  -- the user's words from the form's Action field: "Update", "New plan"; NULL when left empty. Kind general is a new value of requests.kind, which needs no change here

-- No history is rewritten (decided 2026-12-06): it's cleared, and gad records a fresh baseline at its next write. That
-- loses the Activity page before this, undo of anything before it, and what the requests before it changed.
DELETE FROM change_pending;
DELETE FROM change_items;
DELETE FROM changes;
DROP TABLE old_blockers;
DROP TABLE old_waits;
DROP TABLE old_artifacts;
DROP TABLE old_artifact_tasks;
DROP TABLE old_comments;
DROP TABLE watched;
DROP TABLE issue_threads;

-- +goose Down

-- The 00013 tables again. A wait of a task on a task blocker or an external one becomes a blocker row of that task, under
-- the wait's ID (an external blocker's own ID when the wait's is made from it), and the shared task blockers go. A
-- question's wait on a task blocker becomes a wait on its task. A request's blockers become its issue comments again; its
-- artifacts are lost. request_tasks is kept as it is. The history of these tables is cleared.

CREATE TEMP TABLE old_blockers AS SELECT * FROM blockers;
CREATE TEMP TABLE old_waits AS SELECT * FROM blocker_waits;
CREATE TEMP TABLE old_artifacts AS SELECT * FROM artifacts;
CREATE TEMP TABLE old_artifact_tasks AS SELECT * FROM artifact_tasks;
CREATE TEMP TABLE old_comments AS SELECT * FROM comments;

DROP VIEW open_blockers;
DROP TRIGGER tasks_before_delete;
DROP TRIGGER plans_before_delete;
DROP TABLE comments;
DROP TABLE blocker_waits;
DROP TABLE blockers;
DROP TABLE artifacts;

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
-- Why: list a task's blockers, and follow the cascade from tasks.
CREATE INDEX blockers_task_id ON blockers (task_id);
-- Why: find what a task holds up when it's finished or deleted.
CREATE INDEX blockers_blocking_task_id ON blockers (blocking_task_id);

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

CREATE TABLE artifacts (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  slug        TEXT NOT NULL,         -- its short link's label, as "<kind>-<number>": "note-1" shows as "Note 1". Given by gad, and not used again; only a clash between two branches changes the number
  title       TEXT NOT NULL,         -- what it is, as markdown (one line): "Two worktrees pushing one plan"
  kind        TEXT NOT NULL,         -- log, mock, note, research, task_doc, todo_doc, or link for any other web page (no CHECK: see guideline)
  target      TEXT NOT NULL,         -- a file's path relative to the plan's file ("notes/2026-12-02-x.md"), never absolute; or an http(s) URL
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  text        TEXT,                  -- a file's text (UTF-8, at most 1 MB, checked in Go); NULL for a web page, or a file gad has no text of
  -- One artifact per label within a plan. Its index (plan_id first) also serves listing a plan's
  -- artifacts and the cascade from plans.
  UNIQUE (plan_id, slug),
  -- One label per file or page within a plan, so "Note 1" and "Note 2" are never the same file.
  UNIQUE (plan_id, target)
);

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

-- A plan's questions and actions keep their rows.
INSERT INTO blockers (id, plan_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at)
SELECT id, plan_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at
FROM old_blockers WHERE plan_id IS NOT NULL AND kind IN ('user_question', 'user_action');
-- Each task's wait on a task blocker or an external one is a blocker of that task again.
INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, outcome, resolved_at, created_at, updated_at)
SELECT
  iif(b.kind = 'external' AND w.id = substr(b.id, 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(b.id, 36, 1)), 1), b.id, w.id),
  w.plan_id, w.task_id, b.watched_task_id, b.kind || '_' || w.id, b.title, b.kind, b.outcome, b.resolved_at,
  iif(b.kind = 'external', b.created_at, w.created_at), max(w.updated_at, b.updated_at)
FROM old_waits w JOIN old_blockers b ON b.id = w.blocker_id
WHERE w.task_id IS NOT NULL AND b.kind IN ('task', 'external');
-- The other waits: on a question or an action, or a question's on a task.
INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, blocking_task_id, blocking_blocker_id, created_at, updated_at)
SELECT w.id, w.plan_id, w.task_id, w.waiting_blocker_id, iif(b.kind = 'task', b.watched_task_id, NULL), iif(b.kind = 'task', NULL, b.id), w.created_at, w.updated_at
FROM old_waits w JOIN old_blockers b ON b.id = w.blocker_id
WHERE (b.kind IN ('user_question', 'user_action') AND b.plan_id IS NOT NULL)
   OR (b.kind = 'task' AND w.waiting_blocker_id IS NOT NULL AND b.watched_task_id IS NOT NULL);

INSERT INTO artifacts (id, plan_id, slug, title, kind, target, text, created_at, updated_at)
SELECT id, plan_id, slug, title, kind, target, text, created_at, updated_at FROM old_artifacts WHERE plan_id IS NOT NULL;
INSERT INTO artifact_tasks SELECT * FROM old_artifact_tasks;

-- A request's questions become its issue comments, and what was said on them replies to those.
INSERT INTO comments (id, request_id, kind, body, actor, created_at, updated_at)
SELECT id, request_id, 'issue', '**' || title || '**' || coalesce(char(10) || char(10) || body, ''), 'agent', created_at, updated_at
FROM old_blockers WHERE request_id IS NOT NULL;
INSERT INTO comments (id, plan_id, blocker_id, request_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, started_at, created_at, updated_at)
SELECT c.id, c.plan_id, iif(b.request_id IS NULL, c.blocker_id, NULL), coalesce(c.request_id, b.request_id),
  coalesce(c.parent_id, iif(b.request_id IS NULL, NULL, b.id)),
  c.kind, c.verdict, c.body, c.actor, c.agent, c.session, c.host, c.repo, c.cwd, c.started_at, c.created_at, c.updated_at
FROM old_comments c LEFT JOIN old_blockers b ON b.id = c.blocker_id
WHERE c.blocker_id IS NULL OR b.request_id IS NOT NULL OR c.blocker_id IN (SELECT id FROM blockers)
ORDER BY c.created_at, c.id;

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
-- +goose StatementBegin
CREATE TRIGGER plans_before_delete BEFORE DELETE ON plans BEGIN
  UPDATE blockers SET
    kind = 'external',
    title = OLD.slug || ':' || (SELECT slug FROM tasks WHERE id = blockers.blocking_task_id) || ' (deleted)',
    blocking_task_id = NULL,
    updated_at = strftime('%Y-%m-%dT%H:%M:%f000Z', 'now')
  WHERE plan_id <> OLD.id
    AND blocking_task_id IN (SELECT id FROM tasks WHERE plan_id = OLD.id);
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

CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, coalesce(b.task_id, w.task_id) AS task_id, b.blocking_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.not_before, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.blocking_task_id
LEFT JOIN blocker_waits w ON w.blocking_blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'))
  AND (b.kind <> 'date' OR b.not_before IS NULL OR b.not_before > date('now', 'localtime'));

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

-- After blockers is back: unfinished_runs reads it, and SQLite checks every view when a column goes.
ALTER TABLE requests DROP COLUMN action;

-- The history of the four tables is in their new shape: it goes, and changes left with nothing go too. The other tables'
-- history stays, so that the migrations before this one can still be checked against it.
DELETE FROM change_pending WHERE entity IN ('blockers', 'blocker_waits', 'artifacts', 'comments');
DELETE FROM change_items WHERE entity IN ('blockers', 'blocker_waits', 'artifacts', 'comments');
UPDATE changes SET undone_by = NULL WHERE undone_by NOT IN (SELECT change_id FROM change_items);
DELETE FROM changes WHERE id NOT IN (SELECT change_id FROM change_items);
DROP TABLE old_blockers;
DROP TABLE old_waits;
DROP TABLE old_artifacts;
DROP TABLE old_artifact_tasks;
DROP TABLE old_comments;
