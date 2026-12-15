package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// meanwhile changes the demo plan, as another agent does while a run works.
func (f agentFixture) meanwhile(fn func(*plan.Document)) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		tx.As(store.Change{Actor: "agent", Command: "tasks update", Session: "another"})
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		fn(&doc)
		_, err = tx.SaveByID(ctx, doc)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// retitle renames a task, and logWork writes a Work Log entry.
func retitle(number, title string) func(*plan.Document) {
	return func(d *plan.Document) {
		d.Tasks[slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == number })].Title = title
	}
}

func logWork(d *plan.Document) {
	d.Notes = append(d.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteLog, Body: "### 2026-12-12\n\nDid some.\n"})
}

func (f agentFixture) ran() int {
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	return len(f.runner.runs)
}

// settled waits for a run to end, and gives what each test reads: the plan's comments.
func (f agentFixture) settled() []plan.Comment {
	f.t.Helper()
	f.wait("")
	all, _ := f.comments()
	return all
}

func (f agentFixture) title(number string) string { return f.task(number).Title }

const askRename = "Please rename 1.3 to Build all of it"

// renameReply says that it renamed 1.3, relying on what's given.
func renameReply(says, to string, reliesOn ...any) map[string]any {
	return map[string]any{"reply": says, "changes": []any{map[string]any{
		"op": "edit", "task": "demo:1.3", "old": "Build it", "new": to, "asked": "please rename 1.3", "why": "you asked", "relies_on": reliesOn,
	}}}
}

// TestOtherWorkDoesntStopAChange: what moved in the plan and isn't what the change names leaves the change to be made.
func TestOtherWorkDoesntStopAChange(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "clarify", askRename)
	f.send("1.1")
	r := f.run(0)
	f.meanwhile(logWork)
	f.meanwhile(retitle("1.5", "Ship all of it"))
	r.reply(renameReply("I renamed 1.3.", "Build all of it"))
	all := f.settled()
	if len(all) != 3 || all[1].Body != "I renamed 1.3." || all[2].Kind != plan.CommentChanged || f.title("1.3") != "Build all of it" || f.ran() != 1 {
		_, short := f.comments()
		t.Errorf("%d runs, 1.3 is %q:\n%s", f.ran(), f.title("1.3"), short)
	}
}

// TestAskedAgain: when what a change names, or relied on, moved, the author runs once more with the plan as it is now,
// and only the second reply is posted. A second clash posts that reply under what wasn't changed, and proposes it.
func TestAskedAgain(t *testing.T) {
	for _, c := range []struct {
		name     string
		move     func(*plan.Document)
		reliesOn []any
		again    bool // it clashes again
	}{
		{"the task it changes", func(d *plan.Document) {
			v := "Do this one first."
			d.Tasks[slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == "1.3" })].Comments = &v
		}, nil, false},
		{"a task it relied on", retitle("1.5", "Ship all of it"), []any{"demo:1.5"}, false},
		{"a section it relied on", logWork, []any{"Work Log"}, false},
		{"twice", retitle("1.5", "Ship all of it"), []any{"demo:1.5"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.answer("1.1", "clarify", askRename)
			f.send("1.1")
			r := f.run(0)
			f.meanwhile(c.move)
			r.reply(renameReply("First try.", "Build all of it", c.reliesOn...))
			r = f.run(1)
			if all, short := f.comments(); len(all) != 1 || f.title("1.3") != "Build it" {
				t.Errorf("the first try left something: %q\n%s", f.title("1.3"), short)
			}
			for _, want := range []string{"You've answered this once already", "First try.", "gad used none of your answer"} {
				if !strings.Contains(r.req.Prompt, want) {
					t.Errorf("the second prompt doesn't have %q", want)
				}
			}
			if c.name == "a task it relied on" && !strings.Contains(r.req.Prompt, "Ship all of it") {
				t.Error("the second prompt has the plan as it was")
			}
			if c.again {
				f.meanwhile(retitle("1.5", "Ship some of it"))
			}
			r.reply(renameReply("I renamed 1.3.", "Build all of it", c.reliesOn...))
			all := f.settled()
			_, short := f.comments()
			if f.ran() != 2 || len(all) != 3 {
				t.Fatalf("%d runs:\n%s", f.ran(), short)
			}
			if !c.again {
				if all[1].Body != "I renamed 1.3." || all[2].Kind != plan.CommentChanged || f.title("1.3") != "Build all of it" {
					t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
				}
				return
			}
			if !strings.HasPrefix(all[1].Body, "**Nothing was changed.** Task 1.5 (Ship all of it) changed while the agent worked") || !strings.HasSuffix(all[1].Body, "I renamed 1.3.") ||
				!strings.Contains(all[1].Body, "- Change text in demo:1.3") || all[2].Kind != plan.CommentProposed || f.title("1.3") != "Build it" {
				t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
			}
			if e := pageEntry(t, f, "1.1", plan.CommentProposed); e == nil || e.Request == nil || e.Request.Step != store.StepDraft {
				t.Errorf("the proposal on the page: %+v", e)
			}
		})
	}
}

