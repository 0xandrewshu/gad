package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
)

// The three migrations that 00002_release_v0_23_0.sql folds together, as they were before the fold. A database that
// ran them is renumbered by hand (docs/guidelines/schema.md, "Migrations"); these tests check that the folded one,
// and each way of renumbering, end where they did.
//
//go:embed testdata/unfolded_v0_23_0/*.sql
var unfoldedFS embed.FS

const foldedFile = "00002_release_v0_23_0.sql"

// unfoldedMigrations is 00001 and the three migrations as they were before the fold.
func unfoldedMigrations(t *testing.T) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	first, err := fs.ReadFile(Migrations(), "00001_initial_public_release.sql")
	if err != nil {
		t.Fatal(err)
	}
	m["00001_initial_public_release.sql"] = &fstest.MapFile{Data: first}
	files, err := fs.Glob(unfoldedFS, "testdata/unfolded_v0_23_0/*.sql")
	if err != nil || len(files) != 3 {
		t.Fatalf("unfolded migrations: %v, %v; want 3", files, err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(unfoldedFS, f)
		if err != nil {
			t.Fatal(err)
		}
		m[filepath.Base(f)] = &fstest.MapFile{Data: b}
	}
	return m
}

// foldedMigrations is 00001 and the folded 00002, without the migrations of later releases: what v0.23.0 shipped, which
// the unfolded three have to match.
func foldedMigrations(t *testing.T) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	for _, f := range []string{"00001_initial_public_release.sql", foldedFile} {
		b, err := fs.ReadFile(Migrations(), f)
		if err != nil {
			t.Fatal(err)
		}
		m[f] = &fstest.MapFile{Data: b}
	}
	return m
}

