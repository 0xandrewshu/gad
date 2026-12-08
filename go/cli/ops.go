package cli

import (
	"bytes"
	"context"
	"errors"
	"io"

	"gad/internal/ops"
	"gad/internal/store"
)

// A command runs an operation of internal/ops in a store transaction and prints what it returns.
// These connect the two: what the operation takes from Env, its errors' exit codes, and running it.

// deps is what an operation takes from env: its clock and its IDs. Its warnings go through the
// store's warn hook (openStore).
func (env Env) deps() ops.Deps {
	return ops.Deps{Now: env.Now, NewID: env.NewID}
}

// failOp prints an operation's error and returns the exit code its kind calls for.
func failOp(env Env, err error) int {
	switch {
	case errors.Is(err, ops.ErrUsage):
		return usageError(env, "%v", err)
	case errors.Is(err, ops.ErrNeedsFix):
		fail(env, "%v", err)
		return ExitFix
	}
	return fail(env, "%v", err)
}

// viewOp opens the existing database and runs op in a read transaction. what and id name the
// missing thing when there's no database. On failure it has printed the error, and ok is false.
func viewOp[I, O any](env Env, dbPath, what, id string, op func(context.Context, *store.Tx, ops.Deps, I) (O, error), in I) (out O, code int, ok bool) {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return out, code, false
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	ctx := context.Background()
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		out, err = op(ctx, tx, env.deps(), in)
		return err
	})
	if err != nil {
		return out, failOp(env, err), false
	}
	return out, ExitOK, true
}

// writeOp opens the existing database and runs op in one store.Update (store.DryRun with
// --dry-run). encode is what it prints: encoded before the commit, so a failed encode saves
// nothing, and written after it; if the write fails, hint says how to see the saved result.
func writeOp[I, O any](env Env, dbPath string, dryRun bool, what, id, hint string,
	op func(context.Context, *store.Tx, ops.Deps, I) (O, error), in I, encode func(io.Writer, O) error,
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var buf *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) error {
		out, err := op(ctx, tx, env.deps(), in)
		if err != nil {
			return err
		}
		buf, err = encoded(func(w io.Writer) error { return encode(w, out) })
		return err
	})
	if err != nil {
		return failOp(env, err)
	}
	if code := writeSaved(env, buf, !dryRun, hint); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// hasDatabase reports whether there's a database at dbPath, for a command across plans that has
// nothing to say without one and shouldn't create it. On another error it has printed it, and
// code is its exit code.
func hasDatabase(env Env, dbPath string) (bool, int) {
	st, err := openExisting(env, dbPath)
	if errors.Is(err, errNoDB) {
		return false, ExitOK
	}
	if err != nil {
		return false, fail(env, "%v", err)
	}
	st.Close() //nolint:errcheck // only checked that it exists
	return true, ExitOK
}

// indented encodes v as indented JSON, as encodeIndented does, for writeOp.
func indented[O any](w io.Writer, v O) error { return encodeIndented(v)(w) }
