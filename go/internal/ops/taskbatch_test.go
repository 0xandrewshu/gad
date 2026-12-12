package ops_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The task batch and moves, run straight against a store. The CLI's tests
// (bulk_test.go, move_test.go) check every message and shape; these check that the operations work without it.

const (
	phase1    = "00000000-0000-7000-8000-000000000002"
	otherPlan = "00000000-0000-7000-8000-000000001001"
	otherPh   = "00000000-0000-7000-8000-000000001002"
)

// ids makes the IDs of what a batch adds: 0198…-0001, -0002, and so on.
func ids() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("01980000-0000-7000-8000-%012x", n)
	}
}

// items makes a wrapped input of JSON objects, as the CLI reads a {"tasks": […]} body.
func items(t *testing.T, objs ...string) ops.BulkInput {
	t.Helper()
	in := ops.BulkInput{Noun: "tasks", Name: "<test>", Wrapped: true, List: true}
	for _, s := range objs {
		o, err := ops.DecodeObject([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		id, _, _ := o.Str("id")
		in.Items, in.IDs = append(in.Items, o), append(in.IDs, id)
	}
	return in
}

// batch runs fn on a task batch of in, in one write transaction.
func batch(t *testing.T, st *store.Store, in ops.BulkInput, fn func(*ops.TaskBatch) ([]plan.StoredTask, error)) ([]plan.StoredTask, error) {
	t.Helper()
	ctx := context.Background()
	var out []plan.StoredTask
	err := st.Update(ctx, func(tx *store.Tx) (err error) {
		out, err = fn(ops.NewTaskBatch(ctx, tx, in, ids()))
		return err
	})
	return out, err
}

func TestTaskBatchCreateUpdateDelete(t *testing.T) {
	st := basic(t)

	in := items(t,
		`{"phase_id": "`+phase1+`", "title": "First new"}`,
		`{"phase_id": "`+phase1+`", "title": "Second new", "priority": "high", "blocks": ["1.3"]}`,
	)
	created, err := batch(t, st, in, func(b *ops.TaskBatch) ([]plan.StoredTask, error) {
		var got []string
		for i := range in.Items {
			id, err := b.Create(i)
			if err != nil {
				return nil, in.ItemErr(i, err)
			}
			got = append(got, id)
		}
		for i, id := range got {
			if err := b.Block(i, id); err != nil {
				return nil, in.ItemErr(i, err)
			}
		}
		if err := b.Finish(); err != nil {
			return nil, err
		}
		return b.Result(got)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 || created[0].Slug != "1.3" || created[1].Slug != "1.4" || created[1].Priority != plan.PriorityHigh {
		t.Fatalf("created %+v; want 1.3 and 1.4 (high)", created)
	}
	doc, err := st.Load(context.Background(), "basic")
	if err != nil {
		t.Fatal(err)
	}
	if !hasBlocker(doc, created[0].ID, created[1].ID) {
		t.Errorf("1.3 doesn't wait on 1.4; blockers %+v", doc.Blockers)
	}

	// Two updates in one batch, swapping slugs: the clash check waits until both have run.
	a, b := created[0].ID, created[1].ID
	in = items(t, `{"id": "`+a+`", "slug": "1.4", "title": "Renamed"}`, `{"id": "`+b+`", "slug": "1.3"}`)
	updated, err := batch(t, st, in, func(tb *ops.TaskBatch) ([]plan.StoredTask, error) {
		for i := range in.Items {
			if err := tb.Update(i); err != nil {
				return nil, in.ItemErr(i, err)
			}
		}
		if err := tb.Finish(); err != nil {
			return nil, err
		}
		return tb.Result(in.IDs)
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated[0].Slug != "1.4" || updated[0].Title != "Renamed" || updated[1].Slug != "1.3" {
		t.Errorf("updated %+v; want the slugs swapped and the title changed", updated)
	}

	// A stale write names its item, and saves nothing.
	in = items(t, `{"id": "`+a+`", "title": "Late", "updated_at": "2020-01-01T00:00:00Z"}`)
	_, err = batch(t, st, in, func(tb *ops.TaskBatch) ([]plan.StoredTask, error) {
		if err := tb.Update(0); err != nil {
			return nil, in.ItemErr(0, err)
		}
		return nil, tb.Finish()
	})
	if !errors.Is(err, store.ErrStale) || !strings.HasPrefix(err.Error(), "<test>: tasks[0] ("+a+"): ") {
		t.Errorf("stale update: %v; want ErrStale, naming tasks[0]", err)
	}
	if doc, err := st.Load(context.Background(), "basic"); err != nil {
		t.Fatal(err)
	} else {
		for _, task := range doc.Tasks {
			if task.ID == a && task.Title != "Renamed" {
				t.Errorf("the stale update saved: title %q", task.Title)
			}
		}
	}

	in = items(t, `{"id": "`+a+`"}`, `{"id": "`+b+`", "plan_id": "`+basicPlan+`"}`)
	deleted, err := batch(t, st, in, func(tb *ops.TaskBatch) ([]plan.StoredTask, error) {
		var out []plan.StoredTask
		for i := range in.Items {
			got, err := tb.Remove(i)
			if err != nil {
				return nil, in.ItemErr(i, err)
			}
			out = append(out, got)
		}
		return out, tb.Finish()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 2 || deleted[0].Title != "Renamed" {
		t.Errorf("deleted %+v; want both tasks as they were", deleted)
	}
	if doc, err = st.Load(context.Background(), "basic"); err != nil {
		t.Fatal(err)
	}
	for _, task := range doc.Tasks {
		if task.ID == a || task.ID == b {
			t.Errorf("task %s is still stored after delete", task.Slug)
		}
	}
}

// hasBlocker says whether task waits on blocking.
func hasBlocker(doc plan.Document, task, blocking string) bool {
	for _, x := range doc.Blockers {
		if string(x.TaskID) == task && string(x.BlockingTaskID) == blocking {
			return true
		}
	}
	return false
}

func TestMoveTasks(t *testing.T) {
	st := basic(t)
	ctx := context.Background()
	// A second plan, basic.json with other IDs, to move to.
	data, err := os.ReadFile("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("-8000-000000000"), []byte("-8000-000000001"))
	data = bytes.Replace(data, []byte(`"slug": "basic"`), []byte(`"slug": "other"`), 1)
	other, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(ctx, other); err != nil {
		t.Fatal(err)
	}

	m, err := ops.MoveItem(items(t, `{"id": "`+basicTask+`", "phase_id": "`+otherPh+`"}`).Items[0])
	if err != nil {
		t.Fatal(err)
	}
	in := items(t, `{"id": "`+basicTask+`"}`)
	var moved []plan.StoredTask
	var notes []string
	err = st.Update(ctx, func(tx *store.Tx) (err error) {
		moved, notes, err = ops.MoveTasks(ctx, tx, in, ids(), []ops.TaskMove{m})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 2 || moved[0].ID != basicTask || moved[1].PlanID != otherPlan || moved[1].Title != moved[0].Title || len(notes) != 1 {
		t.Errorf("moved %+v, notes %q; want the original, then its copy in plan other", moved, notes)
	}

	_, err = ops.MoveItem(items(t, `{"id": "`+basicTask+`"}`).Items[0])
	if err == nil || !strings.Contains(err.Error(), "phase_id is required") {
		t.Errorf("move without phase_id: %v; want phase_id is required", err)
	}
}

// A moved task's wait takes the priority the other plan's question already gave its wait on the same task, and doesn't
// bring its own.
func TestMoveTaskKeepsWaitPriority(t *testing.T) {
	st := basic(t)
	ctx := context.Background()
	const awaited = "00000000-0000-7000-8000-000000000003" // 1.1
	data, err := os.ReadFile("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("-8000-000000000"), []byte("-8000-000000001"))
	data = bytes.Replace(data, []byte(`"slug": "basic"`), []byte(`"slug": "other"`), 1)
	other, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	newID := ids()
	asked := newID()
	other.Blockers = append(other.Blockers, plan.Blocker{ID: asked, PlanID: otherPlan, Slug: "B1", Title: "Ready?", Kind: plan.BlockerQuestion})
	other.Waits = append(other.Waits, plan.Wait{ID: newID(), PlanID: otherPlan, BlockerID: plan.NullID(asked), BlockingTaskID: awaited})
	if _, err := st.Save(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE blockers SET priority = 'high' WHERE plan_id = ? AND watched_task_id = ?`, otherPlan, awaited); err != nil {
		t.Fatal(err)
	}
	m, err := ops.MoveItem(items(t, `{"id": "`+basicTask+`", "phase_id": "`+otherPh+`"}`).Items[0])
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "basic")
		if err != nil {
			return err
		}
		doc.Blockers = append(doc.Blockers, plan.Blocker{ID: newID(), PlanID: doc.Plan.ID, TaskID: basicTask, BlockingTaskID: awaited, Kind: plan.BlockerTask, Priority: plan.PriorityLow})
		_, err = tx.Save(ctx, doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(ctx, func(tx *store.Tx) error {
		_, _, err := ops.MoveTasks(ctx, tx, items(t, `{"id": "`+basicTask+`"}`), newID, []ops.TaskMove{m})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := st.DB().QueryRow(`SELECT priority FROM blockers WHERE plan_id = ? AND watched_task_id = ?`, otherPlan, awaited).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "high" {
		t.Errorf("the other plan's wait is %s after the move, want high", got)
	}
}
