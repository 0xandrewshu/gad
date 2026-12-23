package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"gad/internal/store/db"
)

// noHistory are the tables whose rows aren't recorded in the history, and why.
var noHistory = map[string]string{
	"changes":          "the history itself",
	"change_items":     "the history itself",
	"change_pending":   "what the triggers fill, emptied by every command",
	"workspaces":       "rows are never deleted, and the history points at them",
	"runs":             "a log itself, and not part of a plan",
	"requests":         "requests have no history: their comments say what happened",
	"request_plans":    "as requests",
	"request_tasks":    "as requests",
	"machines":         "not part of a plan, and never deleted: the history points at them",
	"machine_invites":  "a log itself, and not part of a plan",
	"copied_work":      "what a copy of the shared database leaves to that one's agents, not part of a plan",
	"listeners":        "which sessions wait for the page's replies: a heartbeat, not part of a plan",
	"agent_jobs":       "run state, not part of a plan",
	"run_stages":       "run state, not part of a plan",
	"goose_db_version": "goose's list of migrations",
}

// derivedColumns follow from the rest of their row, so the history doesn't record them. Nor does it
// record checking_until, which only says how far a question's check is.
var derivedColumns = map[string][]string{"blockers": {"status", "step", "checking_until"}}

// sectionColumns are the plans columns that the history records as items of their own, entity plan_sections, one per
// column (TestHistoryHasPlanSections), so that a section's edit isn't a copy of every other.
var sectionColumns = []string{"background", "instructions"}

const addHistory = "(docs/guidelines/schema.md, Log tables)"

// TestHistoryHasEveryColumn writes a row to every table, with a value in every column, and checks that the
// triggers and the baseline record all of it. Both name their columns, so a migration that adds one has
// to add it there too: without it, an earlier version of a plan, or an undo, would lose the value.
func TestHistoryHasEveryColumn(t *testing.T) {
	s, _ := openTemp(t)
	for _, p := range historyGaps(t, s) {
		t.Error(p)
	}
}

