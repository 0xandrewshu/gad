-- name: ListPhasesByPlan :many
-- Unordered: callers sort by slug in Go (plan.Document.Sort), since SQL can't put 2B before 10.
SELECT * FROM phases WHERE plan_id = ?;

-- name: GetPhaseByID :one
SELECT * FROM phases WHERE id = ?;

-- name: InsertPhase :exec
INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UpdatePhase :exec
UPDATE phases SET slug = ?, title = ?, updated_at = ? WHERE id = ?;

-- name: SetPhaseSlug :exec
-- Moves a slug out of the way during a save that swaps slugs; see store.Save.
UPDATE phases SET slug = ? WHERE id = ?;

-- name: DeletePhase :exec
DELETE FROM phases WHERE id = ?;