// TestSecondTryFails: the first reply isn't lost when the agent that's asked again fails. One the user stops is.
func TestSecondTryFails(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "clarify", askRename)
	f.send("1.1")
	r := f.run(0)
	f.meanwhile(retitle("1.3", "Build it well"))
	r.reply(renameReply("I renamed 1.3.", "Build all of it"))
	f.run(1).fail(agent.UsageLimit)
	all := f.settled()
	if len(all) != 3 || !strings.HasPrefix(all[1].Body, "**Nothing was changed.** Task 1.3 (Build it)") || !strings.HasSuffix(all[1].Body, "I renamed 1.3.") || f.title("1.3") != "Build it well" {
		_, short := f.comments()
		t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
	}
	n, boom := 0, errors.New("boom")
	for _, problem := range []error{&agent.Error{Problem: agent.Stopped}, errChanged, boom} {
		err := f.agents.twice(nil, func(before *movedError, _ bool) error {
			if before == nil {
				return &movedError{what: []string{"Task 1.3"}}
			}
			return problem
		}, func(agent.Reply, seen) error { n++; return nil })
		if !errors.Is(err, problem) || n != 0 {
			t.Errorf("%v: got %v, saved %d", problem, err, n)
		}
	}
}

// TestOtherAskedAgain: a Something else instead run is asked again too, and after a second clash nothing is made and
// the question is the user's again.
func TestOtherAskedAgain(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "other", askRename+" instead")
	f.send("1.1")
	reply := renameReply("I renamed 1.3.", "Build all of it")
	reply["result"] = "done"
	for i, title := range []string{"Build it well", "Build it fast"} {
		r := f.run(i)
		f.meanwhile(retitle("1.3", title))
		r.reply(reply)
	}
	all := f.settled()
	if len(all) != 3 || !strings.HasPrefix(all[1].Body, "**Nothing was changed.** Task 1.3 (Build it well)") || !strings.Contains(all[1].Body, sendAgain) ||
		all[2].Kind != plan.CommentUnchanged || f.title("1.3") != "Build it fast" || f.ran() != 2 {
		_, short := f.comments()
		t.Errorf("%d runs, 1.3 is %q:\n%s", f.ran(), f.title("1.3"), short)
	}
	if q := f.task("1.1").Question; q.SentBack != "" || q.Status != store.StatusOpen {
		t.Errorf("sent back %q, status %s: want the user's again", q.SentBack, q.Status)
	}
}

// TestRequestReplyAskedAgain: so is the reply to a message on a request.
func TestRequestReplyAskedAgain(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: new("Explain 1.3")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}})
	f.status("1", "done/unchanged")
	if w := f.post("/api/requests/1/comments", `{"body": "`+askRename+`"}`); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.checkQueued()
	r := f.run(1)
	f.meanwhile(retitle("1.3", "Build it well"))
	r.reply(renameReply("First try.", "Build all of it"))
	f.run(2).reply(renameReply("I renamed 1.3.", "Build all of it"))
	for i := 0; i < 300 && f.title("1.3") != "Build all of it well"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	var bodies []string
	for _, m := range f.requestPage("1").Messages {
		bodies = append(bodies, m.Kind+": "+m.HTML)
	}
	if said := strings.Join(bodies, "\n"); f.title("1.3") != "Build all of it well" || strings.Contains(said, "First try.") || !strings.Contains(said, "I renamed 1.3.") {
		t.Errorf("1.3 is %q:\n%s", f.title("1.3"), said)
	}
}
