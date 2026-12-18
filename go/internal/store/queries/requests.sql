-- name: NextRequestSlug :one
-- A new request's number: one more than the highest, from 1.
SELECT CAST(COALESCE(MAX(CAST(slug AS INTEGER)), 0) + 1 AS TEXT) AS slug FROM requests;

-- name: InsertRequest :exec
INSERT INTO requests (id, undo_of_id, slug, title, kind, status, body, action, check_only, new_title, folders, actor, session, created_at, updated_at, step, priority)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertRequestPlan :exec
INSERT INTO request_plans (id, request_id, plan_id, plan_slug, role, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListRequests :many
-- Every request, by number.
SELECT * FROM requests ORDER BY CAST(slug AS INTEGER);

-- name: ListRequestPlans :many
-- Every request's plans, sources first, in the order they were given.
SELECT * FROM request_plans ORDER BY request_id, role DESC, id;

-- name: OpenRequestOfPlan :many
-- The open requests about a plan, which Go checks: several in words, or one other. A failed one, or one with drafts,
-- waits on the user and doesn't count, as in older history. Uses request_plans_plan_id.
SELECT r.slug, r.kind FROM request_plans p JOIN requests r ON r.id = p.request_id WHERE p.plan_id = ? AND p.role <> 'removed' AND r.finished_at IS NULL AND NOT (r.status = 'open' AND coalesce(r.step, '') IN ('draft', 'failed', 'reopened'));

-- name: SetRequestStatus :execrows
UPDATE requests SET status = ?, step = ?, error = ?, finished_at = ?, updated_at = ? WHERE id = ?;

-- name: SetRequestPriority :exec
-- Leaves updated_at alone: it guards a check under way, which a new priority doesn't make stale. DataVersion has it instead.
UPDATE requests SET priority = ? WHERE id = ?;

-- name: InsertRequestComment :exec
-- A comment on a request: it has no plan, and no history.
INSERT INTO comments (id, request_id, parent_id, kind, verdict, body, actor, agent, session, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListRequestComments :many
SELECT * FROM comments WHERE request_id = ? ORDER BY created_at, id;

-- name: ListChangeRequests :many
-- The requests that changes were made for, to tell what an undo undoes.
SELECT DISTINCT request_id FROM changes WHERE id IN (sqlc.slice(ids)) AND request_id IS NOT NULL;

-- name: SetRequestTitle :exec
-- The title the first check gave a request that the user gave none.
UPDATE requests SET title = ?, updated_at = ? WHERE id = ?;

-- name: SetRequestCheck :execrows
-- What a check found, once it's done: the proposal, the agent's session, and the status it leads to.
UPDATE requests SET proposal = ?, check_session = ?, status = ?, step = ?, finished_at = ?, updated_at = ? WHERE id = ?;

-- name: ClearRequestProposal :exec
-- A reopened request has no proposal to carry out: the next check makes its own.
UPDATE requests SET proposal = NULL WHERE id = ?;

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

-- name: TouchRequestOfComment :exec
-- Moves updated_at of the request a comment is on, itself or through its blocker, so a check that read the comment
-- before an edit isn't saved (SaveCheck). A plan's comment has none, and changes nothing.
UPDATE requests SET updated_at = sqlc.arg(updated_at)
WHERE id = (SELECT coalesce(c.request_id, b.request_id) FROM comments c LEFT JOIN blockers b ON b.id = c.blocker_id WHERE c.id = sqlc.arg(comment_id));

-- name: TouchRequestOfArtifact :exec
-- Moves updated_at of the request an artifact is on, so that open pages load its new text (DataVersion). A plan's
-- artifact has none, and changes nothing.
UPDATE requests SET updated_at = sqlc.arg(updated_at)
WHERE id = (SELECT a.request_id FROM artifacts a WHERE a.id = sqlc.arg(artifact_id));

-- name: TouchRequest :exec
-- Marks a request changed, as an answer to its issue does, so that open pages load it again (DataVersion).
UPDATE requests SET updated_at = ? WHERE id = ?;

-- name: PlansOfChanges :many
-- The plans that some changes touched, for a request to undo them. A full scan of change_items, which is rare.
SELECT DISTINCT CAST(plan_id AS TEXT) AS plan_id FROM change_items WHERE change_id IN (sqlc.slice(ids)) AND plan_id IS NOT NULL;

-- name: InsertRequestTask :exec
-- A task that a spin-off moves, by ID, with its number when it was asked.
INSERT INTO request_tasks (id, request_id, task_id, task_slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListRequestTasks :many
-- A spin-off's tasks, in the order they were given. Uses the UNIQUE (request_id, task_id) index.
SELECT * FROM request_tasks WHERE request_id = ? ORDER BY created_at, id;

-- name: SetRequestPlanRole :exec
-- A plan taken off a request keeps its row, with role removed, so a check can't link it again.
UPDATE request_plans SET role = ?, updated_at = ? WHERE request_id = ? AND plan_id = ?;
