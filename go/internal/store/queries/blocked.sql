-- Keeping the blocked status in step with blockers. The open rule lives in the open_blockers view.

-- name: ListTasksToUnblock :many
-- Tasks stored as blocked that have at least one blocker and none open: their last blocker has
-- closed (its task finished, or someone resolved it), in any plan. A blocked task with no blockers
-- at all isn't here: it was set by hand (--force) and stays. Resolving a task's wait on a task by
-- hand deletes the wait, so the save that does it unblocks that task itself (syncStatuses).
SELECT t.* FROM tasks t
WHERE t.status = 'blocked'
  AND EXISTS (SELECT 1 FROM blocker_waits w WHERE w.task_id = t.id)
  AND NOT EXISTS (SELECT 1 FROM open_blockers o WHERE o.task_id = t.id)
ORDER BY t.plan_id, t.id;

-- name: ListBlockedWithoutOpenBlocker :many
-- A plan's tasks stored as blocked with no open blocker: an invalid status, which
-- `plans get` warns about.
SELECT t.* FROM tasks t
WHERE t.plan_id = ? AND t.status = 'blocked'
  AND NOT EXISTS (SELECT 1 FROM open_blockers o WHERE o.task_id = t.id)
ORDER BY t.id;

-- name: CountOpenBlockersByPlan :many
-- `gad plans list`'s open_blockers: how many each plan has; a plan with none has no row.
SELECT CAST(plan_id AS TEXT) AS plan_id, COUNT(DISTINCT id) AS n FROM open_blockers WHERE plan_id IS NOT NULL GROUP BY plan_id;

-- name: TaskHasLog :one
-- Whether a task has a Work Log entry: unblocking returns it to in_progress if so, else todo
--.
SELECT EXISTS (SELECT 1 FROM notes WHERE task_id = ? AND kind = 'log');

-- name: SetTaskStatus :exec
-- The sync's status change; updated_at moves, as for any content change. A new status clears where the task was
-- recorded as worked, as a save does: gad sees the new work.
UPDATE tasks SET status = sqlc.arg(status), updated_at = sqlc.arg(updated_at),
  worked_in_workspace_id = CASE WHEN status = sqlc.arg(status) THEN worked_in_workspace_id END,
  worked_in_at = CASE WHEN status = sqlc.arg(status) THEN worked_in_at END
WHERE id = sqlc.arg(id);

-- name: TouchPlan :exec
-- Moves a plan's updated_at when the sync changed one of its tasks, so it still covers them.
UPDATE plans SET updated_at = ? WHERE id = ?;
