-- +goose Up

-- A question for the user is a blocker of kind user_question, like an action, and the Task List has only work
-- It was a task of
-- kind decision. Each keeps its ID and its number. plan.ConvertDecisions does the same to a file from before this.
--
-- No table changes. The comments on tasks.kind, comments.task_id and comments.blocker_id still say "decision" and "user":
-- changing those means replacing both tables, which the next migration that has to can do.

CREATE TEMP TABLE old_pending AS SELECT coalesce(max(seq), 0) AS seq FROM change_pending;

-- Every decision there is, and every deleted one that the history still has.
CREATE TEMP TABLE decisions AS
  SELECT id FROM tasks WHERE kind = 'decision'
  UNION
  SELECT row_id FROM change_items
  WHERE entity = 'tasks' AND json_extract(row, '$.kind') = 'decision' AND row_id NOT IN (SELECT id FROM tasks);
CREATE UNIQUE INDEX temp.decisions_id ON decisions (id);

-- Each as it is now (item is NULL), and as it was after each change.
CREATE TEMP TABLE old AS
  SELECT NULL AS item, id, plan_id, slug, title, status, comments, design, relevant_files, unknowns, verification, created_at, updated_at
  FROM tasks WHERE kind = 'decision'
  UNION ALL
  SELECT id, row_id, plan_id, json_extract(row, '$.slug'), json_extract(row, '$.title'), json_extract(row, '$.status'), json_extract(row, '$.comments'),
    json_extract(row, '$.design'), json_extract(row, '$.relevant_files'), json_extract(row, '$.unknowns'), json_extract(row, '$.verification'),
    json_extract(row, '$.created_at'), json_extract(row, '$.updated_at')
  FROM change_items WHERE entity = 'tasks' AND row_id IN (SELECT id FROM decisions);
UPDATE old SET comments = nullif(trim(comments), '');

-- One that asks nothing is something to do. It has no question mark and no options, and was never sent back.
CREATE TEMP TABLE asks AS
  SELECT DISTINCT id FROM old WHERE title LIKE '%?'
    OR instr(char(10) || design, char(10) || '- A:') OR instr(char(10) || design, char(10) || '- **A:') OR instr(char(10) || design, char(10) || '- **A**:')
    OR instr(char(10) || design, char(10) || '- Approve:') OR instr(char(10) || design, char(10) || '- **Approve:') OR instr(char(10) || design, char(10) || '- **Approve**:')
    OR instr(char(10) || design, char(10) || '- Request changes:')
    OR (status NOT IN ('completed', 'skipped') AND (comments LIKE 'Clarify:%' OR comments LIKE 'Request changes:%'));

-- A day or something outside the plan that one waits for goes in its text: a question waits on tasks and blockers.
CREATE TEMP TABLE more AS
  SELECT task_id AS id, group_concat(char(10, 10) || 'Waits for: ' || coalesce(not_before, title), '') AS text
  FROM blockers WHERE task_id IN (SELECT id FROM decisions) AND kind IN ('date', 'external') AND resolved_at IS NULL GROUP BY task_id;

-- The artifacts tied to one become links in its relevant files.
CREATE TEMP TABLE files AS
  SELECT x.task_id AS id, a.target, '- [' || a.title || '](' || a.target || ')' AS line
  FROM artifact_tasks x JOIN artifacts a ON a.id = x.artifact_id WHERE x.task_id IN (SELECT id FROM decisions) ORDER BY a.target;

CREATE TEMP TABLE new AS
  SELECT o.item, o.id, o.plan_id, o.slug, o.title,
    iif(o.id IN (SELECT id FROM asks), 'user_question', 'user_action') AS kind,
    nullif(trim(coalesce(o.design, '') || coalesce(char(10, 10) || o.unknowns, '') || coalesce(char(10, 10) || o.verification, '')
      -- What's said on an open one is no answer.
      || iif(o.status NOT IN ('completed', 'skipped') AND o.comments NOT LIKE 'Clarify:%' AND o.comments NOT LIKE 'Request changes:%', char(10, 10) || o.comments, '')
      || coalesce((SELECT m.text FROM more m WHERE m.id = o.id), ''), char(10)), '') AS body,
    nullif(trim(coalesce(o.relevant_files, '') || coalesce((SELECT group_concat(char(10) || f.line, '') FROM files f
      WHERE f.id = o.id AND NOT instr(coalesce(o.relevant_files, ''), f.target)), ''), char(10)), '') AS relevant_files,
    CASE WHEN o.status = 'skipped' THEN trim('Dropped: ' || coalesce(o.comments, ''))
      WHEN o.status = 'completed' OR o.comments LIKE 'Clarify:%' OR o.comments LIKE 'Request changes:%' THEN o.comments END AS outcome,
    CASE WHEN o.status IN ('completed', 'skipped') THEN coalesce(
      (SELECT max(c.created_at) FROM comments c WHERE c.task_id = o.id AND c.kind = 'answer' AND c.parent_id IS NULL), o.updated_at) END AS resolved_at,
    o.created_at, o.updated_at
  FROM old o;
