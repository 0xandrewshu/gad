-- Agent runs sent to a client machine (migration 00019).

-- name: InsertJob :exec
INSERT INTO agent_jobs (id, plan_id, entity, row_id, machine_id, kind, comment_id, sent_updated_at, take_over, ended_at, error, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: EndJobs :exec
-- Whatever is live for one thing: it's sent again, stopped or done.
UPDATE agent_jobs SET ended_at = ?, updated_at = ? WHERE entity = ? AND row_id = ? AND ended_at IS NULL;

-- name: PollingMachines :many
-- The machines whose daemon polled since a time, and may still run things. A server has a handful of machines.
SELECT id, title FROM machines WHERE polled_at >= ? AND revoked_at IS NULL ORDER BY id;

-- name: AnyDaemon :one
-- Whether client daemons are in use here at all.
SELECT EXISTS (SELECT 1 FROM machines WHERE polled_at IS NOT NULL AND revoked_at IS NULL) AS found;

-- name: PlanMachines :many
-- The machines that changed a plan, the latest first. What was done on the page, or by an agent the server ran, doesn't
-- count: both are recorded on the server's machine, with the command serve.
SELECT c.machine_id FROM change_items i JOIN changes c ON c.id = i.change_id
WHERE i.plan_id = ? AND c.machine_id IS NOT NULL AND c.command NOT IN ('serve', 'baseline')
GROUP BY c.machine_id ORDER BY max(c.id) DESC;

-- name: SeePoll :exec
-- A daemon's poll. Not a change to what the machine is, so updated_at stays.
UPDATE machines SET polled_at = ? WHERE id = ?;

-- name: GetJob :one
SELECT * FROM agent_jobs WHERE id = ?;

-- name: LiveJobs :many
-- Every live job, oldest first. They're few: each is one the user is waiting for.
SELECT * FROM agent_jobs WHERE ended_at IS NULL ORDER BY id;

-- name: ClaimJob :exec
UPDATE agent_jobs SET claimed_at = ?, seen_at = ?, updated_at = ? WHERE id = ?;

-- name: SeeJob :exec
UPDATE agent_jobs SET seen_at = ? WHERE id = ?;

-- name: EndJob :exec
UPDATE agent_jobs SET ended_at = ?, error = ?, updated_at = ? WHERE id = ? AND ended_at IS NULL;

-- name: SilentMachine :one
-- A machine's name, and when its daemon last polled.
SELECT title, polled_at FROM machines WHERE id = ?;

-- name: PlanJobs :many
-- What was sent from a plan's blockers, oldest first, with each blocker's number and state now. The page shows the
-- latest one of each.
SELECT sqlc.embed(j), b.slug, b.status, b.step FROM agent_jobs j JOIN blockers b ON b.id = j.row_id
WHERE j.plan_id = ? AND j.entity = 'blockers' ORDER BY j.id;

-- name: TriedJobs :many
-- What was sent for one row as it stood (its updated_at when sent), the first first: the machines tried so far, and why
-- each one came back. A send with no machine has none.
SELECT machine_id, error FROM agent_jobs WHERE entity = ? AND row_id = ? AND sent_updated_at = ? AND ended_at IS NOT NULL ORDER BY id;

-- name: LastPlanJobEnd :one
-- When the last of a plan's jobs of these kinds ended, "" for none: a job that waited for it (one review or Other run
-- of a plan at a time) has had its claim deadline only since then. agent_jobs_plan_id finds them.
SELECT CAST(COALESCE(MAX(ended_at), '') AS TEXT) AS ended_at FROM agent_jobs
WHERE plan_id = sqlc.arg(plan_id) AND kind IN (sqlc.slice(kinds)) AND ended_at IS NOT NULL;

-- name: EndJobStage :exec
-- The live stage of one job's run. Another run can have the thing by now, whose stage goes on.
UPDATE run_stages SET ended_at = sqlc.arg(ended_at), outcome = sqlc.arg(outcome), note = sqlc.arg(note), updated_at = sqlc.arg(ended_at)
WHERE entity = sqlc.arg(entity) AND row_id = sqlc.arg(row_id) AND session = sqlc.arg(session) AND ended_at IS NULL;

-- name: EndJobStages :exec
-- The live stage of the runs of one thing's jobs, whose session is "serve-" and the job's ID.
UPDATE run_stages SET ended_at = sqlc.arg(ended_at), outcome = sqlc.arg(outcome), note = sqlc.arg(note), updated_at = sqlc.arg(ended_at)
WHERE run_stages.entity = sqlc.arg(entity) AND run_stages.row_id = sqlc.arg(row_id) AND run_stages.ended_at IS NULL
AND run_stages.session IN (SELECT 'serve-' || j.id FROM agent_jobs j WHERE j.entity = sqlc.arg(entity) AND j.row_id = sqlc.arg(row_id));
