package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gad/internal/ops"
	"gad/internal/store"
)

// migrateOut is what gad db migrate prints.
type migrateOut struct {
	DB       string `json:"db"`
	From     int64  `json:"from"`     // the database's version before
	To       int64  `json:"to"`       // and after
	Migrated bool   `json:"migrated"` // false when it had nothing to do, or with --check
	Pending  bool   `json:"pending"`  // there's something to do: with --check, what it would do
	Backup   string `json:"backup"`   // the backup from before, as gad db backup-restore names it; "" when none was made
	Restore  string `json:"restore"`  // the command that puts the backup's plans back, with this gad's migrations
	// GoBack is how to go back to a gad from before, which refuses the migrated database, so can't restore it itself:
	// stop every gad, and copy the backup over the database by hand.
	GoBack string `json:"go_back"`
}

// runMigrate is gad db migrate: it applies this gad's migrations to the database, after a backup, and says how to go
// back. It's how a prerelease migrates the shared database, which it doesn't do by itself: its migrations can still
// change, and every older gad refuses the database once they're applied. It creates a database that isn't there, at
// this gad's version: for a prerelease on a machine that has none yet.
func runMigrate(env Env, args []string) int {
	fs := newFlagSet(env, "gad db migrate")
	dbPath := dbFlag(env, fs)
	asJSON := jsonFlag(fs)
	check := fs.Bool("check", false, "only say whether there's something to migrate; change nothing")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "db migrate: takes no arguments")
	}
	path := *dbPath
	if err := noServer(env, path); err != nil {
		return fail(env, "db migrate: %v", err)
	}
	fi, err := os.Stat(path)
	missing := errors.Is(err, os.ErrNotExist) || err == nil && fi.Size() == 0
	if err != nil && !missing {
		return fail(env, "db migrate: %v", err)
	}
	if missing && *check {
		known, err := store.Known()
		if err != nil {
			return fail(env, "db migrate: %v", err)
		}
		return env.writeMigrate(*asJSON, migrateOut{DB: path, To: known, Pending: true})
	}
	if missing {
		if err := mayCreateAs(env, path, true); err != nil {
			return fail(env, "db migrate: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fail(env, "db migrate: create the database's directory: %v", err)
		}
	}
	ctx := context.Background()
	var have, known int64
	if missing {
		have, known = 0, 1 // anything below known: OpenIf creates it, at this gad's version
	} else if have, known, err = store.Version(ctx, path); err != nil {
		return fail(env, "db migrate: read the version of %s: %v", path, err)
	}
	if have > known {
		return fail(env, "db migrate: %v", env.tooNew(&store.NewerError{Path: path, Have: have, Known: known}))
	}
	out := migrateOut{DB: path, From: have, To: have, Pending: have < known}
	if *check {
		out.To = known
		return env.writeMigrate(*asJSON, out)
	}
	if have < known {
		st, err := store.OpenIf(ctx, path, func(from, to int64) error { return mayMigrate(env, path, from, to, true) }, backupOptions(env, path))
		if err != nil {
			return fail(env, "db migrate: %v", env.tooNew(err))
		}
		if b := st.Backup(); b != "" {
			out.Backup = store.BackupName(path, b)
			// With the database always named: gad update runs this elsewhere, where the default can be another one.
			db := ops.ShellArg(path)
			if env.Config != nil && sameFile(path, env.Config.SharedDB) {
				db = globalDB
			}
			out.Restore = "gad db backup-restore " + ops.ShellArg(out.Backup) + " --db " + db
			p := ops.ShellArg(path)
			out.GoBack = "stop every gad (gad daemon stop), then: rm -f " + ops.ShellArg(path+"-wal") + " " + ops.ShellArg(path+"-shm") +
				" && cp " + ops.ShellArg(b) + " " + p
		}
		if err := st.Close(); err != nil {
			return fail(env, "db migrate: %v", err)
		}
		if known, _, err = store.Version(ctx, path); err != nil {
			return fail(env, "db migrate: read the version of %s: %v", path, err)
		}
		out.To, out.Migrated, out.Pending = known, true, false
	}
	return env.writeMigrate(*asJSON, out)
}

func (env Env) writeMigrate(asJSON bool, out migrateOut) int {
	return output(env, presented(asJSON, out, func(w io.Writer, m migrateOut) error {
		if m.Pending && m.From == 0 {
			_, err := fmt.Fprintf(w, "%s doesn't exist: gad db migrate would create it.\n", m.DB)
			return err
		}
		if m.Pending {
			_, err := fmt.Fprintf(w, "%s is at version %d, and this gad needs %d: gad db migrate would migrate it.\n", m.DB, m.From, m.To)
			return err
		}
		if !m.Migrated {
			_, err := fmt.Fprintf(w, "%s is up to date, at version %d.\n", m.DB, m.From)
			return err
		}
		if m.From == 0 {
			_, err := fmt.Fprintf(w, "Created %s, at version %d.\n", m.DB, m.To)
			return err
		}
		if _, err := fmt.Fprintf(w, "Migrated %s from version %d to %d.\n", m.DB, m.From, m.To); err != nil {
			return err
		}
		if m.Backup == "" {
			return nil
		}
		// A section each, with a blank line between, and each command on a line of its own.
		stop, steps, ok := strings.Cut(m.GoBack, ", then: ")
		if !ok {
			stop, steps = "", m.GoBack
		} else {
			stop = ", " + stop
		}
		_, err := fmt.Fprintf(w, "\nThe backup from before is %s.\n\nTo go back to a gad from before, which refuses this database%s, then run:\n  %s\n\n"+
			"To put the backup's plans back with this gad instead, at its version, run:\n  %s\n", m.Backup, stop, steps, m.Restore)
		return err
	}))
}
