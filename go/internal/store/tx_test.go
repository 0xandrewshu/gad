package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gad/internal/plan"
)

// TestConcurrentEditsAllKept is the lost-update race: each goroutine loads the plan,
// adds a task and saves the whole document. Save deletes stored tasks the document lacks, so
// without one transaction around all three a save drops the tasks others added meanwhile.
func TestConcurrentEditsAllKept(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	save(t, s, d)
	before := count(t, s, "tasks")

	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A store per goroutine, as separate gad processes would have.
			st, err := Open(ctx, path)
			if err != nil {
				errs <- err
				return
			}
			defer st.Close() //nolint:errcheck // test cleanup after reads
			errs <- st.Update(ctx, func(tx *Tx) error {
				doc, err := tx.LoadByID(ctx, d.Plan.ID)
				if err != nil {
					return err
				}
				time.Sleep(time.Millisecond) // widen the window between load and save
				doc.Tasks = append(doc.Tasks, plan.Task{
					ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(d.Phases[0].ID),
					Slug: fmt.Sprintf("9.%d", i), Title: "concurrent", Status: plan.StatusTodo, Priority: plan.PriorityMedium,
				})
				_, err = tx.Save(ctx, doc)
				return err
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := count(t, s, "tasks"); got != before+n {
		t.Errorf("tasks: got %d, want %d (%d concurrent creates lost)", got, before+n, before+n-got)
	}
}

// TestUpdateHoldsWriteLockFromFirstRead checks that Update begins IMMEDIATE: after only a read,
// another connection can't write.
func TestUpdateHoldsWriteLockFromFirstRead(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	save(t, s, d)

	// A second connection that fails at once instead of waiting for a lock.
	other, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close() //nolint:errcheck // test cleanup after reads
	write := func() error {
		_, err := other.ExecContext(ctx, "UPDATE plans SET title = title")
		return err
	}
	if err := write(); err != nil {
		t.Fatalf("write with no transaction open: %v", err)
	}

	err = s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.LoadByID(ctx, d.Plan.ID); err != nil {
			return err
		}
		if err := write(); err == nil {
			return errors.New("another connection wrote while Update held only a read")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatalf("write after Update committed: %v", err)
	}

	// View takes no write lock.
	err = s.View(ctx, func(tx *Tx) error {
		if _, err := tx.LoadByID(ctx, d.Plan.ID); err != nil {
			return err
		}
		return write()
	})
	if err != nil {
		t.Fatalf("write during View: %v", err)
	}
}

// TestUpdateRollsBackOnError checks that nothing fn wrote is kept when it returns an error.
func TestUpdateRollsBackOnError(t *testing.T) {
	s, _ := openTemp(t)
	d := basic(t)
	save(t, s, d)
	before := count(t, s, "tasks")
	ctx := context.Background()
	boom := errors.New("boom")
	err := s.Update(ctx, func(tx *Tx) error {
		doc, err := tx.LoadByID(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		doc.Tasks = nil
		if _, err := tx.Save(ctx, doc); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want boom", err)
	}
	if got := count(t, s, "tasks"); got != before {
		t.Errorf("tasks: got %d, want %d", got, before)
	}
}

// twoPlans stores basic.json and a copy of it under another slug and new IDs.
func twoPlans(t *testing.T, s *Store) (a, b plan.Document) {
	t.Helper()
	a = basic(t)
	b = reID(basic(t))
	b.Plan.Slug = "second"
	return save(t, s, a).Doc, save(t, s, b).Doc
}

// retitle changes every task title in doc, so a save of it changes rows in every phase.
func retitle(doc plan.Document, title string) plan.Document {
	doc = clone(doc)
	for i := range doc.Tasks {
		doc.Tasks[i].Title = title
	}
	return doc
}

func TestUpdateAcrossPlans(t *testing.T) {
	s, _ := openTemp(t)
	a, b := twoPlans(t, s)
	ctx := context.Background()

	// Saves to two plans, then an error: both plans are unchanged.
	boom := errors.New("boom")
	err := s.Update(ctx, func(tx *Tx) error {
		for _, d := range []plan.Document{a, b} {
			if _, err := tx.Save(ctx, retitle(d, "changed")); err != nil {
				return err
			}
		}
		// A load later in the same transaction sees the earlier save.
		got, err := tx.LoadByID(ctx, a.Plan.ID)
		if err != nil {
			return err
		}
		if got.Tasks[0].Title != "changed" {
			return errors.New("load in the same transaction doesn't see its own save")
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want boom", err)
	}
	for _, d := range []plan.Document{a, b} {
		if got, _ := s.LoadByID(ctx, d.Plan.ID); !reflect.DeepEqual(got, d) {
			t.Errorf("plan %s changed after a rolled-back batch", d.Plan.Slug)
		}
	}

	// The same batch without the error commits both.
	err = s.Update(ctx, func(tx *Tx) error {
		for _, d := range []plan.Document{a, b} {
			if _, err := tx.Save(ctx, retitle(d, "changed")); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []plan.Document{a, b} {
		if got, _ := s.LoadByID(ctx, d.Plan.ID); !reflect.DeepEqual(got, retitle(d, "changed")) {
			t.Errorf("plan %s not saved by the batch", d.Plan.Slug)
		}
	}
}

func TestUpdateRollsBackOnPanic(t *testing.T) {
	s, _ := openTemp(t)
	a, _ := twoPlans(t, s)
	ctx := context.Background()
	func() {
		defer func() { _ = recover() }()
		_ = s.Update(ctx, func(tx *Tx) error {
			if _, err := tx.Save(ctx, retitle(a, "changed")); err != nil {
				return err
			}
			panic("boom")
		})
	}()
	if got, _ := s.LoadByID(ctx, a.Plan.ID); !reflect.DeepEqual(got, a) {
		t.Error("plan changed after a panicking batch")
	}
	// The lock was released: another write goes through.
	save(t, s, retitle(a, "after"))
}

func TestDryRun(t *testing.T) {
	s, _ := openTemp(t)
	a, b := twoPlans(t, s)
	ctx := context.Background()
	var saved plan.Document
	err := s.DryRun(ctx, func(tx *Tx) error {
		res, err := tx.Save(ctx, retitle(a, "changed"))
		saved = res.Doc
		if err != nil {
			return err
		}
		_, err = tx.DeletePlans(ctx, []string{b.Plan.ID})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, retitle(a, "changed")) {
		t.Error("dry run didn't return the document as it would be stored")
	}
	for _, d := range []plan.Document{a, b} {
		if got, err := s.LoadByID(ctx, d.Plan.ID); err != nil || !reflect.DeepEqual(got, d) {
			t.Errorf("plan %s changed by a dry run (%v)", d.Plan.Slug, err)
		}
	}
}

func TestDeletePlans(t *testing.T) {
	ctx := context.Background()
	deletePlans := func(s *Store, ids ...string) ([]plan.Document, error) {
		var docs []plan.Document
		err := s.Update(ctx, func(tx *Tx) (err error) {
			docs, err = tx.DeletePlans(ctx, ids)
			return err
		})
		return docs, err
	}

	t.Run("both", func(t *testing.T) {
		s, _ := openTemp(t)
		a, b := twoPlans(t, s)
		docs, err := deletePlans(s, b.Plan.ID, a.Plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(docs) != 2 || !reflect.DeepEqual(docs[0], b) || !reflect.DeepEqual(docs[1], a) {
			t.Errorf("returned documents aren't the plans as they were, in order")
		}
		for _, table := range []string{"plans", "phases", "tasks"} {
			if n := count(t, s, table); n != 0 {
				t.Errorf("%s: %d rows left", table, n)
			}
		}
	})

	for name, ids := range map[string]func(a, b plan.Document) []string{
		"unknown id": func(a, b plan.Document) []string { return []string{a.Plan.ID, "00000000-0000-7000-8000-0000000000ff"} },
		"repeated":   func(a, b plan.Document) []string { return []string{a.Plan.ID, b.Plan.ID, a.Plan.ID} },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := openTemp(t)
			a, b := twoPlans(t, s)
			before := count(t, s, "tasks")
			_, err := deletePlans(s, ids(a, b)...)
			if err == nil {
				t.Fatal("no error")
			}
			if name == "unknown id" && (!errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "0000000000ff")) {
				t.Errorf("error %q doesn't name the unknown ID as not found", err)
			}
			if count(t, s, "plans") != 2 || count(t, s, "tasks") != before {
				t.Error("a failed delete removed rows")
			}
		})
	}
}

// TestUpdateWriteErrorRollsBack: a failure after every check passed and every write
// ran, such as a full disk at commit, keeps none of the batch.
func TestUpdateWriteErrorRollsBack(t *testing.T) {
	s, _ := openTemp(t)
	a, b := twoPlans(t, s)
	ctx := context.Background()
	diskFull := errors.New("disk full")
	s.beforeCommit = func() error { return diskFull }
	err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.Save(ctx, retitle(a, "changed")); err != nil {
			return err
		}
		_, err := tx.DeletePlans(ctx, []string{b.Plan.ID})
		return err
	})
	s.beforeCommit = nil
	if !errors.Is(err, diskFull) {
		t.Fatalf("got %v, want the write error", err)
	}
	for _, d := range []plan.Document{a, b} {
		if got, err := s.LoadByID(ctx, d.Plan.ID); err != nil || !reflect.DeepEqual(got, d) {
			t.Errorf("plan %s changed by a failed batch (%v)", d.Plan.Slug, err)
		}
	}
}

// TestUpdateSecondPlanFails: the first plan's save ran, the second plan's save fails
// its validation, and the first plan is unchanged.
func TestUpdateSecondPlanFails(t *testing.T) {
	s, _ := openTemp(t)
	a, b := twoPlans(t, s)
	ctx := context.Background()
	err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.Save(ctx, retitle(a, "changed")); err != nil {
			return err
		}
		bad := clone(b)
		bad.Tasks[0].Slug = "not a slug"
		_, err := tx.Save(ctx, bad)
		return err
	})
	if err == nil {
		t.Fatal("invalid second plan saved")
	}
	if got, _ := s.LoadByID(ctx, a.Plan.ID); !reflect.DeepEqual(got, a) {
		t.Error("first plan changed though the second failed")
	}
}

// TestUpdatedAtSubSecond: two writes in the same second leave different updated_at
// values, so the stale-write check sees the second.
func TestUpdatedAtSubSecond(t *testing.T) {
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	id := d.Tasks[0].ID
	seen := map[string]bool{updatedAt(t, s, "tasks", id): true}
	for i := range 5 {
		d = save(t, s, retitle(d, fmt.Sprint("t", i))).Doc
		u := updatedAt(t, s, "tasks", id)
		if seen[u] {
			t.Fatalf("write %d reused updated_at %s", i, u)
		}
		if len(u) != len("2026-11-28T12:00:00.000000Z") {
			t.Errorf("updated_at %q isn't fixed-width microseconds", u)
		}
		seen[u] = true
	}
}

// TestViewReportsWarnings: what a read warns about reaches the warn hook once it ends, as an
// Update's does, and nothing when it fails.
func TestViewReportsWarnings(t *testing.T) {
	s, _ := openTemp(t)
	var warns []string
	s.SetWarn(func(m string) { warns = append(warns, m) })
	ctx := context.Background()
	if err := s.View(ctx, func(tx *Tx) error { tx.Warn("odd: %d", 1); return nil }); err != nil {
		t.Fatal(err)
	}
	fail := errors.New("fail")
	if err := s.View(ctx, func(tx *Tx) error { tx.Warn("odd: %d", 2); return fail }); !errors.Is(err, fail) {
		t.Fatalf("got %v; want the view's own error", err)
	}
	if !reflect.DeepEqual(warns, []string{"odd: 1"}) {
		t.Errorf("warnings: got %q; want only the one from the view that ended well", warns)
	}
}
