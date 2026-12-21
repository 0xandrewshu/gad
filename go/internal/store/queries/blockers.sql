-- name: ListBlockersByPlan :many
-- A plan's blockers, oldest first (slug order would sort blocker-10 before blocker-2).
SELECT * FROM blockers WHERE plan_id = CAST(sqlc.arg(plan_id) AS TEXT) ORDER BY created_at, id;

-- name: ListBlockersByTask :many
-- The blockers a task waits on, oldest first.
SELECT * FROM blockers b
WHERE b.id IN (SELECT w.blocker_id FROM blocker_waits w WHERE w.task_id = CAST(sqlc.arg(task_id) AS TEXT))
ORDER BY b.created_at, b.id;

-- name: ListBlockersByWatchedTask :many
-- The task blockers of a task, one in each plan that has something waiting on it: what finishing it unblocks.
SELECT * FROM blockers WHERE watched_task_id = CAST(sqlc.arg(watched_task_id) AS TEXT) ORDER BY created_at, id;

-- name: GetWatchedBlocker :one
-- A plan's task blocker for a task, which whatever in the plan waits on that task shares.
SELECT * FROM blockers WHERE watched_task_id = CAST(sqlc.arg(watched_task_id) AS TEXT) AND plan_id = CAST(sqlc.arg(plan_id) AS TEXT);

-- name: DeleteUnwaitedBlockers :exec
-- A plan's task and external blockers that nothing waits on any more: a wait made them, and they go with the last one.
DELETE FROM blockers WHERE blockers.plan_id = CAST(sqlc.arg(plan_id) AS TEXT) AND blockers.kind IN ('task', 'external')
  AND NOT EXISTS (SELECT 1 FROM blocker_waits w WHERE w.blocker_id = blockers.id);

-- name: ListOpenBlockersByPlan :many
-- A plan's open blockers, by the rule in the open_blockers view.
SELECT * FROM open_blockers WHERE plan_id = CAST(sqlc.arg(plan_id) AS TEXT) ORDER BY created_at, id;

-- name: ListOpenBlockersOfTasks :many
-- What holds up a plan's tasks: its own open blockers, and questions and actions in other plans.
SELECT o.* FROM open_blockers o JOIN tasks t ON t.id = o.task_id WHERE t.plan_id = ? ORDER BY o.created_at, o.id, o.task_id;

-- name: TaskHasOpenBlocker :one
-- Whether something still holds up a task, by the rule in the open_blockers view.
SELECT CAST(EXISTS (SELECT 1 FROM open_blockers WHERE task_id = CAST(sqlc.arg(task_id) AS TEXT)) AS INTEGER) AS held;

-- name: ListOpenBlockersByKind :many
-- Open blockers of one kind across every plan, with a row for each task that one holds up.
SELECT * FROM open_blockers WHERE kind = ? ORDER BY created_at, id;

-- name: GetBlockerByID :one
SELECT * FROM blockers WHERE id = ?;