// foldDB is a new database file with its goose provider for migrations.
func foldDB(t *testing.T, migrations fs.FS) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("sqlite", DSN(filepath.Join(t.TempDir(), "gad.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() }) //nolint:errcheck // test cleanup
	p, err := newProvider(db, migrations)
	if err != nil {
		t.Fatal(err)
	}
	return db, p
}

func upTo(t *testing.T, p *goose.Provider, v int64) {
	t.Helper()
	if _, err := p.UpTo(context.Background(), v); err != nil {
		t.Fatalf("up to %d: %v", v, err)
	}
}

func downTo(t *testing.T, p *goose.Provider, v int64) {
	t.Helper()
	if _, err := p.DownTo(context.Background(), v); err != nil {
		t.Fatalf("down to %d: %v", v, err)
	}
}

func foldExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// seedV1 fills a database at version 1 with plans whose Additional Notes the migration moves, and the rows around
// them. IDs here aren't UUIDs, so that the ones the migration makes can be told apart (canonicalDump).
func seedV1(t *testing.T, db *sql.DB) {
	t.Helper()
	// Plan p: titled and untitled notes, list items, a note tied to 1.1, an artifact note-1 and a deleted note-2 in
	// its history. Plan q: only an empty section. Plan r: none. Plan s: notes tied to two tasks, an artifact already
	// at the target the move would take, and a second Additional Notes section kept whole.
	foldExec(t, db, `INSERT INTO plans (id, slug, title, updated_at) VALUES
		('plan-p', 'p', 'P', 'now'), ('plan-q', 'q', 'Q', 'now'), ('plan-r', 'r', 'R', 'now'), ('plan-s', 's', 'S', 'now')`)
	foldExec(t, db, `INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES
		('ph-p', 'plan-p', '1', 'One', 'now', 'now'), ('ph-s', 'plan-s', '1', 'One', 'now', 'now')`)
	foldExec(t, db, `INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at) VALUES
		('t-p11', 'plan-p', 'ph-p', '1.1', 'T', 'todo', 'high', 'now', 'now'),
		('t-s11', 'plan-s', 'ph-s', '1.1', 'A', 'todo', 'medium', 'now', 'now'),
		('t-s12', 'plan-s', 'ph-s', '1.2', 'B', 'completed', 'low', 'now', 'now')`)
	foldExec(t, db, `INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at) VALUES
		('n1', 'plan-p', NULL, 'section_1', 'Additional Notes', 'section', '', 'V', 'now', 'now'),
		('n2', 'plan-p', 't-p11', 'additional_2', 'Why the cache', 'additional', 'Because it was slow.' || char(10), 'W', 'now', 'now'),
		('n3', 'plan-p', NULL, 'additional_1', '', 'additional', 'First, a finding.', 'U', 'now', 'now'),
		('n4', 'plan-p', NULL, 'background_1', '', 'background', 'Context.', 'V', 'now', 'now'),
		('n7', 'plan-p', NULL, 'additional_3', '', 'additional', '- one', 'X', 'now', 'now'),
		('n8', 'plan-p', NULL, 'additional_4', '', 'additional', ' 2) two' || char(10) || '   more', 'Y', 'now', 'now'),
		('n5', 'plan-q', NULL, 'section_1', 'Additional Notes', 'section', '', 'V', 'now', 'now'),
		('n6', 'plan-q', NULL, 'additional_1', '', 'additional', '', 'V', 'now', 'now'),
		('n9', 'plan-s', NULL, 'section_1', 'Additional Notes', 'section', '', 'V', 'now', 'now'),
		('n10', 'plan-s', 't-s11', 'additional_1', 'First', 'additional', 'About A.', 'V', 'now', 'now'),
		('n11', 'plan-s', 't-s12', 'additional_2', 'Second', 'additional', 'About B.', 'W', 'now', 'now'),
		('n12', 'plan-s', NULL, 'section_2', 'Additional Notes', 'section', 'Kept whole.', 'X', 'now', 'now')`)
	foldExec(t, db, `INSERT INTO artifacts (id, plan_id, slug, title, kind, target, created_at, updated_at) VALUES
		('a1', 'plan-p', 'note-1', 'Old', 'note', 'notes/p-old.md', 'now', 'now'),
		('a3', 'plan-s', 'note-5', 'Taken', 'note', 'notes/s-notes-additional.md', 'now', 'now')`)
	foldExec(t, db, `INSERT INTO changes (id, actor, command, created_at) VALUES ('c1', 'unknown', 'artifacts delete', 'now')`)
	foldExec(t, db, `INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		VALUES ('ci1', 'c1', 'plan-p', 'artifacts', 'a2', 'delete', '{"slug": "note-2"}', 'now')`)
	foldExec(t, db, `DELETE FROM change_pending`)
}

// foldSchema is every table, index, view and trigger but goose's own, with whitespace collapsed, by type and name.
func foldSchema(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master
		WHERE name NOT LIKE 'sqlite_%' AND name != 'goose_db_version' ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	space := regexp.MustCompile(`\s+`)
	var b strings.Builder
	for rows.Next() {
		var typ, name, table, q string
		if err := rows.Scan(&typ, &name, &table, &q); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %s on %s: %s\n", typ, name, table, space.ReplaceAllString(strings.TrimSpace(q), " "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var (
	newID  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)
	nowISO = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z`)
)

// canonicalDump is every row of every table but goose's, in the order it was written. The UUIDs the migrations made
// become new-1, new-2... in the order they first show, and the times they wrote become <now>, so that two runs of
// the same SQL compare equal, and an artifact tied to the wrong task doesn't.
func canonicalDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	var names []string
	eachRow(t, db, `SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name != 'goose_db_version' ORDER BY name`, func(rows *sql.Rows) {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	})
	var b strings.Builder
	for _, n := range names {
		eachRow(t, db, `SELECT * FROM "`+n+`" ORDER BY rowid`, func(rows *sql.Rows) {
			cols, err := rows.Columns()
			if err != nil {
				t.Fatal(err)
			}
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%s:", n)
			for i, v := range vals {
				if s, ok := v.([]byte); ok {
					v = string(s)
				}
				fmt.Fprintf(&b, " %s=%q", cols[i], fmt.Sprint(v))
			}
			b.WriteString("\n")
		})
	}
	seen := map[string]string{}
	out := newID.ReplaceAllStringFunc(b.String(), func(id string) string {
		if _, ok := seen[id]; !ok {
			seen[id] = fmt.Sprintf("new-%d", len(seen)+1)
		}
		return seen[id]
	})
	return nowISO.ReplaceAllString(out, "<now>")
}

// eachRow calls fn for each row of q.
func eachRow(t *testing.T, db *sql.DB, q string, fn func(*sql.Rows)) {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	for rows.Next() {
		fn(rows)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func foldVersion(t *testing.T, p *goose.Provider) int64 {
	t.Helper()
	v, err := p.GetDBVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func sameDB(t *testing.T, what string, got, want *sql.DB) {
	t.Helper()
	if g, w := foldSchema(t, got), foldSchema(t, want); g != w {
		t.Errorf("%s: schema differs.\ngot:\n%s\nwant:\n%s", what, g, w)
	}
	if g, w := canonicalDump(t, got), canonicalDump(t, want); g != w {
		t.Errorf("%s: rows differ.\ngot:\n%s\nwant:\n%s", what, g, w)
	}
}

// TestFoldedMigrationMatches: the folded migration gives the same schema and rows as the three it replaces, from a
// database at version 1 with plans in it and from an empty one, and its Down and Up again do what theirs did.
func TestFoldedMigrationMatches(t *testing.T) {
	ctx := context.Background()
	t.Run("from version 1 with plans", func(t *testing.T) {
		oldDB, oldP := foldDB(t, unfoldedMigrations(t))
		newDB, newP := foldDB(t, foldedMigrations(t))
		upTo(t, oldP, 1)
		upTo(t, newP, 1)
		seedV1(t, oldDB)
		seedV1(t, newDB)
		v1 := foldSchema(t, newDB)
		if _, err := oldP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := newP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if o, n := foldVersion(t, oldP), foldVersion(t, newP); o != 4 || n != 2 {
			t.Fatalf("versions: unfolded %d, folded %d; want 4 and 2", o, n)
		}
		sameDB(t, "after Up", newDB, oldDB)
		// The move did happen: both plans with notes got an artifact, plan s's at another target.
		var moved int
		if err := newDB.QueryRow(`SELECT count(*) FROM artifacts WHERE title = 'Additional Notes (moved from the plan)'
			AND target IN ('notes/p-notes-additional.md', 'notes/s-notes-additional-moved.md')`).Scan(&moved); err != nil || moved != 2 {
			t.Errorf("moved artifacts: %d, %v; want 2", moved, err)
		}

		downTo(t, oldP, 1)
		downTo(t, newP, 1)
		if got := foldSchema(t, newDB); got != v1 {
			t.Errorf("after Down, the schema isn't version 1's:\n%s\nwant:\n%s", got, v1)
		}
		sameDB(t, "after Down", newDB, oldDB)

		if _, err := oldP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := newP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		sameDB(t, "after Down and Up", newDB, oldDB)
	})
	t.Run("from an empty database", func(t *testing.T) {
		oldDB, oldP := foldDB(t, unfoldedMigrations(t))
		newDB, newP := foldDB(t, foldedMigrations(t))
		if _, err := oldP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := newP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		sameDB(t, "after Up", newDB, oldDB)
		downTo(t, newP, 1)
		if _, err := newP.Up(ctx); err != nil {
			t.Fatal(err)
		}
		sameDB(t, "after Down and Up", newDB, oldDB)
	})
}

// renumber is the by-hand step of docs/guidelines/schema.md for a database that ran the unfolded migrations: after an
// integrity check, its SQL in one transaction.
func renumber(t *testing.T, db *sql.DB, steps string) {
	t.Helper()
	var ok string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity_check: %q, %v", ok, err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // after Commit, a no-op
	if _, err := tx.Exec(steps); err != nil {
		t.Fatalf("renumbering: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// notesStep is what 00004_additional_notes_to_artifacts.sql's Up did, which docs/guidelines/schema.md says to run by
// hand: the lines of the folded file that its sed command prints, from each line that is the step's heading to the
// next "-- +goose Down" (or the end). The heading must be there once, so that the range is the Up's step alone.
func notesStep(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(Migrations(), foldedFile)
	if err != nil {
		t.Fatal(err)
	}
	const heading = "-- ---- Additional Notes into note artifacts"
	lines := strings.Split(string(b), "\n")
	if n := len(slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return l != heading })); n != 1 {
		t.Fatalf("%s has the line %q %d times; want once", foldedFile, heading, n)
	}
	var out []string
	in := false
	for _, l := range lines {
		if l == heading {
			in = true
		}
		if in {
			out = append(out, l)
		}
		if in && l == "-- +goose Down" {
			in = false
		}
	}
	return strings.Join(out, "\n")
}

// TestRenumberUnfolded: a database that ran the unfolded migrations, renumbered by hand as docs/guidelines/schema.md
// says, is then the same as one that ran the folded one once the folded gad has run what it finds pending.
func TestRenumberUnfolded(t *testing.T) {
	ctx := context.Background()
	const past2 = "DELETE FROM goose_db_version WHERE version_id > 2;"
	for _, tc := range []struct {
		name  string
		at    int64
		steps func(*testing.T) string
		runs  int // the migrations the folded gad runs after
	}{
		{"at version 4", 4, func(*testing.T) string { return past2 }, 0},
		{"at version 3", 3, func(t *testing.T) string { return notesStep(t) + "\n" + past2 }, 0},
		// One whose 00003 failed: what 00002_listeners.sql added goes, and the folded migration runs whole.
		{"at version 2, without copied_work", 2, func(*testing.T) string {
			return "DROP INDEX listeners_repo_seen; DROP TABLE listeners; DELETE FROM goose_db_version WHERE version_id > 1;"
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, wantP := foldDB(t, foldedMigrations(t))
			upTo(t, wantP, 1)
			seedV1(t, want)
			if _, err := wantP.Up(ctx); err != nil {
				t.Fatal(err)
			}

			got, gotP := foldDB(t, unfoldedMigrations(t))
			upTo(t, gotP, 1)
			seedV1(t, got)
			upTo(t, gotP, tc.at)
			renumber(t, got, tc.steps(t))

			p, err := newProvider(got, foldedMigrations(t))
			if err != nil {
				t.Fatal(err)
			}
			if res, err := p.Up(ctx); err != nil || len(res) != tc.runs {
				t.Fatalf("after renumbering, Up ran %d, %v; want %d", len(res), err, tc.runs)
			}
			if v := foldVersion(t, p); v != 2 {
				t.Errorf("version %d after renumbering; want 2", v)
			}
			sameDB(t, "renumbered", got, want)
		})
	}
}