INSERT INTO blockers (id, plan_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at)
  SELECT id, plan_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at FROM new WHERE item IS NULL;

-- What waited on one, and what one waited on. A wait has no state, so one that was resolved by hand goes if it would
-- hold something up again.
INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, blocking_task_id, blocking_blocker_id, created_at, updated_at)
  SELECT b.id, b.plan_id, iif(w.kind = 'decision', NULL, w.id), iif(w.kind = 'decision', w.id, NULL),
    iif(o.kind = 'decision', NULL, o.id), iif(o.kind = 'decision', o.id, NULL), b.created_at, b.updated_at
  FROM blockers b JOIN tasks w ON w.id = b.task_id JOIN tasks o ON o.id = b.blocking_task_id
  WHERE b.kind = 'task' AND 'decision' IN (w.kind, o.kind) AND (b.resolved_at IS NULL OR o.status IN ('completed', 'skipped'));
UPDATE blocker_waits SET blocker_id = task_id, task_id = NULL WHERE task_id IN (SELECT id FROM decisions);
UPDATE blocker_waits SET blocking_blocker_id = blocking_task_id, blocking_task_id = NULL WHERE blocking_task_id IN (SELECT id FROM decisions);
DELETE FROM blockers WHERE task_id IN (SELECT id FROM decisions) OR blocking_task_id IN (SELECT id FROM decisions);

UPDATE comments SET blocker_id = task_id, task_id = NULL WHERE task_id IN (SELECT id FROM decisions);
-- A Work Log entry stays, under its title. The empty Task Breakdown headings go.
DELETE FROM notes WHERE kind = 'breakdown' AND body = '' AND task_id IN (SELECT id FROM decisions);
UPDATE notes SET task_id = NULL WHERE task_id IN (SELECT id FROM decisions);
DELETE FROM tasks WHERE kind = 'decision';

-- The history reads as if it had always been so (00009 says why).
DELETE FROM change_pending WHERE seq > (SELECT seq FROM old_pending);
UPDATE change_items SET entity = 'blockers', row = (SELECT json_object('id', n.id, 'plan_id', n.plan_id, 'task_id', NULL, 'blocking_task_id', NULL,
    'slug', n.slug, 'title', n.title, 'kind', n.kind, 'body', n.body, 'relevant_files', n.relevant_files, 'not_before', NULL, 'outcome', n.outcome,
    'resolved_at', n.resolved_at, 'created_at', n.created_at, 'updated_at', n.updated_at) FROM new n WHERE n.item = change_items.id)
WHERE entity = 'tasks' AND row_id IN (SELECT id FROM decisions);
-- One that became a task later was a task all along.
UPDATE change_items SET row = json_set(row, '$.kind', 'task') WHERE entity = 'tasks' AND json_extract(row, '$.kind') = 'decision';
DELETE FROM change_items WHERE entity = 'blockers' AND json_extract(row, '$.kind') <> 'task' AND json_extract(row, '$.task_id') IN (SELECT id FROM decisions);
DELETE FROM change_items WHERE entity = 'blockers' AND op = 'update'
  AND (json_extract(row, '$.task_id') IN (SELECT id FROM decisions) OR json_extract(row, '$.blocking_task_id') IN (SELECT id FROM decisions));
UPDATE change_items SET entity = 'blocker_waits', row = json_object('id', row_id, 'plan_id', plan_id, 'task_id', json_extract(row, '$.task_id'), 'blocker_id', NULL,
    'blocking_task_id', json_extract(row, '$.blocking_task_id'), 'blocking_blocker_id', NULL, 'created_at', json_extract(row, '$.created_at'), 'updated_at', json_extract(row, '$.updated_at'))
