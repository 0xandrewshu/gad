package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
	"gad/schema"
)

// runs is what `gad runs list p` prints, newest first, checked against its schema: "a started p:1.1 (unfinished)".
func (u undoDB) runs(args ...string) []string {
	u.t.Helper()
	out := u.run("reader", append([]string{"runs", "list", "p"}, args...)...)
	sch, err := schema.Compile("runs.v1.json")
	if err != nil {
		u.t.Fatal(err)
	}
	var v any
	var l struct{ Runs []store.Run }
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		u.t.Fatal(err)
	}
	if err := sch.Validate(v); err != nil {
		u.t.Errorf("output: %v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		u.t.Fatal(err)
	}
	s := []string{}
	for _, r := range l.Runs {
		line := r.Session + " " + r.Action
		if r.Ref != nil {
			line += " " + *r.Ref
		}
		if r.Unfinished {
			line += " (unfinished)"
		}
		s = append(s, line)
	}
	return s
}

// earlier moves everything so far back in time by minutes.
func (u undoDB) earlier(minutes string) {
	u.t.Helper()
	st, err := store.Open(u.t.Context(), u.db)
	if err != nil {
		u.t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // a test
	for _, s := range []string{"runs SET created_at", "blockers SET updated_at", "changes SET created_at"} {
		col := strings.Fields(s)[2]
		if _, err := st.DB().Exec("UPDATE " + s + " = strftime('%Y-%m-%dT%H:%M:%f000Z', " + col + ", '-" + minutes + " minutes')"); err != nil {
			u.t.Fatal(err)
		}
	}
}

func (u undoDB) refuses(session, want string, args ...string) {
	u.t.Helper()
	before := u.runs()
	code, out, errOut := u.try(session, args...)
	if code != ExitError || out != "" || !strings.Contains(errOut, want) {
		u.t.Errorf("%s: gad %s: exit %d, %s%s\nwant %q", session, strings.Join(args, " "), code, out, errOut, want)
	}
	if after := u.runs(); !slices.Equal(before, after) {
		u.t.Errorf("a refused start is logged: %v", after)
	}
}

func (u undoDB) sameRuns(want ...string) {
	u.t.Helper()
	if got := u.runs(); !slices.Equal(got, want) {
		u.t.Errorf("runs %q, want %q", got, want)
	}
}

func TestStartTask(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	status := func(want plan.Status) {
		t.Helper()
		if got := u.task("p:1.1").Status; got != want {
			t.Errorf("1.1 is %s, want %s", got, want)
		}
	}
	u.run("a", "runs", "start", "p:1.1", "--dry-run")
	u.sameRuns()
	u.run("a", "runs", "start", "p:1.1")
	status(plan.StatusInProgress)
	u.run("a", "runs", "start", "p:1.1") // its own
	u.run("a", "tasks", "update", "p:1.1", `{"status":"in_progress"}`)
	u.sameRuns("a started p:1.1 (unfinished)")

	const leave = "p:1.1: another agent started on this "
	for _, args := range [][]string{{"runs", "start", "p:1.1"}, {"runs", "start", "p:1.1", "--dry-run"}, {"tasks", "update", "p:1.1", `{"status":"in_progress"}`}} {
		u.refuses("b", leave, args...)
		u.refuses("b", "Leave it, and take something else: gad tasks next p", args...)
	}
	// Other edits are fine, also of the whole task as it was read.
	u.run("b", "tasks", "update", "p:1.1", `{"priority":"high"}`)
	var whole struct{ Task json.RawMessage }
	if err := json.Unmarshal([]byte(u.run("b", "tasks", "get", "p:1.1")), &whole); err != nil {
		t.Fatal(err)
	}
	u.run("b", "tasks", "update", "p:1.1", string(whole.Task))

	u.earlier("4")
	u.refuses("b", "Leave it", "runs", "start", "p:1.1")
	u.earlier("2")
	u.refuses("b", "started on this 6 minutes ago (session a), and hasn't finished. It last wrote to this plan 6 minutes ago. Work may still go on. Stop, and ask the user", "runs", "start", "p:1.1")
	u.run("a", "runs", "start", "p:1.1") // its own, however long ago
	u.run("b", "runs", "start", "p:1.1", "--take-over")
	u.refuses("a", "another agent started on this", "runs", "start", "p:1.1")
	u.sameRuns("b started p:1.1 (unfinished)", "a started p:1.1")

	// Finished, with nothing to undo. Then it can start again.
	u.run("b", "tasks", "update", "p:1.1", `{"status":"completed"}`)
	u.sameRuns("b started p:1.1", "a started p:1.1")
	u.refuses("a", `p:1.1 is completed. To work on it, put it back first`, "runs", "start", "p:1.1")
	u.run("a", "tasks", "update", "p:1.1", `{"status":"in_progress"}`)
	u.refuses("b", leave, "runs", "start", "p:1.1")

	// The user is never held up, and an agent is told that it's them.
	u.run("human", "runs", "start", "p:1.1")
	u.refuses("a", "the user started on this", "runs", "start", "p:1.1")

	u.refuses("a", "p:1.2 can't start yet", "runs", "start", "p:1.2") // waits on 1.1
	u.refuses("a", "no task or question p:9.9", "runs", "start", "p:9.9")
	if got := u.runs("--unfinished"); !slices.Equal(got, []string{"human started p:1.1 (unfinished)"}) {
		t.Errorf("unfinished %q", got)
	}
	u.run("a", "tasks", "create", `{"phase_id":"p:1","title":"E","status":"in_progress"}`)
	u.refuses("b", "p:1.5: another agent", "runs", "start", "p:1.5")
	u.run("a", "tasks", "delete", "p:1.5")
	if got := u.runs()[0]; got != "a started" {
		t.Errorf("the log of a deleted task: %q", got)
	}
}

func TestStartQuestion(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("setup", "blockers", "create", `{"plan_id":"p","kind":"user_question","title":"Keep it?","body":"Why.\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A.","holds":["1.3"]}`)
	u.refuses("a", "p:B1 isn't something to start on", "runs", "start", "p:B1")
	u.run("human", "blockers", "update", "p:B1", `{"outcome":"Clarify: what is it?"}`)
	next := func(session string) (string, string) {
		t.Helper()
		code, out, errOut := u.try(session, "tasks", "next", "p")
		if code != ExitOK {
			t.Fatal(errOut)
		}
		n := nextOf(t, out)
		if n.Question != nil {
			return n.Question.Slug, errOut
		}
		return nextSlug(n), errOut
	}
	if got, why := next("a"); got != "B1" || !strings.Contains(why, "gad runs start p:B1") {
		t.Errorf("next is %s: %s", got, why)
	}
	u.run("a", "runs", "start", "p:B1")
	if got, _ := next("a"); got != "B1" {
		t.Errorf("a's next is %s", got)
	}
	if got, why := next("b"); got != "1.1" || !strings.Contains(why, "another agent started on it") {
		t.Errorf("b's next is %s: %s", got, why)
	}
	u.refuses("b", "Leave it", "runs", "start", "p:B1")
	u.earlier("6")
	u.refuses("b", "ask the user", "runs", "start", "p:B1")

	const asks = `{"outcome":null`
	u.refuses("a", "asking it again needs the updated_at that you read", "blockers", "update", "p:B1", asks+`}`)
	at := blockerOf(t, u.run("a", "blockers", "get", "p:B1")).UpdatedAt
	u.run("a", "blockers", "update", "p:B1", asks+`,"updated_at":"`+at+`"}`)
	u.refuses("b", "changed since", "blockers", "update", "p:B1", asks+`,"updated_at":"`+at+`"}`)
	u.sameRuns("a started p:B1")

	// Sent back once more: anyone can start on it.
	u.run("human", "blockers", "update", "p:B1", `{"outcome":"Clarify: and why?"}`)
	u.run("b", "runs", "start", "p:B1")
	u.run("human", "blockers", "update", "p:B1", `{"outcome":null}`) // the user needs no updated_at
}

// TestNextPassesOver: an agent that looks for any work gets what nobody has.
func TestNextPassesOver(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	next := func(session string) plan.NextTask {
		t.Helper()
		out := u.run(session, "tasks", "next", "p")
		sch, err := schema.Compile("next.v1.json")
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatal(err)
		}
		if err := sch.Validate(v); err != nil {
			t.Errorf("output: %v\n%s", err, out)
		}
		return nextOf(t, out)
	}
	for i, want := range []string{"1.1", "1.3", "1.4"} {
		session := string(rune('a' + i))
		if got := nextSlug(next(session)); got != want {
			t.Fatalf("%s's next is %s, want %s", session, got, want)
		}
		u.run(session, "runs", "start", "p:"+want)
	}
	if got := nextSlug(next("b")); got != "1.3" {
		t.Errorf("b's own is %s", got)
	}
	if got := nextSlug(next("human")); got != "1.1" {
		t.Errorf("the user's is %s", got)
	}
	n := next("d")
	if n.Task != nil || len(n.Skipped) != 4 || n.Skipped[0].Reason != "started" || n.Skipped[0].Run == nil || n.Skipped[0].Run.Session != "a" {
		t.Errorf("d gets %+v", n)
	}
	if _, _, errOut := u.try("d", "tasks", "next", "p"); !strings.Contains(errOut, "other agents have started on all that's left to do") {
		t.Errorf("stderr %q", errOut)
	}
}

