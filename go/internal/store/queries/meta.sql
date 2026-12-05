-- name: CountPlans :one
SELECT count(*) FROM plans;

-- name: QuickCheck :one
-- What is wrong with the database file, or ok. For a backup, before it is restored.
SELECT quick_check FROM pragma_quick_check LIMIT 1;
