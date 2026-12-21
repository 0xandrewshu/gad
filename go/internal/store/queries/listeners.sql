-- name: SeeListener :exec
-- The wait says it is waiting (gad inbox wait): one row per session. seen_at moves every time; updated_at only when the
-- row's contents change.
INSERT INTO listeners (id, slug, title, repo, directory, agent, seen_at, created_at, updated_at)
VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?7, ?7)
ON CONFLICT (slug) DO UPDATE SET
  seen_at = excluded.seen_at,
  updated_at = CASE WHEN listeners.title <> excluded.title OR listeners.repo <> excluded.repo
    OR listeners.directory IS NOT excluded.directory OR listeners.agent IS NOT excluded.agent
    THEN excluded.updated_at ELSE listeners.updated_at END,
  title = excluded.title, repo = excluded.repo, directory = excluded.directory, agent = excluded.agent;

-- name: DeleteOldListeners :exec
-- Rows not seen since the cutoff: a day after the last time, the session is taken to be gone.
DELETE FROM listeners WHERE seen_at < ?;

-- name: ListListeners :many
-- The listeners of some repos seen since the cutoff, most recently seen first (the page's indicator). The rows of older
-- ones stay until another session waits (DeleteOldListeners).
SELECT slug, title, repo, directory, agent, seen_at FROM listeners WHERE seen_at >= sqlc.arg(since) AND repo IN (sqlc.slice(repos)) ORDER BY seen_at DESC, slug;

-- name: ListAllListeners :many
-- Every listener seen since the cutoff, for the top bar on a list of plans.
SELECT slug, title, repo, directory, agent, seen_at FROM listeners WHERE seen_at >= sqlc.arg(since) ORDER BY seen_at DESC, slug;
