-- name: ListBlockersByPlan :many
-- A plan's blockers, oldest first (slug order would sort blocker-10 before blocker-2).
SELECT * FROM blockers WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListBlockersByTask :many
-- The blockers a task has, oldest first: its own, and the questions and actions that it waits on.
SELECT * FROM blockers b
WHERE b.task_id = sqlc.arg(task_id)
   OR b.id IN (SELECT w.blocking_blocker_id FROM blocker_waits w WHERE w.task_id = sqlc.arg(task_id))
ORDER BY b.created_at, b.id;

-- name: ListBlockersByBlockingTask :many
-- The task blockers waiting on a task, in any plan: what finishing it unblocks.
SELECT * FROM blockers WHERE blocking_task_id = ? ORDER BY created_at, id;

-- name: ListOpenBlockersByPlan :many
-- A plan's open blockers, by the rule in the open_blockers view.
SELECT * FROM open_blockers WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListOpenBlockersOfTasks :many
-- What holds up a plan's tasks: its own open blockers, and questions and actions in other plans.
SELECT o.* FROM open_blockers o JOIN tasks t ON t.id = o.task_id WHERE t.plan_id = ? ORDER BY o.created_at, o.id, o.task_id;

-- name: ListOpenBlockersByKind :many
-- Open blockers of one kind across every plan, with a row for each task that one holds up.
SELECT * FROM open_blockers WHERE kind = ? ORDER BY created_at, id;

-- name: GetBlockerByID :one
SELECT * FROM blockers WHERE id = ?;

-- name: InsertBlocker :exec
INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, body, relevant_files, not_before, outcome, resolved_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetBlockerSlug :exec
-- A blocker's slug, which the store recomputes at the end of every save. A label, not a content
-- change, so updated_at stays.
UPDATE blockers SET slug = ? WHERE id = ?;

-- name: UpdateBlocker :exec
-- plan_id never changes, and the slug is set by SetBlockerSlug; task_id can move within the plan.
UPDATE blockers SET task_id = ?, blocking_task_id = ?, title = ?, kind = ?, body = ?, relevant_files = ?, not_before = ?, outcome = ?, resolved_at = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteBlocker :exec
DELETE FROM blockers WHERE id = ?;

-- name: ListBlockerWaitsByPlan :many
-- What waits on a question or an action, or is one that waits, for the plan of what waits; oldest first.
SELECT * FROM blocker_waits WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListWaitsOnBlocker :many
-- What a question or an action holds up, in any plan.
SELECT * FROM blocker_waits WHERE blocking_blocker_id = ? ORDER BY created_at, id;

-- name: ListWaitsOnTask :many
-- The questions and actions that wait on a task, in any plan.
SELECT * FROM blocker_waits WHERE blocking_task_id = ? ORDER BY created_at, id;

-- name: GetBlockerWaitByID :one
SELECT * FROM blocker_waits WHERE id = ?;

-- name: InsertBlockerWait :exec
INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, blocking_task_id, blocking_blocker_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteBlockerWait :exec
-- A wait is added or deleted, never changed.
DELETE FROM blocker_waits WHERE id = ?;

-- name: ListWaitsByBlocker :many
-- What a question or an action waits on.
SELECT * FROM blocker_waits WHERE blocker_id = ? ORDER BY created_at, id;

-- name: GetBlockerBySlug :one
-- A blocker by its plan's slug and its own, such as B1: what markdown names one in another plan by.
SELECT b.* FROM blockers b JOIN plans p ON p.id = b.plan_id
WHERE p.slug = sqlc.arg(plan_slug) AND b.slug = sqlc.arg(blocker_slug);

-- name: ListBlockerSlugsEver :many
-- Every number a plan's questions and actions have had, deleted ones included, so that one isn't used
-- again. change_pending has the rows this command has deleted so far.
SELECT slug FROM blockers WHERE blockers.plan_id = sqlc.arg(plan_id)
UNION
SELECT CAST(json_extract(change_items.row, '$.slug') AS TEXT) FROM change_items
WHERE change_items.plan_id = sqlc.arg(plan_id) AND change_items.entity = 'blockers'
UNION
SELECT CAST(json_extract(change_pending.row, '$.slug') AS TEXT) FROM change_pending
WHERE change_pending.plan_id = sqlc.arg(plan_id) AND change_pending.entity = 'blockers';
