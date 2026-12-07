package store

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"gad/internal/plan"
)

func changeList(t *testing.T, s *Store, planID string) ([]ChangeRow, []ChangeItem) {
	t.Helper()
	var cs []ChangeRow
	var is []ChangeItem
	err := s.View(context.Background(), func(tx *Tx) (err error) {
		cs, is, err = tx.Changes(context.Background(), planID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return cs, is
}

func asOf(t *testing.T, s *Store, planID, changeID string) plan.Document {
	t.Helper()
	var d plan.Document
	err := s.View(context.Background(), func(tx *Tx) (err error) {
		d, err = tx.PlanAsOf(context.Background(), planID, changeID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func opsOf(is []ChangeItem, changeID string) map[string]int {
	m := map[string]int{}
	for _, i := range is {
		if i.ChangeID == changeID {
			m[i.Entity+" "+i.Op]++
		}
	}
	return m
}

// TestHistoryRecordsEveryWrite saves a plan, edits it, re-saves it unchanged, then deletes it, and
// checks each write is one change with the right items, and a plan can be rebuilt as of each.
func TestHistoryRecordsEveryWrite(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	s.SetChange(Change{Actor: "tester", Command: "plans create"})
	d := basic(t)
	d.Notes = []plan.Note{{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(d.Tasks[0].ID), Slug: "log-1", Kind: plan.NoteLog, Body: "- did it"}}
	v1 := save(t, s, d).Doc

	cs, is := changeList(t, s, d.Plan.ID)
	if len(cs) != 1 || cs[0].Actor != "tester" || cs[0].Command != "plans create" {
		t.Fatalf("after create: %+v", cs)
	}
	want := map[string]int{"plans create": 1, "phases create": len(d.Phases), "tasks create": len(d.Tasks), "notes create": len(v1.Notes)} // the log entry, plus the section intros and headings the store adds
	if got := opsOf(is, cs[0].ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("create items %v, want %v", got, want)
	}

	// One field of one task: one item. The plan's updated_at bump isn't recorded.
	s.SetChange(Change{Command: "tasks update"})
	v2 := clone(v1)
	v2.Tasks[1].Status = plan.StatusCompleted
	v2 = save(t, s, v2).Doc
	cs, is = changeList(t, s, d.Plan.ID)
	if len(cs) != 2 || cs[1].Actor != "unknown" {
		t.Fatalf("after update: %+v", cs)
	}
	if got := opsOf(is, cs[1].ID); !reflect.DeepEqual(got, map[string]int{"tasks update": 1}) {
		t.Fatalf("update items %v", got)
	}

	// Saving it unchanged records nothing.
	save(t, s, v2)
	if cs, _ = changeList(t, s, d.Plan.ID); len(cs) != 2 {
		t.Fatalf("an unchanged save recorded a change: %+v", cs)
	}

	// Deleting the task unlinks its note (ON DELETE SET NULL): both are recorded.
	s.SetChange(Change{Command: "tasks delete"})
	v3 := clone(v2)
	v3.Tasks = v3.Tasks[1:]
	v3 = save(t, s, v3).Doc
	cs, is = changeList(t, s, d.Plan.ID)
	if got := opsOf(is, cs[2].ID); !reflect.DeepEqual(got, map[string]int{"tasks delete": 1, "notes update": 1}) {
		t.Fatalf("task delete items %v", got)
	}

	// Deleting the plan records every row's delete, by cascade, and history outlives the plan.
	s.SetChange(Change{Command: "plans delete"})
	if _, err := s.Delete(ctx, d.Plan.ID); err != nil {
		t.Fatal(err)
	}
	cs, is = changeList(t, s, d.Plan.ID)
	want = map[string]int{"plans delete": 1, "phases delete": len(v3.Phases), "tasks delete": len(v3.Tasks), "notes delete": len(v3.Notes)}
	if got := opsOf(is, cs[3].ID); len(cs) != 4 || !reflect.DeepEqual(got, want) {
		t.Fatalf("plan delete items %v, want %v", got, want)
	}

	// Rebuild each version.
	for i, v := range []plan.Document{v1, v2, v3} {
		if got := asOf(t, s, d.Plan.ID, cs[i].ID); !reflect.DeepEqual(got, v) {
			t.Errorf("as of change %d:\n got %+v\nwant %+v", i, got, v)
		}
	}
	err := s.View(ctx, func(tx *Tx) error { _, err := tx.PlanAsOf(ctx, d.Plan.ID, cs[3].ID); return err })
	if err == nil {
		t.Error("as of the delete: want not found")
	}
}

// TestHistoryBaseline: rows stored before history began are recorded as one baseline change by
// the first write, so a plan can be rebuilt as of any later change.
func TestHistoryBaseline(t *testing.T) {
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	// Forget the history, as a database from before history existed would have none.
	if _, err := s.DB().Exec("DELETE FROM change_items; DELETE FROM changes"); err != nil {
		t.Fatal(err)
	}
	v2 := clone(d)
	v2.Plan.Title = "Renamed"
	v2 = save(t, s, v2).Doc
	cs, _ := changeList(t, s, d.Plan.ID)
	if len(cs) != 2 || cs[0].Command != "baseline" || cs[0].Actor != "gad" {
		t.Fatalf("changes %+v", cs)
	}
	if got := asOf(t, s, d.Plan.ID, cs[0].ID); !reflect.DeepEqual(got, d) {
		t.Errorf("as of the baseline:\n got %+v\nwant %+v", got, d)
	}
	if got := asOf(t, s, d.Plan.ID, cs[1].ID); !reflect.DeepEqual(got, v2) {
		t.Errorf("as of the rename:\n got %+v\nwant %+v", got, v2)
	}
}

// TestHistoryDryRunAndRollback: a dry run and a failed update record nothing.
func TestHistoryDryRunAndRollback(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := save(t, s, basic(t)).Doc
	edit := clone(d)
	edit.Plan.Title = "Dry"
	if err := s.DryRun(ctx, func(tx *Tx) error { _, err := tx.Save(ctx, edit); return err }); err != nil {
		t.Fatal(err)
	}
	failed := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.Save(ctx, edit); err != nil {
			return err
		}
		return context.Canceled
	})
	if failed == nil {
		t.Fatal("want the update to fail")
	}
	// And the next real write is recorded alone.
	edit.Plan.Title = "Wet"
	save(t, s, edit)
	cs, is := changeList(t, s, d.Plan.ID)
	if len(cs) != 2 || !reflect.DeepEqual(opsOf(is, cs[1].ID), map[string]int{"plans update": 1}) {
		t.Fatalf("changes %+v items %+v", cs, is)
	}
}

// TestHistoryOutsideGad: a write made outside gad (the sqlite3 shell) is recorded by the next gad
// command as its own change, before that command's own.
func TestHistoryOutsideGad(t *testing.T) {
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	if _, err := s.DB().Exec("UPDATE tasks SET status = 'blocked' WHERE id = ?", d.Tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	s.SetChange(Change{Actor: "me", Command: "plans update"})
	edit := save(t, s, d).Doc // puts the status back
	cs, is := changeList(t, s, d.Plan.ID)
	if len(cs) != 3 || cs[1].Command != "outside gad" || cs[2].Actor != "me" {
		t.Fatalf("changes %+v", cs)
	}
	for _, c := range cs[1:] {
		if got := opsOf(is, c.ID); !reflect.DeepEqual(got, map[string]int{"tasks update": 1}) {
			t.Errorf("%s: %v", c.Command, got)
		}
	}
	if got := asOf(t, s, d.Plan.ID, cs[1].ID); got.Tasks[0].Status != plan.StatusBlocked {
		t.Errorf("as of the outside write: %s", got.Tasks[0].Status)
	}
	if got := asOf(t, s, d.Plan.ID, cs[2].ID); !reflect.DeepEqual(got, edit) {
		t.Errorf("as of the save: %+v", got)
	}
}

// TestVersion: the version differs after each write, whoever made it, and stays the same without one.
func TestVersion(t *testing.T) {
	s, _ := openTemp(t)
	version := func() string {
		t.Helper()
		v, err := s.Version(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	seen := map[string]string{version(): "empty"}
	changed := func(what string) {
		t.Helper()
		v := version()
		if was, ok := seen[v]; ok {
			t.Errorf("after %s: still %s, as when %s", what, v, was)
		}
		seen[v] = what
		if again := version(); again != v {
			t.Errorf("after %s: %s, then %s without a write", what, v, again)
		}
	}
	d := save(t, s, basic(t)).Doc
	changed("a new plan")
	if _, err := s.DB().Exec("UPDATE tasks SET status = 'blocked' WHERE id = ?", d.Tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	changed("a write outside gad")
	d = save(t, s, d).Doc
	changed("an edit")
	before := version()
	save(t, s, d)
	if v := version(); v != before {
		t.Errorf("saving the same plan: %s, was %s", v, before)
	}
}

// TestHistoryPlanStatus checks plans.status: a plan's status is in its history rows, a change to
// it alone is recorded, and a re-save of the document (which has no status) leaves it alone.
func TestHistoryPlanStatus(t *testing.T) {
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	if _, err := s.DB().Exec("UPDATE plans SET status = 'completed' WHERE id = ?", d.Plan.ID); err != nil {
		t.Fatal(err)
	}
	s.SetChange(Change{Actor: "me", Command: "plans update"})
	edit := d
	edit.Plan.Title = "Renamed"
	save(t, s, edit)
	cs, is := changeList(t, s, d.Plan.ID)
	if len(cs) != 3 || cs[1].Command != "outside gad" {
		t.Fatalf("changes %+v", cs)
	}
	for _, i := range is {
		if i.Entity != "plans" {
			continue
		}
		want := "active"
		if i.ChangeID != cs[0].ID {
			want = "completed"
		}
		var row struct{ Status string }
		if err := json.Unmarshal(i.Row, &row); err != nil {
			t.Fatal(err)
		}
		if got := row.Status; got != want {
			t.Errorf("%s plans %s: status %v, want %s", i.ChangeID, i.Op, got, want)
		}
	}
	var status string
	if err := s.DB().QueryRow("SELECT status FROM plans WHERE id = ?", d.Plan.ID).Scan(&status); err != nil || status != "completed" {
		t.Errorf("after the re-save: status %q, %v; want completed", status, err)
	}
}

// TestArchivedMigration checks 00006_archived.sql: a shelved plan is archived, in its history and in
// a write from outside gad that isn't recorded yet too, and nothing else changes.
func TestArchivedMigration(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q, d.Plan.ID); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE plans SET status = 'archived' WHERE id = ?")
	s.SetChange(Change{Actor: "me", Command: "plans update"})
	edit := d
	edit.Plan.Title = "Renamed"
	save(t, s, edit)
	exec("UPDATE plans SET title = 'From outside' WHERE id = ?") // left pending

	// Each place that has a plan's status, and what must stay as it is.
	read := func() (statuses, rest string) {
		t.Helper()
		err := s.DB().QueryRow(`SELECT
			(SELECT group_concat(status) FROM plans) || ' | ' ||
			(SELECT group_concat(json_extract(row, '$.status')) FROM (SELECT row FROM change_items WHERE entity = 'plans' ORDER BY id)) || ' | ' ||
			(SELECT group_concat(json_extract(row, '$.status')) FROM change_pending),
			(SELECT group_concat(title || updated_at) FROM plans) || (SELECT group_concat(id || json_remove(row, '$.status')) FROM change_items) ||
			(SELECT group_concat(json_remove(row, '$.status')) FROM change_pending)`).Scan(&statuses, &rest)
		if err != nil {
			t.Fatal(err)
		}
		return statuses, rest
	}
	before, rest := read()
	if want := "archived | active,archived,archived | archived"; before != want {
		t.Fatalf("statuses %q, want %q", before, want)
	}
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if got, same := read(); got != "shelved | active,shelved,shelved | shelved" || same != rest {
		t.Errorf("down: statuses %q, the rest the same: %v", got, same == rest)
	}
	if _, err := p.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	if got, same := read(); got != before || same != rest {
		t.Errorf("up: statuses %q, want %q, the rest the same: %v", got, before, same == rest)
	}
}

// TestPlanAtVersionOtherPlanTask: a blocker on another plan's task, at an old version, has that task's
// name, its own slug and the task's status as they were then, not a mix of then and now.
func TestPlanAtVersionOtherPlanTask(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	fakeClock(s)
	b := save(t, s, planB()).Doc
	d := save(t, s, refsFixture(t)).Doc
	k := slices.IndexFunc(d.Blockers, func(x plan.Blocker) bool { return x.BlockingTaskID == planB11 })
	if k < 0 {
		t.Fatalf("no blocker on plan-b:1.1: %+v", d.Blockers)
	}
	was := d.Blockers[k]
	var version string
	if err := s.View(ctx, func(tx *Tx) (err error) { version, err = tx.PlanVersion(ctx, d.Plan.ID); return err }); err != nil {
		t.Fatal(err)
	}
	b = clone(b)
	task(b, "1.1").Slug, task(b, "1.1").Status = "1.5", plan.StatusCompleted
	save(t, s, b)

	var then plan.Document
	if err := s.View(ctx, func(tx *Tx) (err error) { then, err = tx.PlanAtVersion(ctx, d.Plan.ID, version); return err }); err != nil {
		t.Fatal(err)
	}
	k = slices.IndexFunc(then.Blockers, func(x plan.Blocker) bool { return x.ID == was.ID })
	if k < 0 {
		t.Fatalf("no blocker %s then: %+v", was.ID, then.Blockers)
	}
	got := then.Blockers[k]
	if got.BlockingTaskRef == nil || *got.BlockingTaskRef != "plan-b:1.1" || got.Slug != was.Slug ||
		got.BlockingTaskStatus == nil || *got.BlockingTaskStatus != plan.StatusInProgress {
		t.Errorf("then: ref %v, slug %q (was %q), status %v", got.BlockingTaskRef, got.Slug, was.Slug, got.BlockingTaskStatus)
	}
}
