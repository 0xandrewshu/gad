package cli

import (
	"context"
	"errors"

	"gad/internal/store"
)

// gad db backup-ls and backup-restore list and restore the copies that gad makes of its database

// runListBackups prints the backups beside the database. It doesn't open the database, which may be gone.
func runListBackups(env Env, args []string) int {
	fs := newFlagSet(env, "gad db backup-ls")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "db backup-ls: takes no arguments")
	}
	all, err := store.Backups(*dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, encodeIndented(map[string]any{"backups": all}))
}

type restoreOut struct {
	Restored string  `json:"restored"`
	Plans    int     `json:"plans"`
	Saved    *string `json:"saved"`
}

// runRestoreBackup replaces the database's content with a backup's.
func runRestoreBackup(env Env, args []string) int {
	fs := newFlagSet(env, "gad db backup-restore")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "db backup-restore: want one <name>, from gad db backup-ls")
	}
	ctx := context.Background()
	// Checked before the database is opened, which would create a missing one.
	plans, err := store.CheckBackup(ctx, *dbPath, pos[0])
	if err != nil {
		return fail(env, "%v (gad db backup-ls shows them)", err)
	}
	out := restoreOut{Restored: pos[0], Plans: plans}
	if !*dryRun {
		st, err := openStore(env, *dbPath)
		if err != nil {
			return fail(env, "%v", err)
		}
		saved, n, err := st.Restore(ctx, pos[0])
		if err = errors.Join(err, st.Close()); err != nil {
			return fail(env, "%v", err)
		}
		out.Plans = n
		if saved != "" {
			out.Saved = &saved
		}
	}
	if code := output(env, encodeIndented(out)); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}