// TestStartAtOnce: of sessions that start on the same task or question at once, one goes on.
func TestStartAtOnce(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("setup", "blockers", "create", `{"plan_id":"p","kind":"user_question","title":"Keep it?","body":"Why.\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A.","outcome":"Clarify: x"}`)
	for _, ref := range []string{"p:1.1", "p:1.3", "p:B1"} {
		var wg sync.WaitGroup
		var mu sync.Mutex
		won, left := 0, 0
		for _, s := range []string{"a", "b", "c", "d", "e", "f"} {
			wg.Go(func() {
				code, _, errOut := u.try(s, "runs", "start", ref)
				mu.Lock()
				defer mu.Unlock()
				if code == ExitOK {
					won++
				} else if strings.Contains(errOut, "Leave it") {
					left++
				} else {
					t.Error(errOut)
				}
			})
		}
		wg.Wait()
		if won != 1 || left != 5 {
			t.Errorf("%s: %d went on and %d left it", ref, won, left)
		}
	}
}

// TestPushStarts: a task that a file puts in progress is a start. One that another session has is only warned about.
func TestPushStarts(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	file := u.dir + "/p.md"
	u.run("a", "sync", "pull", "p", "--dir", u.dir)
	editFile(t, file, "| 1.1 | A | ⬜ TODO |", "| 1.1 | A | ⌛ In Progress |")
	u.run("a", "sync", "push", file)
	u.sameRuns("a started p:1.1 (unfinished)")

	editFile(t, file, "| 1.3 | C | ⬜ TODO |", "| 1.3 | C | ⌛ In Progress |")
	u.run("b", "runs", "start", "p:1.3")
	code, _, errOut := u.try("a", "sync", "push", file)
	if code != ExitOK || !strings.Contains(errOut, "warning: p:1.3: another agent started on this") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	u.sameRuns("b started p:1.3 (unfinished)", "a started p:1.1 (unfinished)")
	u.run("a", "sync", "push", file) // nothing new
	u.sameRuns("b started p:1.3 (unfinished)", "a started p:1.1 (unfinished)")
}