-- name: InsertBlocker :exec
INSERT INTO blockers (id, plan_id, request_id, watched_task_id, slug, title, kind, body, relevant_files, outcome, resolved_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetBlockerSlug :exec
-- A blocker's slug, which the store recomputes at the end of every save. A label, not a content
-- change, so updated_at stays.
UPDATE blockers SET slug = ? WHERE id = ?;

-- name: SetBlockerPriority :exec
-- A blocker's priority, which can change at any time, also once a question is asked. updated_at stays: it guards what
-- the blocker says, and ranking a question mustn't refuse an answer being written or an agent's reply to it.
UPDATE blockers SET priority = ? WHERE id = ?;

-- name: UpdateBlocker :exec
-- plan_id, request_id and watched_task_id never change (deleting the task does, in a trigger), and the slug is set by
-- SetBlockerSlug.
UPDATE blockers SET title = ?, kind = ?, body = ?, relevant_files = ?, outcome = ?, resolved_at = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteBlocker :exec
DELETE FROM blockers WHERE id = ?;

-- name: ListBlockerWaitsByPlan :many
-- Every wait of a plan's tasks and blockers, on a blocker in any plan; oldest first.
SELECT * FROM blocker_waits WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListWaitsOnBlocker :many
-- What a blocker holds up, in any plan.
SELECT * FROM blocker_waits WHERE blocker_id = ? ORDER BY created_at, id;

-- name: ListWaitsOnTask :many
-- What waits on a task, in any plan: the waits on its task blockers.
SELECT w.* FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id WHERE b.watched_task_id = CAST(sqlc.arg(watched_task_id) AS TEXT) ORDER BY w.created_at, w.id;

-- name: GetBlockerWaitByID :one
SELECT * FROM blocker_waits WHERE id = ?;

-- name: InsertBlockerWait :exec
INSERT INTO blocker_waits (id, plan_id, task_id, waiting_blocker_id, blocker_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: DeleteBlockerWait :exec
-- A wait is added or deleted, never changed.
DELETE FROM blocker_waits WHERE id = ?;

-- name: ListWaitsByBlocker :many
-- What a question or an action waits on.
SELECT * FROM blocker_waits WHERE waiting_blocker_id = CAST(sqlc.arg(waiting_blocker_id) AS TEXT) ORDER BY created_at, id;

-- name: ListWaitsByTask :many
-- What a task waits on.
SELECT * FROM blocker_waits WHERE task_id = CAST(sqlc.arg(task_id) AS TEXT) ORDER BY created_at, id;

-- name: GetBlockerBySlug :one
-- A blocker by its plan's slug and its own, such as B1: what markdown names one in another plan by.
SELECT b.* FROM blockers b JOIN plans p ON p.id = b.plan_id
WHERE p.slug = sqlc.arg(plan_slug) AND b.slug = sqlc.arg(blocker_slug);

-- name: ListBlockerSlugsEver :many
-- Every number a plan's questions and actions have had, deleted ones included, so that one isn't used
-- again. change_pending has the rows this command has deleted so far.
SELECT slug FROM blockers WHERE blockers.plan_id = CAST(sqlc.arg(plan_id) AS TEXT)
UNION
SELECT CAST(json_extract(change_items.row, '$.slug') AS TEXT) FROM change_items
WHERE change_items.plan_id = sqlc.arg(plan_id) AND change_items.entity = 'blockers'
UNION
SELECT CAST(json_extract(change_pending.row, '$.slug') AS TEXT) FROM change_pending
WHERE change_pending.plan_id = sqlc.arg(plan_id) AND change_pending.entity = 'blockers';

-- name: ListBlockersByRequest :many
-- A request's questions and actions, oldest first. The UNIQUE (request_id, slug) index finds them.
SELECT * FROM blockers WHERE request_id = ? ORDER BY created_at, id;

-- name: ListRequestBlockerComments :many
-- What was said on a request's blockers, oldest first.
SELECT c.* FROM comments c JOIN blockers b ON b.id = c.blocker_id WHERE b.request_id = ? ORDER BY c.created_at, c.id;

-- name: ListStaleBlockerStatuses :many
-- The plan blockers whose status or step is behind the rest of the row, with what they should be.
SELECT * FROM blockers_stale_status;

-- name: SetBlockerStatus :exec
-- Not a change of the blocker's contents: updated_at stays, and the history records nothing.
UPDATE blockers SET status = ?, step = ?, resolved_at = ?, outcome = ? WHERE id = ?;

-- name: SetDerivedBlockerStatus :exec
-- As SetBlockerStatus, for the columns that follow from the rest.
UPDATE blockers SET status = ?, step = ? WHERE id = ?;

-- name: SetBlockerCheckingUntil :exec
-- Has a blocker checked before the user is asked, until a time (RFC 3339, UTC), or ends that (NULL). Not a change of
-- its contents: updated_at stays, and the history records nothing.
UPDATE blockers SET checking_until = ? WHERE id = ?;

-- name: ListFiled :many
-- The questions and actions that are being checked before the user is asked, oldest first. Uses
-- blockers_checking. One that was replied to or closed meanwhile isn't: the user has it. Nor is one that a copy left to the
-- shared database's server (copied_work).
SELECT id, CAST(plan_id AS TEXT) AS plan_id, slug, created_at, CAST(checking_until AS TEXT) AS checking_until FROM blockers
WHERE checking_until > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') AND plan_id IS NOT NULL AND outcome IS NULL AND resolved_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM copied_work w WHERE w.row_id = blockers.id AND w.row_updated_at = blockers.updated_at) ORDER BY id;
