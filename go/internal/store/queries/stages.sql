-- The stages of the runs that gad itself starts. The live one is the claim on what the run is about.

-- name: InsertRunStage :exec
INSERT INTO run_stages (id, plan_id, machine_id, entity, row_id, session, batch, kind, stage, model, effort, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: EndRunStage :execrows
-- Ends a run's live stage. No row when another run has the thing now, or the stage has ended.
UPDATE run_stages SET ended_at = sqlc.arg(ended_at), outcome = sqlc.arg(outcome), note = sqlc.arg(note), updated_at = sqlc.arg(ended_at)
WHERE entity = sqlc.arg(entity) AND row_id = sqlc.arg(row_id) AND kind = sqlc.arg(kind) AND session = sqlc.arg(session) AND ended_at IS NULL;

-- name: ListLiveRunStages :many
-- The live stages of every run of a kind, few: run_stages_live has only those.
SELECT * FROM run_stages WHERE entity = ? AND kind = ? AND ended_at IS NULL ORDER BY id;

-- name: LastRunStage :one
-- The stage that began last on one thing, through the run_stages_row index.
SELECT * FROM run_stages WHERE entity = ? AND row_id = ? AND kind = ? ORDER BY id DESC LIMIT 1;

-- name: LoseRunStages :exec
-- The live stages of one thing, of any run: their server went away, or another run has what they're about.
UPDATE run_stages SET ended_at = sqlc.arg(ended_at), outcome = 'lost', updated_at = sqlc.arg(ended_at)
WHERE entity = sqlc.arg(entity) AND row_id = sqlc.arg(row_id) AND ended_at IS NULL;

-- name: ListPlanRunStages :many
-- Every stage of the runs about a plan's questions and actions, oldest first, through run_stages_plan_id.
SELECT * FROM run_stages WHERE plan_id = ? ORDER BY id;

-- name: ListRowRunStages :many
-- Every stage of the runs about one thing, oldest first, through run_stages_row.
SELECT * FROM run_stages WHERE entity = ? AND row_id = ? ORDER BY id;

-- name: ListAllLiveRunStages :many
-- The live stages of every run there is, oldest first, few as in ListLiveRunStages. Without the index's name SQLite reads
-- every stage there ever was, to save itself a sort, and an open page asks this every 2 seconds.
SELECT * FROM run_stages INDEXED BY run_stages_live WHERE ended_at IS NULL ORDER BY id;

-- name: SetStageClaudeSession :exec
-- Which Claude Code session does the work of a run's live stages: a review of several questions has one for each.
UPDATE run_stages SET claude_session = sqlc.arg(claude_session), updated_at = sqlc.arg(updated_at)
WHERE session = sqlc.arg(session) AND ended_at IS NULL;
