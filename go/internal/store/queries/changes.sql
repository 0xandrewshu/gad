-- name: AnyChange :one
-- Whether any change is recorded yet; the first write records a baseline when none is.
SELECT EXISTS (SELECT 1 FROM changes) AS found;

-- name: InsertChange :exec
INSERT INTO changes (id, actor, command, agent, host, user, cwd, session, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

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
SELECT 'plans', id, id, 'create', json_object('id', plans.id, 'slug', plans.slug, 'title', plans.title, 'objective', plans.objective, 'status', plans.status, 'repo', plans.repo, 'branch', plans.branch, 'worktree', plans.worktree, 'created_at', plans.created_at, 'updated_at', plans.updated_at)
FROM plans ORDER BY id;

-- name: StageAllPhases :exec
-- The baseline: every phases row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'phases', plan_id, id, 'create', json_object('id', phases.id, 'plan_id', phases.plan_id, 'slug', phases.slug, 'title', phases.title, 'created_at', phases.created_at, 'updated_at', phases.updated_at)
FROM phases ORDER BY id;

-- name: StageAllTasks :exec
-- The baseline: every tasks row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'tasks', plan_id, id, 'create', json_object('id', tasks.id, 'plan_id', tasks.plan_id, 'phase_id', tasks.phase_id, 'slug', tasks.slug, 'title', tasks.title, 'kind', tasks.kind, 'status', tasks.status, 'priority', tasks.priority, 'comments', tasks.comments, 'design', tasks.design, 'relevant_files', tasks.relevant_files, 'unknowns', tasks.unknowns, 'verification', tasks.verification, 'rank', tasks.rank, 'created_at', tasks.created_at, 'updated_at', tasks.updated_at)
FROM tasks ORDER BY id;

-- name: StageAllNotes :exec
-- The baseline: every notes row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'notes', plan_id, id, 'create', json_object('id', notes.id, 'plan_id', notes.plan_id, 'task_id', notes.task_id, 'slug', notes.slug, 'title', notes.title, 'kind', notes.kind, 'body', notes.body, 'rank', notes.rank, 'created_at', notes.created_at, 'updated_at', notes.updated_at)
FROM notes ORDER BY id;

-- name: StageAllBlockers :exec
-- The baseline: every blockers row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'blockers', plan_id, id, 'create', json_object('id', blockers.id, 'plan_id', blockers.plan_id, 'task_id', blockers.task_id, 'blocking_task_id', blockers.blocking_task_id, 'slug', blockers.slug, 'title', blockers.title, 'kind', blockers.kind, 'not_before', blockers.not_before, 'outcome', blockers.outcome, 'cleared_at', blockers.cleared_at, 'created_at', blockers.created_at, 'updated_at', blockers.updated_at)
FROM blockers ORDER BY id;

-- name: StageAllComments :exec
-- The baseline: every comments row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'comments', plan_id, id, 'create', json_object('id', comments.id, 'plan_id', comments.plan_id, 'task_id', comments.task_id, 'blocker_id', comments.blocker_id, 'parent_id', comments.parent_id, 'kind', comments.kind, 'verdict', comments.verdict, 'body', comments.body, 'actor', comments.actor, 'agent', comments.agent, 'session', comments.session, 'host', comments.host, 'repo', comments.repo, 'cwd', comments.cwd, 'started_at', comments.started_at, 'created_at', comments.created_at, 'updated_at', comments.updated_at)
FROM comments ORDER BY id;

-- name: StageAllLinks :exec
-- The baseline: every links row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'links', plan_id, id, 'create', json_object('id', links.id, 'plan_id', links.plan_id, 'from_task_id', links.from_task_id, 'to_plan_id', links.to_plan_id, 'to_task_id', links.to_task_id, 'slug', links.slug, 'title', links.title, 'kind', links.kind, 'orphan', links.orphan, 'to_ref', links.to_ref, 'created_at', links.created_at, 'updated_at', links.updated_at)
FROM links ORDER BY id;

-- name: StageAllArtifacts :exec
-- The baseline: every artifacts row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'artifacts', plan_id, id, 'create', json_object('id', artifacts.id, 'plan_id', artifacts.plan_id, 'slug', artifacts.slug, 'title', artifacts.title, 'kind', artifacts.kind, 'target', artifacts.target, 'created_at', artifacts.created_at, 'updated_at', artifacts.updated_at)
FROM artifacts ORDER BY id;

-- name: StageAllArtifactTasks :exec
-- The baseline: every artifact_tasks row, as a pending create (the triggers' json_object, same columns).
INSERT INTO change_pending (entity, plan_id, row_id, op, row)
SELECT 'artifact_tasks', plan_id, id, 'create', json_object('id', artifact_tasks.id, 'plan_id', artifact_tasks.plan_id, 'artifact_id', artifact_tasks.artifact_id, 'task_id', artifact_tasks.task_id, 'created_at', artifact_tasks.created_at, 'updated_at', artifact_tasks.updated_at)
FROM artifact_tasks ORDER BY id;
