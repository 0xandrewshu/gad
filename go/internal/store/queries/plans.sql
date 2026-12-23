-- name: GetPlanByID :one
SELECT * FROM plans WHERE id = ?;

-- name: GetPlanBySlug :one
SELECT * FROM plans WHERE slug = ?;

-- name: InsertPlan :exec
INSERT INTO plans (id, slug, title, objective, status, created_at, inserted_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePlan :exec
-- Leaves status alone: the markdown has no line for it, so a push or a whole-document update
-- can't reset a closed plan to active. Only `plans update` with a status sets it.
UPDATE plans SET slug = ?, title = ?, objective = ?, created_at = ?, updated_at = ?
WHERE id = ?;

-- name: SetPlanSections :exec
-- A save's Project Background and Agent Instructions, as markdown without their headings; NULL for none. The plan's
-- updated_at is the save's to set, with the rest of the plan.
UPDATE plans SET background = ?, instructions = ? WHERE id = ?;

-- name: SetPlanStatus :exec
-- Tx.SetPlanStatus, for `gad plans update` with a status; a save never changes it.
UPDATE plans SET status = ?, updated_at = ? WHERE id = ?;

-- name: SetPlanTags :exec
-- Tx.SetPlanTags, for `gad plans update` with tags and `gad plans tag`; a save never changes them.
UPDATE plans SET tags = ?, updated_at = ? WHERE id = ?;

-- name: SetPlanPriority :exec
-- Tx.SetPlanPriority, for `gad plans update` with a priority and the page's control; a save never changes it.
UPDATE plans SET priority = ?, updated_at = ? WHERE id = ?;

-- name: SetPlanHumanReview :exec
-- Tx.SetPlanReview: when the user last reviewed the plan, NULL to clear it. Not a change to the plan's contents, so
-- updated_at stays; the history records it.
UPDATE plans SET last_human_review_at = ? WHERE id = ?;

-- name: SetPlanAIReview :exec
-- Tx.SetPlanReview: when an AI review of the plan last finished, and its model; NULL clears both. updated_at stays,
-- as for SetPlanHumanReview.
UPDATE plans SET last_ai_review_at = ?, last_ai_review_model = ? WHERE id = ?;

-- name: SetPlanOrigin :exec
-- Where the plan was first stored: set once, so a plan that has a repo keeps it. updated_at stays, since the
-- plan's contents didn't change.
UPDATE plans SET repo = ?, branch = ?, worktree = ? WHERE id = ? AND repo IS NULL;

-- name: UpdatePlanOrigin :exec
-- gad plans update with repo, branch or worktree: where the plan belongs, changed by hand. A content change: updated_at
-- moves, and the history records it.
UPDATE plans SET repo = ?, branch = ?, worktree = ?, updated_at = ? WHERE id = ?;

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

-- name: ListPlanWorkspaces :many
-- The workspaces that worked on each plan: where an agent started on its tasks or questions, or started or finished a task
-- with gad tasks start or finish, with when it last did; and where someone recorded a task was worked when gad didn't see
-- it, at the time recorded, else when the task last changed. Not where a plan was only stored or edited.
SELECT plan_id, workspace_id, CAST(MAX(at) AS TEXT) AS last_at FROM (
  SELECT r.plan_id AS plan_id, r.workspace_id AS workspace_id, r.created_at AS at FROM runs r
  WHERE r.plan_id IS NOT NULL AND r.workspace_id IS NOT NULL
  UNION ALL
  SELECT i.plan_id, c.workspace_id, c.created_at FROM changes c JOIN change_items i ON i.change_id = c.id
  WHERE c.command IN ('tasks start', 'tasks finish') AND c.workspace_id IS NOT NULL AND i.entity = 'tasks'
  UNION ALL
  SELECT t.plan_id, t.worked_in_workspace_id, COALESCE(t.worked_in_at, t.updated_at) FROM tasks t
  WHERE t.worked_in_workspace_id IS NOT NULL
)
GROUP BY plan_id, workspace_id
ORDER BY plan_id, last_at DESC;

-- name: ListYours :many
-- Each open question and action for the user whose turn it is: it doesn't wait on a task or another blocker that's
-- still open. By plan, then number.
SELECT DISTINCT b.plan_id, b.slug, b.kind, b.title, r.priority FROM open_blockers b
JOIN blockers r ON r.id = b.id
WHERE b.kind IN ('user_question', 'user_action') AND b.status IN ('open', 'ready')
  AND NOT EXISTS (
    SELECT 1 FROM blocker_waits w WHERE w.waiting_blocker_id = b.id AND w.blocker_id IN (SELECT o.id FROM open_blockers o))
ORDER BY b.plan_id, b.slug;

-- name: CountBlockerRowsByPlan :many
-- How many rows the Blockers page has for each plan: its questions and actions that are open, or have a reply that isn't
-- sent. Unlike ListYours, one with such a reply counts also when it has come to wait on something, as the page lists it.
SELECT CAST(plan_id AS TEXT) AS plan_id, COUNT(DISTINCT id) AS n FROM open_blockers
WHERE plan_id IS NOT NULL AND kind IN ('user_question', 'user_action') AND status IN ('open', 'ready')
GROUP BY plan_id;

-- name: ListPlanStatuses :many
-- A plan's status after each change to its row, newest first, with when: Tx.PausedSince. The plan's own rows are a
-- few of its items, which change_items_plan_change finds by plan_id.
SELECT CAST(COALESCE(json_extract(row, '$.status'), '') AS TEXT) AS status, created_at FROM change_items
WHERE plan_id = ? AND entity = 'plans' AND row_id = plan_id
ORDER BY change_id DESC, id DESC;
