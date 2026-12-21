package cli

import (
	"context"
	"errors"
	"fmt"

	"gad/internal/store"
)

// gad db backup makes a copy of the database; backup-ls and backup-restore list and restore it, and the ones gad
// makes by itself.

// backupOptions is the config's settings for the backups of the database at path. Only the shared one's go to
// db.backup_folder: there, the backups of another gad.db, such as a checkout's, would have the same names.
func backupOptions(env Env, path string) store.BackupOptions {
	o := store.BackupOptions{
		Warn: func(msg string) { fmt.Fprintf(env.Stderr, "gad: warning: %s\n", msg) }, //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if env.Config == nil {
		return o
	}
	o.MaxAuto, o.MaxManual = env.Config.Backups.MaxAuto, env.Config.Backups.MaxManual
	if shared, err := isShared(env, path); err == nil && shared {
		o.Folder = env.Config.Backups.Folder
	}
	return o
}

type backupOut struct {
	Backup  store.BackupFile `json:"backup"`
	Count   int              `json:"count"`
	Limit   int              `json:"limit"`
	Deleted []string         `json:"deleted"`
}

// runBackup makes a manual backup. It doesn't open the database as a Store, which could create or upgrade it.
func runBackup(env Env, args []string) int {
	fs := newFlagSet(env, "gad db backup")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "db backup: want at most one <suffix>")
	}
	if len(pos) == 1 && pos[0] == "" {
		return usageError(env, "db backup: the <suffix> is empty; leave it out for none")
	}
	if err := noServer(env, *dbPath); err != nil {
		return fail(env, "%v", err)
	}
	o := backupOptions(env, *dbPath)
	r, err := store.ManualBackup(context.Background(), *dbPath, argAt(pos, 0), o, *dryRun)
	if err != nil {
		return fail(env, "db backup: %v", err)
	}
	if msg := backupsLeft(r); msg != "" {
		o.Warn(msg)
	}
	out, err := encoded(encodeIndented(backupOut{r.Backup, r.Count, r.Limit, r.Deleted}))
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !*dryRun, "see the backups with: gad db backup-ls"); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}

// backupsLeft warns once the manual backups fill 60% of their limit; "" before that.
func backupsLeft(r store.ManualBackupResult) string {
	switch {
	case r.Count >= r.Limit:
		return fmt.Sprintf("%d of %d manual backups: the next one deletes the oldest, %s. To keep more, set db.max_manual_backups in the global config",
			r.Count, r.Limit, r.Oldest)
	case r.Count*10 >= r.Limit*6:
		return fmt.Sprintf("%d of %d manual backups: past %d, each new one deletes the oldest. To keep more, set db.max_manual_backups in the global config",
			r.Count, r.Limit, r.Limit)
	}
	return ""
}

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
	all, err := store.Backups(*dbPath, backupOptions(env, *dbPath))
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
	o := backupOptions(env, *dbPath)
	file, plans, err := store.CheckBackup(ctx, *dbPath, pos[0], o)
	if err != nil {
		return fail(env, "%v (gad db backup-ls shows them)", err)
	}
	o.Restoring = file // opening the database can upgrade it, which makes a backup and deletes older ones
	out := restoreOut{Restored: pos[0], Plans: plans}
	if !*dryRun {
		st, err := openStoreWith(env, *dbPath, o)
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
