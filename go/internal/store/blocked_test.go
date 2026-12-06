package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gad/internal/plan"
)

// blockedFixture stores plan-b (1.1 ⌛, 1.2 ⬜) and returns it, with warnings collected.
func blockedFixture(t *testing.T) (*Store, plan.Document, *[]string) {
	t.Helper()
	s, _ := openTemp(t)
	fakeClock(s)
	var warns []string
	s.SetWarn(func(m string) { warns = append(warns, m) })
	return s, save(t, s, planB()).Doc, &warns
}

func statusOf(t *testing.T, s *Store, planSlug, taskSlug string) plan.Status {
	t.Helper()
	return task(load(t, s, planSlug), taskSlug).Status
}

// waits returns d with a task blocker: taskSlug waits on onSlug.
func waits(d plan.Document, taskSlug, onSlug string) plan.Document {
	d = clone(d)
	d.Blockers = append(append([]plan.Blocker(nil), d.Blockers...), plan.Blocker{
		ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, taskSlug).ID),
		BlockingTaskID: plan.NullID(task(d, onSlug).ID), Slug: fmt.Sprintf("blocker-%d", len(d.Blockers)+1), Kind: plan.BlockerTask,
	})
	return d
}

func withStatus(d plan.Document, slug string, st plan.Status) plan.Document {
	d = clone(d)
	task(d, slug).Status = st
	return d
}

func TestBlockerBlocksAndUnblocks(t *testing.T) {
	s, d, warns := blockedFixture(t)
	// 1.1 ⌛ waits on 1.2: it becomes 🚫.
	d = save(t, s, waits(d, "1.1", "1.2")).Doc
	if got := task(d, "1.1").Status; got != plan.StatusBlocked {
		t.Fatalf("1.1 with an open blocker: %s", got)
	}
	if len(*warns) != 1 || (*warns)[0] != "plan-b:1.1: ⌛ → 🚫: it has an open blocker (task_1.1_1.2: waits on 1.2)" {
		t.Errorf("warnings: %q", *warns)
	}
	// 1.2 done: 1.1 has no Work Log entry, so it goes back to ⬜.
	d = save(t, s, withStatus(d, "1.2", plan.StatusCompleted)).Doc
	if got := task(d, "1.1").Status; got != plan.StatusTodo {
		t.Errorf("1.1 after its blocker closed, no log: %s", got)
	}
	if (*warns)[1] != "plan-b:1.1: 🚫 → ⬜: its blockers have closed" {
		t.Errorf("warnings: %q", *warns)
	}

	// Again, with a Work Log entry: back to ⌛.
	d = withStatus(d, "1.2", plan.StatusInProgress)
	d.Notes = []plan.Note{{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, "1.1").ID), Slug: "log-1", Kind: plan.NoteLog, Body: "- started"}}
	d = save(t, s, d).Doc // the blocker is open again, but the sync only blocks on blockers it writes
	d = save(t, s, withStatus(d, "1.1", plan.StatusBlocked)).Doc
	d = save(t, s, withStatus(d, "1.2", plan.StatusSkipped)).Doc
	if got := task(d, "1.1").Status; got != plan.StatusInProgress {
		t.Errorf("1.1 after its blocker closed, with a log entry: %s", got)
	}
}

func TestPausedStaysPaused(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = save(t, s, waits(withStatus(d, "1.1", plan.StatusPaused), "1.1", "1.2")).Doc
	if got := task(d, "1.1").Status; got != plan.StatusPaused {
		t.Errorf("paused task with a blocker: %s", got)
	}
}

func TestBlockerAcrossPlansUnblocks(t *testing.T) {
	s, _, warns := blockedFixture(t)
	save(t, s, refsFixture(t)) // blockers-links:1.3 (🚫) waits on plan-b:1.1, among others
	a := load(t, s, "blockers-links")
	a.Waits = nil
	a = save(t, s, a).Doc
	a.Blockers = []plan.Blocker{a.Blockers[2]} // keep only the one on plan-b:1.1
	a.Links = nil
	save(t, s, a)
	b := load(t, s, "plan-b")
	save(t, s, withStatus(b, "1.1", plan.StatusCompleted))
	if got := statusOf(t, s, "blockers-links", "1.3"); got != plan.StatusTodo {
		t.Errorf("blockers-links:1.3 after plan-b:1.1 completed: %s", got)
	}
	if last := (*warns)[len(*warns)-1]; last != "blockers-links:1.3: 🚫 → ⬜: its blockers have closed" {
		t.Errorf("warnings: %q", *warns)
	}
}

