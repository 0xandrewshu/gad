package activity

import (
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

type row = map[string]any

func with(r row, kv ...any) row {
	out := row{}
	for k, v := range r {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func add(e, id string, r row) store.ActivityRow {
	return store.ActivityRow{Entity: e, ID: id, After: r}
}

func del(e, id string, r row) store.ActivityRow {
	return store.ActivityRow{Entity: e, ID: id, Before: r}
}

func upd(e, id string, r row, kv ...any) store.ActivityRow {
	return store.ActivityRow{Entity: e, ID: id, Before: r, After: with(r, kv...)}
}

// sentence writes the bold parts between stars.
func sentence(d Description) string {
	var b strings.Builder
	for _, p := range d.Sentence {
		if p.Bold {
			b.WriteString("*" + p.Text + "*")
		} else {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

var (
	thePlan = row{"title": "Shop", "status": "active", "slug": "shop", "objective": "Sell"}
	t1      = row{"slug": "1.1", "title": "Build it", "kind": "task", "status": "in_progress", "phase_id": "p1"}
	t2      = row{"slug": "1.2", "title": "Ship it", "kind": "task", "status": "todo", "phase_id": "p1"}
	q1      = row{"slug": "1.3", "title": "Keep it?", "kind": "user_question"}
	q2      = row{"slug": "1.4", "title": "Sell it?", "kind": "user_question"}
	b1      = row{"slug": "B1", "title": "Merge it", "kind": "user_action"}
	ext1    = row{"slug": "B2", "title": "Vendor quota", "kind": "external"}
	todo    = row{"slug": "todo-1", "title": "Polish it", "kind": "todo", "status": "todo"}
)

func names(id string) (plan.Task, error) {
	for k, r := range map[string]row{"t1": t1, "t2": t2, "q1": q1, "q2": q2, "b1": b1} {
		if k == id {
			return plan.Task{ID: id, Slug: str(r, "slug"), Title: str(r, "title"), Kind: plan.TaskKind(str(r, "kind"))}, nil
		}
	}
	return plan.Task{ID: id}, nil
}

func TestDescribe(t *testing.T) {
	comment := func(kind, on string, kv ...any) row {
		return with(row{"kind": kind, "blocker_id": on, "body": "Because."}, kv...)
	}
	for _, tc := range []struct {
		name string
		rows []store.ActivityRow
		kind Kind
		want string
	}{
		{"plan added", []store.ActivityRow{add("plans", "p", thePlan), add("tasks", "t1", t1)}, KindPlan, "Added the plan *Shop*"},
		{"plan deleted", []store.ActivityRow{del("tasks", "t1", t1), del("plans", "p", thePlan)}, KindPlan, "Deleted the plan *Shop*"},
		{"plan closed", []store.ActivityRow{upd("plans", "p", thePlan, "status", "completed")}, KindPlan, "Closed the plan *Shop*"},
		{"plan archived", []store.ActivityRow{upd("plans", "p", thePlan, "status", "archived")}, KindPlan, "Archived the plan *Shop*"},
		{"plan paused", []store.ActivityRow{upd("plans", "p", thePlan, "status", "paused")}, KindPlan, "Paused the plan *Shop*"},
		{"plan resumed", []store.ActivityRow{upd("plans", "p", with(thePlan, "status", "paused"), "status", "active")}, KindPlan, "Resumed the plan *Shop*"},
		{"plan reopened", []store.ActivityRow{upd("plans", "p", with(thePlan, "status", "archived"), "status", "active")}, KindPlan, "Made the plan active again: *Shop*"},
		{"plan priority", []store.ActivityRow{upd("plans", "p", with(thePlan, "priority", "medium"), "priority", "highest")}, KindPlan, "Set the priority of the plan *Shop* to *Highest*"},
		{"plan closed, recorded before priorities", []store.ActivityRow{upd("plans", "p", thePlan, "status", "completed", "priority", "medium")}, KindPlan, "Closed the plan *Shop*"},
		{"plan objective", []store.ActivityRow{upd("plans", "p", thePlan, "objective", "Sell more")}, KindTask, "Edited the plan's text"},
		{"plan tagged", []store.ActivityRow{upd("plans", "p", with(thePlan, "tags", `["ci"]`), "tags", `["ci","ui","web"]`)}, KindPlan, "Tagged the plan *Shop* with *ui, web*"},
		{"plan untagged", []store.ActivityRow{upd("plans", "p", with(thePlan, "tags", `["ci","ui"]`), "tags", `["ci"]`)}, KindPlan, "Took the tag *ui* off the plan *Shop*"},
		{"plan retagged", []store.ActivityRow{upd("plans", "p", with(thePlan, "tags", `["ci","ui"]`), "tags", `["web"]`)}, KindPlan, "Tagged the plan *Shop* with *web* and took the tags *ci, ui* off the plan *Shop*"},
		{"phase added", []store.ActivityRow{add("phases", "p2", row{"slug": "2", "title": "Grow"}), add("tasks", "x", with(t2, "slug", "2.1", "phase_id", "p2"))}, KindPlan, "Added *Phase 2* Grow with 1 task"},
		{"task completed", []store.ActivityRow{upd("tasks", "t1", t1, "status", "completed", "comments", "done")}, KindTask, "Completed *1.1* Build it"},
		{"and another started", []store.ActivityRow{upd("tasks", "t1", t1, "status", "completed"), upd("tasks", "t2", t2, "status", "in_progress")}, KindTask, "Completed *1.1* Build it and started *1.2* Ship it"},
		{"gad's own blocked status", []store.ActivityRow{upd("tasks", "t2", with(t2, "status", "blocked"), "status", "todo")}, KindTask, "Changed nothing that shows in the plan"},
		{"two edited", []store.ActivityRow{upd("tasks", "t1", t1, "design", "x"), upd("tasks", "t2", t2, "title", "y")}, KindTask, "Edited *1.1* and *1.2*"},
		{"task deleted", []store.ActivityRow{del("tasks", "t2", t2)}, KindTask, "Deleted *1.2* Ship it"},
		{"to-do", []store.ActivityRow{add("tasks", "x", todo)}, KindTask, "Saved for later: *Polish it*"},
		{"question asked", []store.ActivityRow{add("blockers", "q1", q1)}, KindAnswer, "Asked *1.3* Keep it?"},
		{"answered", []store.ActivityRow{upd("blockers", "q1", q1, "resolved_at", "now", "outcome", "A: Yes"), add("comments", "c", comment("answer", "q1"))}, KindAnswer, "Answered *1.3* Keep it?"},
		{"two answered", []store.ActivityRow{upd("blockers", "q1", q1, "resolved_at", "now", "outcome", "A"), upd("blockers", "q2", q2, "resolved_at", "now", "outcome", "B")}, KindAnswer, "Answered *1.3* and *1.4*"},
		{"answer changed", []store.ActivityRow{upd("blockers", "q1", with(q1, "resolved_at", "now", "outcome", "A"), "outcome", "B")}, KindAnswer, "Changed the answer to *1.3* Keep it?"},
		{"answer taken back", []store.ActivityRow{upd("blockers", "q1", with(q1, "resolved_at", "now", "outcome", "A"), "outcome", nil, "resolved_at", nil)}, KindAnswer, "Took back the answer to *1.3* Keep it?"},
		{"sent back twice", []store.ActivityRow{upd("blockers", "q1", q1, "outcome", "Clarify: how?"), add("comments", "c", comment("send_back", "q1")), add("comments", "d", comment("send_back", "q1"))}, KindAnswer, "Sent back *1.3* Keep it?"},
		{"rewritten", []store.ActivityRow{upd("blockers", "q1", q1, "body", "Better"), add("comments", "c", comment("rewrite", "q1"))}, KindAnswer, "Rewrote the question *1.3* Keep it?"},
		{"reviewed", []store.ActivityRow{add("comments", "c", comment("review", "q1", "verdict", "fine"))}, KindAnswer, "Reviewed the answer to *1.3* Keep it?"},
		{"concern", []store.ActivityRow{add("comments", "c", comment("review", "q1", "verdict", "concern"))}, KindAnswer, "Raised a concern about the answer to *1.3* Keep it?"},
		{"dropped", []store.ActivityRow{upd("blockers", "q1", q1, "resolved_at", "now", "outcome", "Dropped: not needed")}, KindAnswer, "Dropped the question *1.3* Keep it?"},
		{"question edited", []store.ActivityRow{upd("blockers", "q1", q1, "title", "Keep them?")}, KindAnswer, "Edited the question *1.3* Keep them?"},
		{"file", []store.ActivityRow{add("artifacts", "a", row{"title": "Mockup", "target": "https://x"})}, KindFile, "Added the file *Mockup*"},
		{"log alone", []store.ActivityRow{add("notes", "n", row{"kind": "log", "task_id": "t1", "body": "- Tried it"})}, KindTask, "Wrote in the Work Log about *1.1* Build it"},
		{"log with the task", []store.ActivityRow{add("notes", "n", row{"kind": "log", "task_id": "t1", "body": "- Did it"}), upd("tasks", "t1", t1, "status", "completed")}, KindTask, "Completed *1.1* Build it"},
		{"section", []store.ActivityRow{upd("notes", "n", row{"kind": "background", "body": "a"}, "body", "b")}, KindTask, "Edited the plan's text"},
		{"section as stored now", []store.ActivityRow{upd("plan_sections", "p/background", row{"field": "background", "body": "a"}, "body", "b")}, KindTask, "Edited the plan's text"},
		{"log as stored now", []store.ActivityRow{add("work_log", "w", row{"task_id": "t1", "body": "- Tried it"})}, KindTask, "Wrote in the Work Log about *1.1* Build it"},
		{"blocker", []store.ActivityRow{add("blockers", "b", row{"watched_task_id": "t1", "kind": "task"}), add("blocker_waits", "w", row{"task_id": "t2", "blocker_id": "b"})}, KindTask, "Changed what *1.2* Ship it waits on"},
		{"action filed", []store.ActivityRow{add("blockers", "b1", b1), add("blocker_waits", "w", row{"task_id": "t2", "blocker_id": "b1"})}, KindAnswer, "Filed for the user: *B1* Merge it"},
		{"action resolved", []store.ActivityRow{upd("blockers", "b1", b1, "resolved_at", "now", "outcome", "done"), add("comments", "c", row{"kind": "answer", "blocker_id": "b1", "body": "done"})}, KindAnswer, "Resolved *B1* Merge it"},
		{"comment on an action", []store.ActivityRow{add("comments", "c", row{"kind": "comment", "blocker_id": "b1", "body": "Soon."})}, KindAnswer, "Commented on *B1* Merge it"},
		{"wait", []store.ActivityRow{add("blocker_waits", "w", row{"task_id": "t2", "blocker_id": "b1"})}, KindTask, "Changed what *1.2* Ship it waits on"},
		{"external resolved", []store.ActivityRow{upd("blockers", "e1", ext1, "resolved_at", "now", "outcome", "came"), upd("tasks", "t2", with(t2, "status", "blocked"), "status", "todo")}, KindTask, "Resolved the blocker *Vendor quota*"},
		{"external reopened", []store.ActivityRow{upd("blockers", "e1", with(ext1, "resolved_at", "now", "outcome", "came"), "resolved_at", nil, "outcome", nil), upd("tasks", "t2", t2, "status", "blocked")}, KindTask, "Reopened the blocker *Vendor quota*"},
		{"two external resolved", []store.ActivityRow{upd("blockers", "e1", ext1, "resolved_at", "now"), upd("blockers", "e2", with(ext1, "title", "Legal"), "resolved_at", "now")}, KindTask, "Resolved 2 blockers"},
		{"action priority", []store.ActivityRow{upd("blockers", "b1", with(b1, "priority", "medium"), "priority", "high")}, KindAnswer, "Set the priority of *B1* Merge it to *High*"},
		{"answered, recorded before priorities", []store.ActivityRow{upd("blockers", "q1", q1, "resolved_at", "now", "outcome", "A", "priority", "medium")}, KindAnswer, "Answered *1.3* Keep it?"},
		{"external priority", []store.ActivityRow{upd("blockers", "e1", ext1, "priority", "lowest")}, KindTask, "Set the priority of *Vendor quota* to *Lowest*"},
		{"task wait priority", []store.ActivityRow{upd("blockers", "b", row{"watched_task_id": "t1", "kind": "task"}, "priority", "highest")}, KindTask, "Set the priority of the wait on *1.1* Build it to *Highest*"},
		{"changed back", []store.ActivityRow{upd("tasks", "t1", t1)}, KindTask, "Changed nothing that shows in the plan"},
		{"many things", []store.ActivityRow{
			upd("tasks", "t1", t1, "status", "completed"), upd("tasks", "t2", t2, "status", "in_progress"),
			add("artifacts", "a", row{"title": "Mockup"}), upd("plans", "p", thePlan, "status", "archived"),
		}, KindPlan, "Archived the plan *Shop*, completed *1.1* Build it, started *1.2* Ship it and more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Describe(tc.rows, names)
			if err != nil {
				t.Fatal(err)
			}
			if got := sentence(d); got != tc.want || d.Kind != tc.kind {
				t.Errorf("got  %s %q\nwant %s %q", d.Kind, got, tc.kind, tc.want)
			}
			if rows := d.Kind.Rows(); rows != nil { // or the filter would drop it
				ok := false
				for _, r := range tc.rows {
					for _, e := range rows {
						ok = ok || r.Entity == e || e == "questions" && plan.BlockerKind(str(cmpRow(r), "kind")).OnUser()
					}
				}
				if !ok {
					t.Errorf("%s wrote none of %v", d.Kind, rows)
				}
			}
		})
	}
}

func TestDetails(t *testing.T) {
	long := strings.Repeat("a word ", 200)
	d, err := Describe([]store.ActivityRow{
		upd("tasks", "t1", with(t1, "design", long+"old"+long), "status", "completed", "design", long+"new"+long),
		upd("notes", "n", row{"kind": "log", "task_id": "t1", "body": "- One"}, "body", "- One\n- Two"),
	}, names)
	if err != nil || len(d.Details) != 3 {
		t.Fatalf("%+v, %v", d.Details, err)
	}
	if s := d.Details[0]; s.Label != "1.1 status" || *s.From != "in_progress" || *s.To != "completed" {
		t.Errorf("status: %+v", s)
	}
	if s := d.Details[1]; !strings.Contains(*s.From, "old") || !strings.Contains(*s.To, "new") || len(*s.From) > 150 {
		t.Errorf("a long text shows more than where it differs: %q, %q", *s.From, *s.To)
	}
	if s := d.Details[2]; s.Text != "- Two" {
		t.Errorf("the log shows more than what was added: %+v", s)
	}
	var many []store.ActivityRow
	for range maxDetails + 5 {
		many = append(many, add("tasks", "x", t2))
	}
	if d, _ := Describe(many, names); len(d.Details) != maxDetails || d.More != 5 {
		t.Errorf("%d details and %d more", len(d.Details), d.More)
	}
	broken := errors.New("broken")
	if _, err := Describe([]store.ActivityRow{add("comments", "c", row{"blocker_id": "t1"})}, func(string) (plan.Task, error) { return plan.Task{}, broken }); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}
}
