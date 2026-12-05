-- name: NextRequestSlug :one
-- A new request's number: one more than the highest, from 1.
SELECT CAST(COALESCE(MAX(CAST(slug AS INTEGER)), 0) + 1 AS TEXT) AS slug FROM requests;

-- name: InsertRequest :exec
INSERT INTO requests (id, undo_of_id, slug, title, kind, status, body, check_only, new_title, actor, session, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertRequestPlan :exec
INSERT INTO request_plans (id, request_id, plan_id, plan_slug, role, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: InsertRequestTask :exec
INSERT INTO request_tasks (id, request_id, task_id, task_slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListRequests :many
-- Every request, by number.
SELECT * FROM requests ORDER BY CAST(slug AS INTEGER);

-- name: ListRequestPlans :many
-- Every request's plans, sources first, in the order they were given.
SELECT * FROM request_plans ORDER BY request_id, role DESC, id;

-- name: ListRequestTasks :many
SELECT * FROM request_tasks ORDER BY request_id, id;

-- name: OpenRequestOfPlan :many
-- The open requests about a plan: at most one, which Go checks. Uses request_plans_plan_id.
SELECT r.slug FROM request_plans p JOIN requests r ON r.id = p.request_id WHERE p.plan_id = ? AND r.finished_at IS NULL;

-- name: SetRequestStatus :execrows
UPDATE requests SET status = ?, error = ?, finished_at = ?, updated_at = ? WHERE id = ?;

-- name: InsertRequestComment :exec
-- A comment on a request: it has no plan, and no history.
INSERT INTO comments (id, request_id, parent_id, kind, verdict, body, actor, agent, session, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListRequestComments :many
SELECT * FROM comments WHERE request_id = ? ORDER BY created_at, id;

-- name: ListChangeRequests :many
-- The requests that changes were made for, to tell what an undo undoes.
SELECT DISTINCT request_id FROM changes WHERE id IN (sqlc.slice(ids)) AND request_id IS NOT NULL;

-- name: SetRequestCheck :execrows
-- What a check found, once it's done: the proposal, the agent's session, and the status it leads to.
UPDATE requests SET proposal = ?, check_session = ?, status = ?, finished_at = ?, updated_at = ? WHERE id = ?;

-- name: SetRequestPlanVersion :exec
-- The plan's version when a check looked at it.
UPDATE request_plans SET plan_version = ?, updated_at = ? WHERE request_id = ? AND plan_id = ?;

-- name: ListRequestChangeIDs :many
-- The changes made for a request, newest first. Uses changes_request_id.
SELECT id FROM changes WHERE request_id = ? ORDER BY id DESC;

-- name: RequestUndoneBy :one
-- The request whose undo took back a change made for this one, if any. Uses changes_request_id.
SELECT CAST(r.slug AS TEXT) AS slug FROM changes c JOIN changes u ON u.id = c.undone_by JOIN requests r ON r.id = u.request_id
WHERE c.request_id = ? LIMIT 1;

-- name: TouchRequest :exec
-- Marks a request changed, as an answer to its issue does, so that open pages load it again (DataVersion).
UPDATE requests SET updated_at = ? WHERE id = ?;

-- name: PlansOfChanges :many
-- The plans that some changes touched, for a request to undo them. A full scan of change_items, which is rare.
SELECT DISTINCT CAST(plan_id AS TEXT) AS plan_id FROM change_items WHERE change_id IN (sqlc.slice(ids)) AND plan_id IS NOT NULL;
