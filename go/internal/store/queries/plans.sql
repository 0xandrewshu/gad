-- name: GetPlanByID :one
SELECT * FROM plans WHERE id = ?;

-- name: GetPlanBySlug :one
SELECT * FROM plans WHERE slug = ?;

-- name: InsertPlan :exec
INSERT INTO plans (id, slug, title, objective, status, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePlan :exec
-- Leaves status alone: the markdown has no line for it, so a push or a whole-document update
-- can't reset an archived plan to active. Only `plans update` with a status sets it.
UPDATE plans SET slug = ?, title = ?, objective = ?, created_at = ?, updated_at = ?
WHERE id = ?;

-- name: SetPlanStatus :exec
-- Tx.SetPlanStatus, for `gad plans update` with a status; a save never changes it.
UPDATE plans SET status = ?, updated_at = ? WHERE id = ?;

-- name: SetPlanOrigin :exec
-- Where the plan was first stored: set once, so a plan that has a repo keeps it. updated_at stays, since the
-- plan's contents didn't change.
UPDATE plans SET repo = ?, branch = ?, worktree = ? WHERE id = ? AND repo IS NULL;

-- name: ListPlans :many
-- Oldest first by the **Created** date (YYYY-MM-DD sorts correctly as text); plans without one
-- last; ties by slug. No index: a full scan of plans is cheap at the expected size (hundreds).
SELECT * FROM plans ORDER BY created_at IS NULL, created_at, slug;

-- name: CountTasksByPlan :many
-- `gad plans list`'s counts: Task List rows (tasks and decisions, not Future to-dos) per plan and status, in
-- one pass over tasks rather than loading each plan. Uses the UNIQUE (plan_id, slug) index's order.
SELECT plan_id, status, COUNT(*) AS n FROM tasks WHERE kind <> 'todo' GROUP BY plan_id, status;

-- name: DeletePlan :execrows
-- Its phases and tasks go with it (ON DELETE CASCADE).
DELETE FROM plans WHERE id = ?;