// TestApprovalWithNothingToLookAt: the warning comes when the user can answer, not while what they approve isn't made.
func TestApprovalWithNothingToLookAt(t *testing.T) {
	for _, linked := range []bool{false, true} {
		s, d, warns := blockedFixture(t)
		d = clone(d)
		body := "Look.\n\n- Approve: go.\n- Request changes: say so."
		q := plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerQuestion, Slug: "1.9", Title: "Approve?", Body: &body}
		if linked {
			files := "- [Mock](https://example.com)"
			q.RelevantFiles = &files
		}
		d.Blockers = append(d.Blockers, q)
		d.Waits = append(d.Waits, plan.Wait{ID: plan.WaitID(q.ID, task(d, "1.1").ID), PlanID: d.Plan.ID, BlockerID: plan.NullID(q.ID), BlockingTaskID: plan.NullID(task(d, "1.1").ID)})
		d = save(t, s, d).Doc
		if strings.Contains(strings.Join(*warns, "\n"), "approval") {
			t.Errorf("while it waits: %q", *warns)
		}
		save(t, s, withStatus(d, "1.1", plan.StatusCompleted))
		if got := strings.Contains(strings.Join(*warns, "\n"), "plan-b:1.9: the question asks for an approval and links nothing"); got == linked {
			t.Errorf("linked %v: %q", linked, *warns)
		}
	}
}

// TestDateBlockerUnblocksOnWrite: a date blocker whose day has come unblocks on the next write,
// in any plan, but a read leaves the status as stored.
func TestDateBlockerUnblocksOnWrite(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = clone(d)
	d.Blockers = []plan.Blocker{{
		ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, "1.2").ID),
		Slug: "blocker-1", Kind: plan.BlockerDate, NotBefore: str("2999-01-01"),
	}}
	save(t, s, d)
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusBlocked {
		t.Fatalf("1.2 with a date blocker: %s", got)
	}
	// The day arrives (written outside gad, as time passing would).
	if _, err := s.DB().Exec("UPDATE blockers SET not_before = '2000-01-01'"); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusBlocked {
		t.Errorf("a read changed the status: %s", got)
	}
	save(t, s, basic(t)) // a write to another plan
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusTodo {
		t.Errorf("after a write: %s", got)
	}
}

// Editing a 🚫 task whose only blocker has expired isn't refused: the save unblocks it.
func TestEditTaskWithExpiredBlocker(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = clone(d)
	d.Blockers = []plan.Blocker{{
		ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, "1.2").ID),
		Slug: "blocker-1", Kind: plan.BlockerDate, NotBefore: str("2999-01-01"),
	}}
	save(t, s, d)
	if _, err := s.DB().Exec("UPDATE blockers SET not_before = '2000-01-01'"); err != nil {
		t.Fatal(err)
	}
	d = load(t, s, "plan-b")
	for i := range d.Tasks {
		if d.Tasks[i].Slug == "1.2" {
			d.Tasks[i].Title = "Renamed" // status still 🚫, as loaded
		}
	}
	save(t, s, d)
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusTodo {
		t.Errorf("after the edit: %s", got)
	}
}

func wantStatusError(t *testing.T, err error, want string) {
	t.Helper()
	var se *StatusError
	if !errors.As(err, &se) || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want a StatusError containing %q", err, want)
	}
}

