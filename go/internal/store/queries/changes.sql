-- name: AnyChange :one
-- Whether any change is recorded yet; the first write records a baseline when none is.
SELECT EXISTS (SELECT 1 FROM changes) AS found;

-- name: DataVersion :one
-- A text that differs after any write to the plans: the last change, and the last write outside gad that
-- no change has recorded yet. Changes are never deleted, so their rowids only go up. (The ids are UUIDv7s,
-- which two processes can make out of order within a millisecond.) The last part is the log of what agents start on,
-- which isn't in a change, the last update of a request, whose status isn't either, and the last comment, since one on
-- a request isn't in a change either: a message or an agent's reply. Each is one step in a b-tree. The
-- priorities of requests and of their blockers, which move no updated_at, come from two small indexes: requests_priority
-- and blockers_request_priority. The questions being checked come from a third, blockers_checking: the end of a check
-- isn't a change either, and time alone can end one.
SELECT CAST(
  COALESCE((SELECT MAX(rowid) FROM changes), 0) || '.' || COALESCE((SELECT MAX(seq) FROM change_pending), 0)
  || '.' || COALESCE((SELECT MAX(rowid) FROM runs), 0)
  || '.' || COALESCE((SELECT MAX(updated_at) FROM requests), '')
  || '.' || COALESCE((SELECT MAX(rowid) FROM comments), 0)
  || '.' || COALESCE((SELECT group_concat(priority || rowid) FROM requests WHERE priority <> 'medium'), '')
  || '.' || COALESCE((SELECT group_concat(priority || rowid) FROM blockers INDEXED BY blockers_request_priority WHERE request_id IS NOT NULL AND priority <> 'medium'), '')
  || '.' || (SELECT COUNT(*) || coalesce(MAX(checking_until), '') FROM blockers WHERE checking_until > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now'))
AS TEXT) AS version;

-- name: FirstChange :one
-- The ID of the database's first change, which names the database: changes are never deleted, and a backup has them too.
SELECT id FROM changes ORDER BY rowid LIMIT 1;

-- name: LastChangeByPlan :many
-- Each plan's last change, as a number that only goes up (see DataVersion), also for plans that are gone. Reads only
-- the index change_items_plan_change, which has the rowids.
SELECT plan_id, CAST(MAX(rowid) AS INTEGER) AS last_change FROM change_items GROUP BY plan_id;

-- name: InsertChange :exec
INSERT INTO changes (id, actor, command, agent, host, user, cwd, session, created_at, workspace_id, commit_hash, request_id, machine_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertChangeItem :exec
INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetChange :one
SELECT * FROM changes WHERE id = ?;

-- name: ListChangesByPlan :many
-- The changes that touched a plan, oldest first.
SELECT * FROM changes
WHERE id IN (SELECT change_id FROM change_items WHERE plan_id = ?)
ORDER BY id;

-- name: ListChangesBySession :many
-- One session's changes, in any plan, oldest first (`gad changes list --session`); uses the
-- changes_session index.
SELECT * FROM changes WHERE session = ? ORDER BY id;

-- name: ListChangeItemsBySession :many
-- The items of one session's changes, in change order, then write order.
SELECT change_items.* FROM change_items
JOIN changes ON changes.id = change_items.change_id
WHERE changes.session = ?
ORDER BY change_items.change_id, change_items.id;

-- name: ListChangesByWorkspace :many
-- The changes made in one workspace, in any plan, oldest first (`gad changes list --workspace`); uses the
-- changes_workspace_id index.
SELECT * FROM changes WHERE workspace_id = ? ORDER BY id;

-- name: ListChangeItemsByWorkspace :many
-- The items of one workspace's changes, in change order, then write order.
SELECT change_items.* FROM change_items
JOIN changes ON changes.id = change_items.change_id
WHERE changes.workspace_id = ?
ORDER BY change_items.change_id, change_items.id;

-- name: ListChangesByMachine :many
-- The changes made on one machine, in any plan, oldest first (`gad changes list --machine`); uses the changes_machine_id
-- index.
SELECT * FROM changes WHERE machine_id = ? ORDER BY id;

-- name: ListChangeItemsByMachine :many
-- The items of one machine's changes, in change order, then write order.
SELECT change_items.* FROM change_items
JOIN changes ON changes.id = change_items.change_id
WHERE changes.machine_id = ?
ORDER BY change_items.change_id, change_items.id;

-- name: ListChangeItemsByPlan :many
-- A plan's change items, in change order, then write order.
SELECT * FROM change_items WHERE plan_id = ? ORDER BY change_id, id;

-- name: ListChangeItemsUpTo :many
-- A plan's change items up to and including the given change, in change order.
SELECT * FROM change_items WHERE plan_id = ? AND change_id <= ? ORDER BY change_id, id;

-- name: ListPending :many
-- Row writes the triggers copied since the last change was recorded, in write order.
SELECT * FROM change_pending ORDER BY seq;

-- name: ClearPending :exec
DELETE FROM change_pending;

-- name: StageAllPlans :exec
-- The baseline: every plans row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'plans', id, id, 'create', json_object('id', plans.id, 'slug', plans.slug, 'title', plans.title, 'objective', plans.objective, 'status', plans.status, 'repo', plans.repo, 'branch', plans.branch, 'worktree', plans.worktree, 'created_at', plans.created_at, 'inserted_at', plans.inserted_at, 'tags', plans.tags, 'priority', plans.priority, 'last_human_review_at', plans.last_human_review_at, 'last_ai_review_at', plans.last_ai_review_at, 'last_ai_review_model', plans.last_ai_review_model, 'updated_at', plans.updated_at)
FROM plans ORDER BY id;

-- name: StageAllPhases :exec
-- The baseline: every phases row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'phases', plan_id, id, 'create', json_object('id', phases.id, 'plan_id', phases.plan_id, 'slug', phases.slug, 'title', phases.title, 'created_at', phases.created_at, 'updated_at', phases.updated_at)
FROM phases ORDER BY id;

-- name: StageAllTasks :exec
-- The baseline: every tasks row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'tasks', plan_id, id, 'create', json_object('id', tasks.id, 'plan_id', tasks.plan_id, 'phase_id', tasks.phase_id, 'slug', tasks.slug, 'title', tasks.title, 'kind', tasks.kind, 'status', tasks.status, 'priority', tasks.priority, 'comments', tasks.comments, 'design', tasks.design, 'relevant_files', tasks.relevant_files, 'unknowns', tasks.unknowns, 'verification', tasks.verification, 'rank', tasks.rank, 'worked_in_workspace_id', tasks.worked_in_workspace_id, 'worked_in_at', tasks.worked_in_at, 'created_at', tasks.created_at, 'updated_at', tasks.updated_at)
FROM tasks ORDER BY id;

-- name: StageAllPlanSections :exec
-- The baseline: every plan's Project Background and Agent Instructions that it has, as pending creates (the plans
-- triggers' json_object for entity plan_sections).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'plan_sections', s.plan_id, s.plan_id || '/' || s.field, 'create', json_object('plan_id', s.plan_id, 'field', s.field, 'body', s.body)
FROM (
  SELECT id AS plan_id, 'background' AS field, background AS body FROM plans
  UNION ALL SELECT id, 'instructions', instructions FROM plans
) AS s WHERE s.body IS NOT NULL ORDER BY s.plan_id, s.field;

-- name: StageAllWorkLog :exec
-- The baseline: every work_log row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'work_log', plan_id, id, 'create', json_object('id', work_log.id, 'plan_id', work_log.plan_id, 'task_id', work_log.task_id, 'slug', work_log.slug, 'title', work_log.title, 'body', work_log.body, 'rank', work_log.rank, 'created_at', work_log.created_at, 'updated_at', work_log.updated_at)
FROM work_log ORDER BY id;

-- name: StageAllBlockers :exec
-- The baseline: every blockers row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'blockers', plan_id, id, 'create', json_object('id', blockers.id, 'plan_id', blockers.plan_id, 'request_id', blockers.request_id, 'watched_task_id', blockers.watched_task_id, 'slug', blockers.slug, 'title', blockers.title, 'kind', blockers.kind, 'body', blockers.body, 'relevant_files', blockers.relevant_files, 'outcome', blockers.outcome, 'resolved_at', blockers.resolved_at, 'priority', blockers.priority, 'created_at', blockers.created_at, 'updated_at', blockers.updated_at)
FROM blockers WHERE plan_id IS NOT NULL ORDER BY id; -- not a request's: they have no history

-- name: StageAllComments :exec
-- The baseline: every comments row on a plan, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'comments', plan_id, id, 'create', json_object('id', comments.id, 'plan_id', comments.plan_id, 'blocker_id', comments.blocker_id, 'request_id', comments.request_id, 'parent_id', comments.parent_id, 'kind', comments.kind, 'verdict', comments.verdict, 'body', comments.body, 'actor', comments.actor, 'agent', comments.agent, 'session', comments.session, 'host', comments.host, 'repo', comments.repo, 'cwd', comments.cwd, 'machine_id', comments.machine_id, 'started_at', comments.started_at, 'created_at', comments.created_at, 'updated_at', comments.updated_at)
FROM comments WHERE plan_id IS NOT NULL ORDER BY id; -- not a request's: they have no history

-- name: StageAllLinks :exec
-- The baseline: every links row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'links', plan_id, id, 'create', json_object('id', links.id, 'plan_id', links.plan_id, 'from_task_id', links.from_task_id, 'to_plan_id', links.to_plan_id, 'to_task_id', links.to_task_id, 'slug', links.slug, 'title', links.title, 'kind', links.kind, 'orphan', links.orphan, 'to_ref', links.to_ref, 'created_at', links.created_at, 'updated_at', links.updated_at)
FROM links ORDER BY id;

-- name: StageAllArtifacts :exec
-- The baseline: every artifacts row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'artifacts', plan_id, id, 'create', json_object('id', artifacts.id, 'plan_id', artifacts.plan_id, 'request_id', artifacts.request_id, 'slug', artifacts.slug, 'title', artifacts.title, 'kind', artifacts.kind, 'target', artifacts.target, 'text', artifacts.text, 'created_at', artifacts.created_at, 'updated_at', artifacts.updated_at)
FROM artifacts WHERE plan_id IS NOT NULL ORDER BY id; -- not a request's: they have no history

-- name: StageAllArtifactTasks :exec
-- The baseline: every artifact_tasks row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'artifact_tasks', plan_id, id, 'create', json_object('id', artifact_tasks.id, 'plan_id', artifact_tasks.plan_id, 'artifact_id', artifact_tasks.artifact_id, 'task_id', artifact_tasks.task_id, 'created_at', artifact_tasks.created_at, 'updated_at', artifact_tasks.updated_at)
FROM artifact_tasks ORDER BY id;

-- name: StageAllBlockerWaits :exec
-- The baseline: every blocker_waits row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'blocker_waits', plan_id, id, 'create', json_object('id', blocker_waits.id, 'plan_id', blocker_waits.plan_id, 'task_id', blocker_waits.task_id, 'waiting_blocker_id', blocker_waits.waiting_blocker_id, 'blocker_id', blocker_waits.blocker_id, 'created_at', blocker_waits.created_at, 'updated_at', blocker_waits.updated_at)
FROM blocker_waits ORDER BY id;

-- name: ListChangeItemsByChange :many
-- One change's items, in every plan, in write order.
SELECT * FROM change_items WHERE change_id = ? ORDER BY id;

-- name: ListRowHistoryByPlan :many
-- Every item of every row that was ever in a plan, also from when it was in another one, oldest first.
SELECT * FROM change_items
WHERE row_id IN (SELECT i.row_id FROM change_items i WHERE i.plan_id = ?)
ORDER BY change_id, id;

-- name: SetUndoneBy :exec
UPDATE changes SET undone_by = ? WHERE id = ?;

-- name: RestorePlan :exec
-- Makes a plans row what an item's row says: adds it, or replaces every column of the one with its id. A row recorded
-- before the review times keeps the plan's own: it doesn't say the plan was never reviewed.
INSERT INTO plans (id, slug, title, objective, status, repo, branch, worktree, created_at, inserted_at, tags, priority, last_human_review_at, last_ai_review_at, last_ai_review_model, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.objective'), json_extract(r.value, '$.status'), json_extract(r.value, '$.repo'), json_extract(r.value, '$.branch'), json_extract(r.value, '$.worktree'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.inserted_at'), json_extract(r.value, '$.tags'), coalesce(json_extract(r.value, '$.priority'), (SELECT was.priority FROM plans was WHERE was.id = json_extract(r.value, '$.id')), 'medium'), CASE WHEN json_type(r.value, '$.last_human_review_at') IS NULL THEN (SELECT was.last_human_review_at FROM plans was WHERE was.id = json_extract(r.value, '$.id')) ELSE json_extract(r.value, '$.last_human_review_at') END, CASE WHEN json_type(r.value, '$.last_ai_review_at') IS NULL THEN (SELECT was.last_ai_review_at FROM plans was WHERE was.id = json_extract(r.value, '$.id')) ELSE json_extract(r.value, '$.last_ai_review_at') END, CASE WHEN json_type(r.value, '$.last_ai_review_model') IS NULL THEN (SELECT was.last_ai_review_model FROM plans was WHERE was.id = json_extract(r.value, '$.id')) ELSE json_extract(r.value, '$.last_ai_review_model') END, json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET slug = excluded.slug, title = excluded.title, objective = excluded.objective, status = excluded.status, repo = excluded.repo, branch = excluded.branch, worktree = excluded.worktree, created_at = excluded.created_at, inserted_at = excluded.inserted_at, tags = excluded.tags, priority = excluded.priority, last_human_review_at = excluded.last_human_review_at, last_ai_review_at = excluded.last_ai_review_at, last_ai_review_model = excluded.last_ai_review_model, updated_at = excluded.updated_at;

-- name: RestorePhase :exec
-- Makes a phases row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, slug = excluded.slug, title = excluded.title, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreTask :exec
-- Makes a tasks row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, comments, design, relevant_files, unknowns, verification, rank, worked_in_workspace_id, worked_in_at, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.phase_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.kind'), json_extract(r.value, '$.status'), json_extract(r.value, '$.priority'), json_extract(r.value, '$.comments'), json_extract(r.value, '$.design'), json_extract(r.value, '$.relevant_files'), json_extract(r.value, '$.unknowns'), json_extract(r.value, '$.verification'), json_extract(r.value, '$.rank'), json_extract(r.value, '$.worked_in_workspace_id'), json_extract(r.value, '$.worked_in_at'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, phase_id = excluded.phase_id, slug = excluded.slug, title = excluded.title, kind = excluded.kind, status = excluded.status, priority = excluded.priority, comments = excluded.comments, design = excluded.design, relevant_files = excluded.relevant_files, unknowns = excluded.unknowns, verification = excluded.verification, rank = excluded.rank, worked_in_workspace_id = excluded.worked_in_workspace_id, worked_in_at = excluded.worked_in_at, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestorePlanSection :exec
-- Makes one of a plan's sections what an item's row says (entity plan_sections: plan_id, field, body). A plan that
-- isn't there has nothing to set.
UPDATE plans SET
  background = CASE WHEN json_extract(CAST(sqlc.arg(row) AS TEXT), '$.field') = 'background' THEN json_extract(CAST(sqlc.arg(row) AS TEXT), '$.body') ELSE background END,
  instructions = CASE WHEN json_extract(CAST(sqlc.arg(row) AS TEXT), '$.field') = 'instructions' THEN json_extract(CAST(sqlc.arg(row) AS TEXT), '$.body') ELSE instructions END
WHERE id = json_extract(CAST(sqlc.arg(row) AS TEXT), '$.plan_id');

-- name: ClearPlanSection :exec
-- Takes away one of a plan's sections, named by its plan_sections row ID "<plan id>/<field>".
UPDATE plans SET
  background = CASE WHEN sqlc.arg(row_id) = id || '/background' THEN NULL ELSE background END,
  instructions = CASE WHEN sqlc.arg(row_id) = id || '/instructions' THEN NULL ELSE instructions END
WHERE id = substr(CAST(sqlc.arg(row_id) AS TEXT), 1, instr(CAST(sqlc.arg(row_id) AS TEXT), '/') - 1);

-- name: RestoreWorkLog :exec
-- Makes a work_log row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO work_log (id, plan_id, task_id, slug, title, body, rank, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.task_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.body'), json_extract(r.value, '$.rank'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, task_id = excluded.task_id, slug = excluded.slug, title = excluded.title, body = excluded.body, rank = excluded.rank, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreBlocker :exec
-- Makes a blockers row what an item's row says: adds it, or replaces every column of the one with its id.
-- History has no status: a reply that comes back with its row isn't sent, also one that comes back from being closed
-- (an agent's change let it go), and one that is kept stays as it is.
INSERT INTO blockers (id, plan_id, request_id, watched_task_id, slug, title, kind, body, relevant_files, outcome, resolved_at, priority, created_at, updated_at, status)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.request_id'), json_extract(r.value, '$.watched_task_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.kind'), json_extract(r.value, '$.body'), json_extract(r.value, '$.relevant_files'), json_extract(r.value, '$.outcome'), json_extract(r.value, '$.resolved_at'), coalesce(json_extract(r.value, '$.priority'), (SELECT was.priority FROM blockers was WHERE was.id = json_extract(r.value, '$.id')), 'medium'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at'),
  CASE WHEN json_extract(r.value, '$.request_id') IS NULL AND json_extract(r.value, '$.outcome') IS NOT NULL AND json_extract(r.value, '$.resolved_at') IS NULL THEN 'ready' ELSE 'open' END
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, request_id = excluded.request_id, watched_task_id = excluded.watched_task_id, slug = excluded.slug, title = excluded.title, kind = excluded.kind, body = excluded.body, relevant_files = excluded.relevant_files, outcome = excluded.outcome, resolved_at = excluded.resolved_at, priority = excluded.priority, created_at = excluded.created_at, updated_at = excluded.updated_at,
  status = CASE WHEN excluded.request_id IS NULL AND blockers.resolved_at IS NOT NULL AND excluded.resolved_at IS NULL AND excluded.outcome IS NOT NULL THEN 'ready' ELSE blockers.status END;

-- name: RestoreBlockerWait :exec
-- Makes a blocker_waits row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO blocker_waits (id, plan_id, task_id, waiting_blocker_id, blocker_id, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.task_id'), json_extract(r.value, '$.waiting_blocker_id'), json_extract(r.value, '$.blocker_id'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, task_id = excluded.task_id, waiting_blocker_id = excluded.waiting_blocker_id, blocker_id = excluded.blocker_id, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreLink :exec
-- Makes a links row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO links (id, plan_id, from_task_id, to_plan_id, to_task_id, slug, title, kind, orphan, to_ref, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.from_task_id'), json_extract(r.value, '$.to_plan_id'), json_extract(r.value, '$.to_task_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.kind'), json_extract(r.value, '$.orphan'), json_extract(r.value, '$.to_ref'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, from_task_id = excluded.from_task_id, to_plan_id = excluded.to_plan_id, to_task_id = excluded.to_task_id, slug = excluded.slug, title = excluded.title, kind = excluded.kind, orphan = excluded.orphan, to_ref = excluded.to_ref, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreArtifact :exec
-- Makes a artifacts row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO artifacts (id, plan_id, request_id, slug, title, kind, target, text, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.request_id'), json_extract(r.value, '$.slug'), json_extract(r.value, '$.title'), json_extract(r.value, '$.kind'), json_extract(r.value, '$.target'), json_extract(r.value, '$.text'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, request_id = excluded.request_id, slug = excluded.slug, title = excluded.title, kind = excluded.kind, target = excluded.target, text = excluded.text, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreArtifactTask :exec
-- Makes a artifact_tasks row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO artifact_tasks (id, plan_id, artifact_id, task_id, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.artifact_id'), json_extract(r.value, '$.task_id'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, artifact_id = excluded.artifact_id, task_id = excluded.task_id, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: RestoreComment :exec
-- Makes a comments row what an item's row says: adds it, or replaces every column of the one with its id.
INSERT INTO comments (id, plan_id, blocker_id, request_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, machine_id, started_at, created_at, updated_at)
SELECT json_extract(r.value, '$.id'), json_extract(r.value, '$.plan_id'), json_extract(r.value, '$.blocker_id'), json_extract(r.value, '$.request_id'), json_extract(r.value, '$.parent_id'), json_extract(r.value, '$.kind'), json_extract(r.value, '$.verdict'), json_extract(r.value, '$.body'), json_extract(r.value, '$.actor'), json_extract(r.value, '$.agent'), json_extract(r.value, '$.session'), json_extract(r.value, '$.host'), json_extract(r.value, '$.repo'), json_extract(r.value, '$.cwd'), json_extract(r.value, '$.machine_id'), json_extract(r.value, '$.started_at'), json_extract(r.value, '$.created_at'), json_extract(r.value, '$.updated_at')
FROM (SELECT CAST(sqlc.arg(row) AS TEXT) AS value) r WHERE true
ON CONFLICT (id) DO UPDATE SET plan_id = excluded.plan_id, blocker_id = excluded.blocker_id, request_id = excluded.request_id, parent_id = excluded.parent_id, kind = excluded.kind, verdict = excluded.verdict, body = excluded.body, actor = excluded.actor, agent = excluded.agent, session = excluded.session, host = excluded.host, repo = excluded.repo, cwd = excluded.cwd, machine_id = excluded.machine_id, started_at = excluded.started_at, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: ListChangesNewest :many
-- Every change, newest first, for the activity list.
SELECT * FROM changes ORDER BY id DESC;

-- name: ListChangePlans :many
-- Which plans each change touched. Answered from the change_items_plan_change index alone.
SELECT DISTINCT plan_id, change_id FROM change_items;

-- name: ListPlanChangeItems :many
-- What one change did to one plan, in write order.
SELECT * FROM change_items WHERE plan_id = ? AND change_id = ? ORDER BY id;

-- name: GetRowBefore :one
-- The last thing that happened to a row before a change.
SELECT * FROM change_items WHERE plan_id = ? AND row_id = ? AND change_id < ? ORDER BY change_id DESC, id DESC LIMIT 1;

-- name: ListChangeEntities :many
-- Which kinds of rows each change wrote in each plan, with the questions and actions for the user as 'questions'.
-- A full scan: only for the activity list when it's filtered by kind.
SELECT DISTINCT plan_id, change_id,
  CAST(CASE WHEN entity = 'blockers' AND json_extract(row, '$.kind') IN ('user_question', 'user_action') THEN 'questions' ELSE entity END AS TEXT) AS wrote
FROM change_items;

-- name: LastSessionChange :one
-- The last change a session made to a plan, or '' if it made none; uses the changes_session index.
SELECT CAST(COALESCE(MAX(c.id), '') AS TEXT) AS id FROM changes c
WHERE c.session = ? AND EXISTS (SELECT 1 FROM change_items i WHERE i.plan_id = ? AND i.change_id = c.id);

-- name: ListTaskVersions :many
-- A task after each change to it, oldest first, with the session that made it.
SELECT i.change_id, i.row, CAST(COALESCE(c.session, '') AS TEXT) AS session
FROM change_items i JOIN changes c ON c.id = i.change_id
WHERE i.plan_id = ? AND i.entity = 'tasks' AND i.row_id = ?
ORDER BY i.change_id, i.id;

-- name: ListChangesByIDs :many
-- The changes that Conversation entries name, with the change that undid each and whether that undo was undone in turn,
-- for a page's entries in one query.
SELECT c.id, c.created_at, c.undone_by, u.actor AS undone_actor, u.created_at AS undone_at, u.undone_by AS undo_undone_by
FROM changes c LEFT JOIN changes u ON u.id = c.undone_by
WHERE c.id IN (sqlc.slice(ids));

-- name: ListBlockerHistory :many
-- Every recorded write to some of a plan's blockers, oldest first, with the change that made it: what a question's
-- Conversation shows of the changes made to it elsewhere. The plan_id keeps it to that plan's history
-- (change_items_plan_change), so a page reads only its own plan's rows.
SELECT i.row_id, i.op, i.row, c.id AS change_id, c.actor, c.command, c.created_at, c.request_id
FROM change_items i JOIN changes c ON c.id = i.change_id
WHERE i.plan_id = sqlc.arg(plan_id) AND i.entity = 'blockers' AND i.row_id IN (sqlc.slice(ids))
ORDER BY i.rowid; -- the order they were written: an id from a clock that went back sorts early

-- name: ChangeHasEntity :one
-- Whether a change wrote rows of a table: an undo refuses one that wrote notes, which are gone.
SELECT EXISTS (SELECT 1 FROM change_items WHERE change_id = ? AND entity = ?);

-- name: ListBaselineChanges :many
-- The store's own changes that record rows as they were (the first one of all, and an upgrade's): no one's edit.
SELECT id FROM changes WHERE command = 'baseline';

-- name: ListChangeItemsOfRowsSince :many
-- Tx.ChangesSince: every item of the plan's rows that changed after a time, earlier ones too (an update is compared with
-- the row before it), in change order, then write order. The rows' keys are built once; the plan's items come from the
-- index change_items_plan_change.
SELECT * FROM change_items
WHERE change_items.plan_id = sqlc.arg(plan_id)
  AND change_items.entity || '/' || change_items.row_id IN (
    SELECT later.entity || '/' || later.row_id FROM change_items later
    WHERE later.plan_id = sqlc.arg(plan_id) AND later.created_at > sqlc.arg(since)
  )
ORDER BY change_id, id;