// TestHistoryGapsAreFound makes the mistakes that TestHistoryHasEveryColumn is there for.
func TestHistoryGapsAreFound(t *testing.T) {
	const items = "CREATE TABLE items (id TEXT PRIMARY KEY, plan_id TEXT NOT NULL, title TEXT NOT NULL, updated_at TEXT NOT NULL);"
	const insertTrigger = `CREATE TRIGGER items_history_insert AFTER INSERT ON items BEGIN
		INSERT INTO change_pending (entity, plan_id, row_id, op, row)
		VALUES ('items', NEW.plan_id, NEW.id, 'create', json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'title', NEW.title, 'updated_at', NEW.updated_at));
	END;`
	for name, c := range map[string]struct {
		migration string
		want      []string
	}{
		"a column without its triggers": {"ALTER TABLE tasks ADD COLUMN owner TEXT;", []string{
			"tasks: an insert doesn't record owner",
			"tasks: an update of owner isn't recorded",
			"tasks: an update doesn't record owner",
			"tasks: a delete doesn't record owner",
			"tasks: the baseline doesn't record owner",
			"tasks: an undo (create) doesn't put back owner",
			"tasks: an undo (update) doesn't put back owner",
		}},
		"a table without triggers": {items, []string{
			"items: an insert isn't recorded",
			"items: an update of plan_id isn't recorded",
			"items: an update of title isn't recorded",
			"items: a delete isn't recorded",
			"items: the baseline isn't recorded",
			"items: an undo doesn't put rows back",
		}},
		"a table with one trigger": {items + insertTrigger, []string{
			"items: an update of plan_id isn't recorded",
			"items: an update of title isn't recorded",
			"items: a delete isn't recorded",
			"items: the baseline isn't recorded",
			"items: an undo doesn't put rows back",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := openTemp(t)
			if _, err := s.DB().Exec(c.migration); err != nil {
				t.Fatal(err)
			}
			got := historyGaps(t, s)
			for i := range got {
				got[i] = strings.TrimSuffix(got[i], " "+addHistory)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

// historyGaps says what the history of an empty database would miss, for each table and column.
func historyGaps(t *testing.T, s *Store) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := s.DB().Conn(ctx) // the settings below are the connection's own
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	strs := func(q string, args ...any) []string {
		t.Helper()
		rows, err := conn.QueryContext(ctx, q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close() //nolint:errcheck // test cleanup after reads
		var out []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// The values are made up: they point at nothing, and break the CHECKs.
	exec("PRAGMA foreign_keys = OFF")
	exec("PRAGMA ignore_check_constraints = ON")

	var gaps []string
	gap := func(format string, a ...any) { gaps = append(gaps, fmt.Sprintf(format, a...)+" "+addHistory) }
	// missing compares a recorded row with the values that were written.
	missing := func(table, what string, recorded []string, want map[string]string, columns []string) {
		if len(recorded) != 1 {
			gap("%s: %s isn't recorded", table, what)
			return
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(recorded[0]), &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range columns {
			if got[c] != want[c] {
				gap("%s: %s doesn't record %s", table, what, c)
			}
		}
	}

	tables := strs("SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	for name := range noHistory {
		if !slices.Contains(tables, name) {
			t.Errorf("noHistory has %s, which isn't a table", name)
		}
	}
	tables = slices.DeleteFunc(tables, func(name string) bool { return noHistory[name] != "" })

	columnsOf, stored := map[string][]string{}, map[string]map[string]string{}
	for _, table := range tables {
		columns := slices.DeleteFunc(strs("SELECT name FROM pragma_table_info(?) ORDER BY cid", table), func(c string) bool {
			return slices.Contains(derivedColumns[table], c) || table == "plans" && slices.Contains(sectionColumns, c)
		})
		row := map[string]string{}
		var marks []string
		var values []any
		for _, c := range columns {
			row[c] = table + " " + c
			marks, values = append(marks, "?"), append(values, row[c])
		}
		columnsOf[table], stored[table] = columns, row
		insert := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(columns, ", "), strings.Join(marks, ", "))
		recorded := func(op string) []string {
			return strs("SELECT row FROM change_pending WHERE entity = ? AND op = ? AND row_id = ?", table, op, row["id"])
		}

		exec("DELETE FROM change_pending")
		exec(insert, values...)
		missing(table, "an insert", recorded("create"), row, columns)

		var last []string // the last update that was recorded, and the row it wrote
		var lastRow map[string]string
		for _, c := range columns {
			if c == "id" || c == "updated_at" { // an id never changes, and updated_at alone isn't a change
				continue
			}
			exec("DELETE FROM change_pending")
			row[c] += " 2"
			exec(fmt.Sprintf("UPDATE %s SET %s = ?", table, c), row[c])
			if got := recorded("update"); len(got) == 1 {
				last, lastRow = got, maps.Clone(row)
			} else {
				gap("%s: an update of %s isn't recorded", table, c)
			}
		}
		if last != nil {
			missing(table, "an update", last, lastRow, columns)
		}

		exec("DELETE FROM change_pending")
		exec("DELETE FROM " + table)
		missing(table, "a delete", recorded("delete"), row, columns)

		for i, c := range columns { // back, for the baseline
			values[i] = row[c]
		}
		exec(insert, values...)
	}
	exec("PRAGMA foreign_keys = ON")
	exec("PRAGMA ignore_check_constraints = OFF")
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	// The first write to a database with no history records every row in it.
	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		var recorded []string
		var row string
		err := s.DB().QueryRow("SELECT row FROM change_items WHERE entity = ? AND op = 'create'", table).Scan(&row)
		if err == nil {
			recorded = []string{row}
		} else if err != sql.ErrNoRows {
			t.Fatal(err)
		}
		missing(table, "the baseline", recorded, stored[table], columnsOf[table])
	}

	// An undo writes rows back from the history.
	err = s.Update(ctx, func(tx *Tx) error {
		restore := restorers(tx.q)
		for _, table := range tables {
			if restore[table] == nil || !slices.Contains(undoTables, table) {
				gap("%s: an undo doesn't put rows back", table)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err = s.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() //nolint:errcheck // test cleanup after reads
	exec("PRAGMA foreign_keys = OFF")
	exec("PRAGMA ignore_check_constraints = ON")
	for _, table := range tables {
		restore := restorers(db.New(conn))[table]
		if restore == nil {
			continue
		}
		row := maps.Clone(stored[table])
		for _, op := range []string{"create", "update"} { // once as a new row, once over the one that's there
			if op == "create" {
				exec("DELETE FROM " + table)
			}
			for c := range row {
				if c != "id" {
					row[c] += " " + op
				}
			}
			b, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			exec("DELETE FROM change_pending")
			if err := restore(ctx, string(b)); err != nil {
				t.Fatal(err)
			}
			for _, c := range columnsOf[table] {
				if got := strs(fmt.Sprintf("SELECT COALESCE(%s, '') FROM %s", c, table)); !slices.Equal(got, []string{row[c]}) {
					gap("%s: an undo (%s) doesn't put back %s", table, op, c)
				}
			}
		}
	}
	return gaps
}

// TestHistoryHasPlanSections: each of a plan's sections is recorded alone, as entity plan_sections with row_id
// "<plan id>/<column>", on insert, update, delete and in the baseline, and an undo puts it back or takes it away.
func TestHistoryHasPlanSections(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	items := func(from string) string {
		t.Helper()
		var v sql.NullString
		q := `SELECT group_concat(row_id || ' ' || op || ' ' || coalesce(json_extract(row, '$.body'), 'null'), '; ') FROM (
			SELECT row_id, op, row FROM ` + from + ` WHERE entity = 'plan_sections' ORDER BY row_id)`
		if err := s.DB().QueryRow(q).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v.String
	}
	exec(`INSERT INTO plans (id, slug, title, background, instructions, updated_at) VALUES ('p', 'p', 'P', 'bg', 'in', 'now')`)
	if got := items("change_pending"); got != "p/background create bg; p/instructions create in" {
		t.Errorf("insert: %s", got)
	}
	exec(`DELETE FROM change_pending`)
	exec(`UPDATE plans SET background = 'bg 2', title = 'P 2'`)
	if got := items("change_pending"); got != "p/background update bg 2" {
		t.Errorf("update of background: %s", got)
	}
	exec(`DELETE FROM change_pending`)
	exec(`UPDATE plans SET instructions = NULL`)
	if got := items("change_pending"); got != "p/instructions update null" {
		t.Errorf("instructions cleared: %s", got)
	}
	exec(`DELETE FROM change_pending`)
	exec(`UPDATE plans SET instructions = 'in'`)
	exec(`DELETE FROM change_pending`)
	exec(`DELETE FROM plans`)
	if got := items("change_pending"); got != "p/background delete bg 2; p/instructions delete in" {
		t.Errorf("delete: %s", got)
	}
	exec(`DELETE FROM change_pending`)
	exec(`INSERT INTO plans (id, slug, title, background, updated_at) VALUES ('p', 'p', 'P', 'bg', 'now')`)
	exec(`DELETE FROM change_pending`)
	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := items("change_items"); got != "p/background create bg" {
		t.Errorf("baseline: %s", got)
	}
	err := s.Update(ctx, func(tx *Tx) error {
		if err := restorers(tx.q)["plan_sections"](ctx, `{"plan_id": "p", "field": "instructions", "body": "back"}`); err != nil {
			return err
		}
		return deleters(tx.q)["plan_sections"](ctx, "p/background")
	})
	if err != nil {
		t.Fatal(err)
	}
	var bg sql.NullString
	var in string
	if err := s.DB().QueryRow(`SELECT background, instructions FROM plans`).Scan(&bg, &in); err != nil || bg.Valid || in != "back" {
		t.Errorf("after the undo's writes: background %v, instructions %q, %v; want none, and back", bg, in, err)
	}
}