func TestStatusRefusalsAndForce(t *testing.T) {
	s, d, _ := blockedFixture(t)
	ctx := context.Background()

	// 🚫 by hand with no open blocker.
	_, err := s.Save(ctx, withStatus(d, "1.2", plan.StatusBlocked))
	wantStatusError(t, err, "tasks[1] ("+planB12+"): 1.2: status blocked is invalid: it has no open blocker")

	// ⌛ by hand while a blocker it had is open.
	d = save(t, s, waits(d, "1.2", "1.1")).Doc // 1.2 ⬜ → 🚫
	_, err = s.Save(ctx, withStatus(d, "1.2", plan.StatusInProgress))
	wantStatusError(t, err, "1.2: status in_progress while blockers are open: task_1.2_1.1: waits on 1.1; resolve them first")

	// Both pass with --force, and the forced ⌛ sticks through a later write.
	s.SetForce(true)
	d = save(t, s, withStatus(d, "1.2", plan.StatusInProgress)).Doc
	s.SetForce(false)
	d = save(t, s, withStatus(d, "1.1", plan.StatusPaused)).Doc
	if got := task(d, "1.2").Status; got != plan.StatusInProgress {
		t.Errorf("forced ⌛ after a later write: %s", got)
	}
	s.SetForce(true)
	d = save(t, s, withStatus(d, "1.1", plan.StatusBlocked)).Doc
	s.SetForce(false)
	if got := task(d, "1.1").Status; got != plan.StatusBlocked {
		t.Errorf("forced 🚫: %s", got)
	}
}

// A completed or archived plan isn't refused for its statuses: loading an archived plan's file whose
// 🚫 task waited on a task that has finished since saves, and the 🚫 moves to ⬜.
func TestClosedPlanStatusesNotRefused(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = withStatus(waits(withStatus(d, "1.1", plan.StatusCompleted), "1.2", "1.1"), "1.2", plan.StatusBlocked)
	if _, err := s.Save(context.Background(), d); err == nil {
		t.Fatal("an active plan's 🚫 with no open blocker was saved")
	}
	ctx := context.Background()
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.SetPlanStatus(ctx, d.Plan.ID, plan.PlanArchived); return err }); err != nil {
		t.Fatal(err)
	}
	// A 🚫 with no blockers at all is still refused. The document doesn't say the plan is archived, as a file doesn't.
	_, err := s.Save(ctx, withStatus(d, "1.1", plan.StatusBlocked))
	wantStatusError(t, err, "1.1: status blocked is invalid")
	save(t, s, d)
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusTodo {
		t.Errorf("1.2 after loading: %s, want ⬜", got)
	}
}

// TestNewBlockedWithClosedBlockers: a plan stored for the first time, such as a closed plan's
// file when a lost database is rebuilt, may have a 🚫 task whose blockers have all closed since
// the file was written. It's saved and unblocked. A new 🚫 task with no blockers is refused.
func TestNewBlockedWithClosedBlockers(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	var warns []string
	s.SetWarn(func(m string) { warns = append(warns, m) })
	d := withStatus(withStatus(waits(planB(), "1.2", "1.1"), "1.1", plan.StatusCompleted), "1.2", plan.StatusBlocked)
	if got := task(save(t, s, d).Doc, "1.2").Status; got != plan.StatusTodo {
		t.Errorf("1.2: %s", got)
	}
	if len(warns) != 1 || warns[0] != "plan-b:1.2: 🚫 → ⬜: its blockers have closed" {
		t.Errorf("warnings: %q", warns)
	}

	s, _ = openTemp(t)
	_, err := s.Save(context.Background(), withStatus(planB(), "1.2", plan.StatusBlocked))
	wantStatusError(t, err, "1.2: status blocked is invalid: it has no open blocker")
}

// TestStoredBlockedWithoutBlocker: a task stored as 🚫 before blockers existed is left as
// it is, refused only by a save that changes it.
func TestStoredBlockedWithoutBlocker(t *testing.T) {
	s, _, _ := blockedFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec("UPDATE tasks SET status = 'blocked' WHERE id = ?", planB12); err != nil {
		t.Fatal(err)
	}
	d := load(t, s, "plan-b")
	var bad []string
	if err := s.View(ctx, func(tx *Tx) (err error) { bad, err = tx.InvalidBlocked(ctx, planBID); return err }); err != nil || len(bad) != 1 || bad[0] != planB12 {
		t.Fatalf("InvalidBlocked: %v, %v", bad, err)
	}
	// A save that changes another task passes, and leaves it alone.
	d = save(t, s, withStatus(d, "1.1", plan.StatusCompleted)).Doc
	if got := task(d, "1.2").Status; got != plan.StatusBlocked {
		t.Errorf("untouched 🚫 task: %s", got)
	}
	// One that changes it fails, unless --force.
	retitled := clone(d)
	task(retitled, "1.2").Title = "Renamed"
	_, err := s.Save(ctx, retitled)
	wantStatusError(t, err, "1.2: status blocked is invalid")
	s.SetForce(true)
	save(t, s, retitled)
}
