package db

import "context"

// The savepoint's statements: fixed, as sqlc's named queries are.
const (
	savepoint           = "SAVEPOINT gad_try"
	rollbackToSavepoint = "ROLLBACK TO gad_try"
	releaseSavepoint    = "RELEASE gad_try"
)

// Savepoints for Tx.Try, written by hand: sqlc skips SAVEPOINT, ROLLBACK TO and RELEASE. sqlc writes only its own
// *.sql.go files, so it leaves this one alone.

// Savepoint starts what RollbackToSavepoint can take back alone.
func (q *Queries) Savepoint(ctx context.Context) error {
	_, err := q.db.ExecContext(ctx, savepoint)
	return err
}

// RollbackToSavepoint takes back what was written since Savepoint. ReleaseSavepoint still has to end it.
func (q *Queries) RollbackToSavepoint(ctx context.Context) error {
	_, err := q.db.ExecContext(ctx, rollbackToSavepoint)
	return err
}

// ReleaseSavepoint ends the savepoint, keeping what was written since.
func (q *Queries) ReleaseSavepoint(ctx context.Context) error {
	_, err := q.db.ExecContext(ctx, releaseSavepoint)
	return err
}