WHERE entity = 'blockers'
  AND (json_extract(row, '$.task_id') IN (SELECT id FROM decisions) OR json_extract(row, '$.blocking_task_id') IN (SELECT id FROM decisions));
UPDATE change_items SET row = json_set(row, '$.blocker_id', json_extract(row, '$.task_id'), '$.task_id', NULL)
WHERE entity IN ('blocker_waits', 'comments') AND json_extract(row, '$.task_id') IN (SELECT id FROM decisions);
UPDATE change_items SET row = json_set(row, '$.blocking_blocker_id', json_extract(row, '$.blocking_task_id'), '$.blocking_task_id', NULL)
WHERE entity = 'blocker_waits' AND json_extract(row, '$.blocking_task_id') IN (SELECT id FROM decisions);
DELETE FROM change_items WHERE entity = 'blocker_waits' AND op <> 'delete' AND row_id NOT IN (SELECT id FROM blocker_waits)
  AND NOT EXISTS (SELECT 1 FROM change_items d WHERE d.entity = 'blocker_waits' AND d.row_id = change_items.row_id AND d.op = 'delete');
DELETE FROM change_items WHERE entity = 'notes' AND json_extract(row, '$.kind') = 'breakdown' AND json_extract(row, '$.body') = ''
  AND json_extract(row, '$.task_id') IN (SELECT id FROM decisions);
UPDATE change_items SET row = json_set(row, '$.task_id', NULL) WHERE entity = 'notes' AND json_extract(row, '$.task_id') IN (SELECT id FROM decisions);
DELETE FROM change_items WHERE entity = 'artifact_tasks' AND json_extract(row, '$.task_id') IN (SELECT id FROM decisions);
DELETE FROM change_items WHERE entity = 'links' AND json_extract(row, '$.from_task_id') IN (SELECT id FROM decisions);
UPDATE change_items SET row = (SELECT json_object('id', l.id, 'plan_id', l.plan_id, 'from_task_id', l.from_task_id, 'to_plan_id', l.to_plan_id, 'to_task_id', l.to_task_id,
    'slug', l.slug, 'title', l.title, 'kind', l.kind, 'orphan', l.orphan, 'to_ref', l.to_ref, 'created_at', l.created_at, 'updated_at', l.updated_at) FROM links l WHERE l.id = row_id)
WHERE entity = 'links' AND json_extract(row, '$.to_task_id') IN (SELECT id FROM decisions) AND row_id IN (SELECT id FROM links);

DROP TABLE new;
DROP TABLE files;
DROP TABLE more;
DROP TABLE asks;
DROP TABLE old;
DROP TABLE decisions;
DROP TABLE old_pending;

-- +goose Down

-- Every question becomes a decision again, in the phase of the first task that waits on it, or else the plan's last. Lost:
-- its priority, a number that isn't a task's (B3 becomes <phase>.103), and the ties to artifacts, which stay links.
CREATE TEMP TABLE old_pending AS SELECT coalesce(max(seq), 0) AS seq FROM change_pending;
CREATE TEMP TABLE questions AS
  SELECT q.*, coalesce(
    (SELECT t.phase_id FROM blocker_waits x JOIN tasks t ON t.id = x.task_id WHERE x.blocking_blocker_id = q.id AND t.plan_id = q.plan_id AND t.phase_id IS NOT NULL ORDER BY t.slug LIMIT 1),
    (SELECT p.id FROM phases p WHERE p.plan_id = q.plan_id ORDER BY p.slug DESC LIMIT 1)) AS phase_id
  FROM (
    SELECT NULL AS item, id, plan_id, slug, title, body, relevant_files, outcome, resolved_at, created_at, updated_at FROM blockers WHERE kind = 'user_question'
    UNION ALL
    SELECT id, row_id, plan_id, json_extract(row, '$.slug'), json_extract(row, '$.title'), json_extract(row, '$.body'), json_extract(row, '$.relevant_files'),
      json_extract(row, '$.outcome'), json_extract(row, '$.resolved_at'), json_extract(row, '$.created_at'), json_extract(row, '$.updated_at')
    FROM change_items WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user_question'
  ) q;