// TestNextOther: a question sent back with "Other:" goes to the next
// agent with its own steps, all or nothing, and the note lets the agent drop it and the questions it names.
func TestNextOther(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	for _, title := range []string{"Keep it?", "Which one?"} {
		u.run("setup", "blockers", "create", `{"plan_id":"p","kind":"user_question","title":"`+title+`","body":"Why.\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A.","holds":["1.3"]}`)
	}
	u.run("human", "blockers", "update", "p:B2", `{"outcome":"A"}`) // the user's answer: only their words let it go
	u.run("human", "blockers", "update", "p:B1", `{"outcome":"Other: neither matters now; B2 goes too"}`)
	code, out, why := u.try("a", "tasks", "next", "p")
	if code != ExitOK {
		t.Fatal(why)
	}
	if n := nextOf(t, out); n.Question == nil || n.Question.Slug != "B1" {
		t.Fatalf("next: %s", out)
	}
	for _, want := range []string{"didn't decide this question", "gad runs start p:B1", "all or nothing", "change nothing, reply", `"outcome": null, "updated_at"`, "Dropped: done as your note asks"} {
		if !strings.Contains(why, want) {
			t.Errorf("the steps don't say %q:\n%s", want, why)
		}
	}
	at := nextOf(t, out).Question.UpdatedAt
	if !strings.Contains(why, `"Dropped: done as your note asks", "updated_at": "`+at+`"`) {
		t.Errorf("the close isn't bound to the note it was given:\n%s", why)
	}
	u.run("a", "runs", "start", "p:B1")
	u.run("a", "blockers", "update", "p:B2", `{"outcome":"Dropped: the user's note on B1 says it goes"}`)
	u.run("a", "blockers", "update", "p:B1", `{"outcome":"Dropped: done as your note asks","updated_at":"`+at+`"}`)
	for _, ref := range []string{"p:B1", "p:B2"} {
		if b := blockerOf(t, u.run("a", "blockers", "get", ref)); b.ResolvedAt == nil {
			t.Errorf("%s is still open: %+v", ref, b)
		}
	}
}