UPDATE questions SET slug = (SELECT p.slug FROM phases p WHERE p.id = phase_id) || '.' || (100 + substr(slug, 2)) WHERE slug LIKE 'B%';
INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, comments, design, relevant_files, created_at, updated_at)
  SELECT id, plan_id, phase_id, slug, title, 'decision',
    CASE WHEN resolved_at IS NULL THEN 'todo' WHEN outcome LIKE 'Dropped:%' THEN 'skipped' ELSE 'completed' END, 'high',
    iif(resolved_at IS NOT NULL AND outcome LIKE 'Dropped:%', nullif(trim(substr(outcome, 9)), ''), outcome), coalesce(body, title), relevant_files, created_at, updated_at
  FROM questions WHERE item IS NULL;
UPDATE comments SET task_id = blocker_id, blocker_id = NULL WHERE blocker_id IN (SELECT id FROM questions);
UPDATE blocker_waits SET task_id = blocker_id, blocker_id = NULL WHERE blocker_id IN (SELECT id FROM questions) AND blocking_blocker_id IS NOT NULL AND blocking_blocker_id NOT IN (SELECT id FROM questions);
UPDATE blocker_waits SET blocking_task_id = blocking_blocker_id, blocking_blocker_id = NULL
WHERE blocking_blocker_id IN (SELECT id FROM questions) AND blocker_id IS NOT NULL AND blocker_id NOT IN (SELECT id FROM questions);
CREATE TEMP TABLE old_waits AS
  SELECT id, plan_id, coalesce(task_id, blocker_id) AS waiting, coalesce(blocking_task_id, blocking_blocker_id) AS waits_on, created_at, updated_at
  FROM blocker_waits WHERE blocker_id IN (SELECT id FROM questions) OR blocking_blocker_id IN (SELECT id FROM questions);
DELETE FROM blocker_waits WHERE id IN (SELECT id FROM old_waits);
DELETE FROM blockers WHERE kind = 'user_question';
INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, created_at, updated_at)
  SELECT x.id, x.plan_id, w.id, o.id, 'task_' || w.slug || '_' || o.slug, '', 'task', x.created_at, x.updated_at
  FROM old_waits x JOIN tasks w ON w.id = x.waiting JOIN tasks o ON o.id = x.waits_on;

DELETE FROM change_pending WHERE seq > (SELECT seq FROM old_pending);
UPDATE change_items SET entity = 'tasks', row = (SELECT json_object('id', q.id, 'plan_id', q.plan_id, 'phase_id', q.phase_id, 'slug', q.slug, 'title', q.title, 'kind', 'decision',
    'status', CASE WHEN q.resolved_at IS NULL THEN 'todo' WHEN q.outcome LIKE 'Dropped:%' THEN 'skipped' ELSE 'completed' END, 'priority', 'high',
    'comments', iif(q.resolved_at IS NOT NULL AND q.outcome LIKE 'Dropped:%', nullif(trim(substr(q.outcome, 9)), ''), q.outcome), 'design', coalesce(q.body, q.title),
    'relevant_files', q.relevant_files, 'unknowns', NULL, 'verification', NULL, 'rank', NULL, 'created_at', q.created_at, 'updated_at', q.updated_at)
  FROM questions q WHERE q.item = change_items.id)
WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user_question';
UPDATE change_items SET row = json_set(row, '$.task_id', json_extract(row, '$.blocker_id'), '$.blocker_id', NULL)
WHERE entity IN ('comments', 'blocker_waits') AND json_extract(row, '$.blocker_id') IN (SELECT id FROM questions);
UPDATE change_items SET row = json_set(row, '$.blocking_task_id', json_extract(row, '$.blocking_blocker_id'), '$.blocking_blocker_id', NULL)
WHERE entity = 'blocker_waits' AND json_extract(row, '$.blocking_blocker_id') IN (SELECT id FROM questions);
UPDATE change_items SET entity = 'blockers', row = json_object('id', row_id, 'plan_id', plan_id, 'task_id', json_extract(row, '$.task_id'),
    'blocking_task_id', json_extract(row, '$.blocking_task_id'), 'slug', coalesce((SELECT b.slug FROM blockers b WHERE b.id = row_id), 'task_' || substr(row_id, -12)),
    'title', '', 'kind', 'task', 'body', NULL, 'relevant_files', NULL, 'not_before', NULL, 'outcome', NULL, 'resolved_at', NULL,
    'created_at', json_extract(row, '$.created_at'), 'updated_at', json_extract(row, '$.updated_at'))
WHERE entity = 'blocker_waits' AND json_extract(row, '$.task_id') IS NOT NULL AND json_extract(row, '$.blocking_task_id') IS NOT NULL;
DROP TABLE old_waits;
DROP TABLE questions;
DROP TABLE old_pending;
