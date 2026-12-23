package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
	"gad/schema"
)

// undoDB is a scratch database with a plan p: phase 1, tasks 1.1 to 1.4, and 1.2 waiting on 1.1.
type undoDB struct {
	t       *testing.T
	db, dir string
	repo    gitrepo.Repo
}

func newUndoDB(t *testing.T) undoDB {
	t.Helper()
	u := undoDB{t: t, db: t.TempDir() + "/u.db", dir: t.TempDir()}
	u.run("setup", "plans", "create", `{"title":"P","slug":"p"}`)
	u.run("setup", "phases", "create", `{"plan_id":"p","title":"One","slug":"1"}`)
	for _, s := range []string{"A", "B", "C", "D"} {
		u.run("setup", "tasks", "create", `{"phase_id":"p:1","title":"`+s+`","design":"design `+s+`"}`)
	}
	u.run("setup", "blockers", "create", `{"task_id":"p:1.2","kind":"task","blocking_task_id":"p:1.1"}`)
	return u
}

func (u undoDB) try(session string, args ...string) (int, string, string) {
	u.t.Helper()
	env, out, errOut := provEnv(map[string]string{"GAD_SESSION": session, "HOME": u.t.TempDir()}, u.dir)
	env.Repo = func(string) gitrepo.Repo { return u.repo }
	code := Run(env, append(args, "--db", u.db))
	return code, out.String(), errOut.String()
}

// tryIn is try with stdin.
func (u undoDB) tryIn(session, stdin string, args ...string) (int, string, string) {
	u.t.Helper()
	env, out, errOut := provEnv(map[string]string{"GAD_SESSION": session, "HOME": u.t.TempDir()}, u.dir)
	env.Repo = func(string) gitrepo.Repo { return u.repo }
	env.Stdin = strings.NewReader(stdin)
	code := Run(env, append(args, "--db", u.db))
	return code, out.String(), errOut.String()
}

func (u undoDB) run(session string, args ...string) string {
	u.t.Helper()
	code, out, errOut := u.try(session, args...)
	if code != ExitOK {
		u.t.Fatalf("%s: gad %s: exit %d: %s", session, strings.Join(args, " "), code, errOut)
	}
	return out
}

// do runs a command and returns the change it made.
func (u undoDB) do(session string, args ...string) string {
	u.t.Helper()
	u.run(session, args...)
	return u.last(session)
}

func (u undoDB) last(session string) string {
	u.t.Helper()
	var l ChangeList
	if err := json.Unmarshal([]byte(u.run(session, "changes", "list", "--session", session)), &l); err != nil {
		u.t.Fatal(err)
	}
	return l.Changes[len(l.Changes)-1].ID
}

func (u undoDB) undo(args ...string) store.UndoResult {
	u.t.Helper()
	out := u.run("undoer", append([]string{"changes", "undo"}, args...)...)
	sch, err := schema.Compile("undo.v1.json")
	if err != nil {
		u.t.Fatal(err)
	}
	var v any
	var r store.UndoResult
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		u.t.Fatal(err)
	}
	if err := sch.Validate(v); err != nil {
		u.t.Errorf("output: %v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		u.t.Fatal(err)
	}
	return r
}

// refused runs an undo that must fail and save nothing, and checks what it says.
func (u undoDB) refused(want []string, args ...string) {
	u.t.Helper()
	before := u.state()
	code, out, errOut := u.try("undoer", append([]string{"changes", "undo"}, args...)...)
	if code != ExitError || out != "" {
		u.t.Errorf("exit %d, stdout %q, want 1 and nothing", code, out)
	}
	for _, w := range want {
		if !strings.Contains(errOut, w) {
			u.t.Errorf("stderr doesn't have %q:\n%s", w, errOut)
		}
	}
	u.same("after a refused undo", before)
}

// state is every plan and comment, without the timestamps of the last edit and the blockers' names.
func (u undoDB) state() string {
	u.t.Helper()
	var b bytes.Buffer
	var l struct{ Plans []struct{ ID string } }
	if err := json.Unmarshal([]byte(u.run("reader", "plans", "list", "--all-repos")), &l); err != nil {
		u.t.Fatal(err)
	}
	for _, p := range l.Plans {
		var doc plan.Document
		if err := json.Unmarshal([]byte(u.run("reader", "plans", "get", "--json", p.ID)), &doc); err != nil {
			u.t.Fatal(err)
		}
		for i := range doc.Blockers { // gad makes it at every save, so it can be behind
			doc.Blockers[i].Slug = ""
		}
		if err := plan.Encode(&b, doc); err != nil {
			u.t.Fatal(err)
		}
		var cs struct{ Comments []map[string]any }
		if err := json.Unmarshal([]byte(u.run("reader", "comments", "list", p.ID)), &cs); err != nil {
			u.t.Fatal(err)
		}
		for _, c := range cs.Comments {
			delete(c, "updated_at")
			s, _ := json.Marshal(c)
			b.Write(append(s, '\n'))
		}
	}
	return b.String()
}

func (u undoDB) same(what, want string) {
	u.t.Helper()
	if got := u.state(); got != want {
		g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range min(len(g), len(w)) {
			if g[i] != w[i] {
				u.t.Errorf("%s, line %d differs:\n got %s\nwant %s", what, i, g[i], w[i])
				return
			}
		}
		u.t.Errorf("%s: %d lines, want %d", what, len(g), len(w))
	}
}

func (u undoDB) task(ref string) plan.StoredTask {
	u.t.Helper()
	var v struct{ Task plan.StoredTask }
	if err := json.Unmarshal([]byte(u.run("reader", "tasks", "get", ref)), &v); err != nil {
		u.t.Fatal(err)
	}
	return v.Task
}

// backAndForth undoes a change, checks the state, undoes the undo and checks that one too.
func (u undoDB) backAndForth(before string, args ...string) store.UndoResult {
	u.t.Helper()
	after := u.state()
	r := u.undo(args...)
	u.same("undone", before)
	u.undo(r.ChangeID)
	u.same("the undo undone", after)
	return r
}

func TestUndoField(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	before := u.state()
	c := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad","priority":"high"}`)
	r := u.backAndForth(before, c)
	if len(r.Rows) != 1 || r.Rows[0].Ref != "p:1.3" || !slices.Equal(r.Rows[0].Fields, []string{"design", "priority"}) {
		t.Errorf("rows %+v", r.Rows)
	}

	// Later work on another task, and in another field of the same one, stays.
	u.run("good", "tasks", "update", "p:1.4", `{"status":"completed"}`)
	u.run("good", "tasks", "update", "p:1.3", `{"status":"in_progress"}`)
	r = u.undo(c)
	if got := u.task("p:1.3"); *got.Design != "design C" || got.Status != plan.StatusInProgress || got.Priority != plan.PriorityMedium {
		t.Errorf("1.3 is %+v", got)
	}
	if got := u.task("p:1.4"); got.Status != plan.StatusCompleted {
		t.Errorf("1.4 is %s", got.Status)
	}
	var started []string
	for _, s := range r.Started {
		started = append(started, s.Ref+" "+s.Status)
	}
	if !slices.Equal(started, []string{"p:1.3 in_progress", "p:1.4 completed"}) {
		t.Errorf("started since: %v", started)
	}
	u.refused([]string{"is undone already, by change " + r.ChangeID}, c)
}

func TestUndoLaterEdit(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (undoDB, string) {
		u := newUndoDB(t)
		c := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad","title":"Cx"}`)
		u.run("good", "tasks", "update", "p:1.3", `{"design":"bad, then fixed"}`)
		return u, c
	}
	t.Run("stops", func(t *testing.T) {
		u, c := setup(t)
		u.refused([]string{"in 1 place", "p:1.3 design: edited since", "design C", "bad, then fixed", "--resolve=later"}, c)
		u.refused([]string{"p:1.3 design: edited since"}, c, "--dry-run")
	})
	t.Run("later", func(t *testing.T) {
		u, c := setup(t)
		r := u.undo(c, "--resolve=later")
		if got := u.task("p:1.3"); *got.Design != "bad, then fixed" || got.Title != "C" || len(r.Kept) != 1 {
			t.Errorf("%+v, kept %+v", got, r.Kept)
		}
	})
	t.Run("old", func(t *testing.T) {
		u, c := setup(t)
		u.undo(c, "--resolve=old")
		if got := u.task("p:1.3"); *got.Design != "design C" || got.Title != "C" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		u := newUndoDB(t)
		c := u.do("bad", "tasks", "update", "p:1.3", `{"title":"Cx"}`)
		u.run("good", "tasks", "update", "p:1.3", `{"title":"C"}`)
		u.refused([]string{"nothing to undo"}, c)
	})
}

func TestUndoDelete(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("x", "notes", "create", `{"plan_id":"p","kind":"log","task_id":"p:1.1","body":"- did it"}`)
	u.run("x", "blockers", "create", `{"holds":["p:1.1"],"kind":"user_action","title":"say yes","body":"1. Say yes."}`)
	u.run("x", "comments", "create", `{"blocker_id":"p:B1","body":"first"}`)
	first := u.last("x")
	var l ChangeList
	if err := json.Unmarshal([]byte(u.run("x", "changes", "list", "--session", "x")), &l); err != nil {
		t.Fatal(err)
	}
	for _, i := range l.ChangeItems {
		if i.ChangeID == first && i.Entity == "comments" {
			u.run("x", "comments", "create", `{"parent_id":"`+i.RowID+`","body":"a reply"}`)
		}
	}
	u.run("x", "artifacts", "create", `{"plan_id":"p","title":"Page","target":"https://example.com","task_ids":["p:1.1"]}`)
	before := u.state()
	c := u.do("bad", "tasks", "delete", "p:1.1")
	u.backAndForth(before, c)

	// Another task has its number by now.
	u.run("good", "tasks", "create", `{"phase_id":"p:1","slug":"1.1","title":"New"}`)
	r := u.undo(c)
	if got := u.task("p:1.5"); got.Title != "A" {
		t.Errorf("1.5 is %q", got.Title)
	}
	if got := u.task("p:1.1"); got.Title != "New" {
		t.Errorf("1.1 is %q", got.Title)
	}
	if !slices.ContainsFunc(r.Rows, func(r store.UndoRow) bool { return r.Ref == "p:1.5" && r.Was == "1.1" && r.Op == "create" }) {
		t.Errorf("rows %+v", r.Rows)
	}
}

func TestUndoAdded(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		later []string
		want  string
	}{
		"that another task waits on": {[]string{"blockers", "create", `{"task_id":"p:1.4","kind":"task","blocking_task_id":"p:1.5"}`}, "p:1.5: needed since by blocker p:task_1.5"},
		"held by a question":         {[]string{"blockers", "create", `{"holds":["p:1.5"],"kind":"user_question","title":"Why?","body":"What made it so?"}`}, "p:1.5: needed since by the wait of p:1.5 on blocker p:B1"},
		"with a log entry":           {[]string{"notes", "create", `{"plan_id":"p","kind":"log","task_id":"p:1.5","body":"- did it"}`}, "p:1.5: needed since by Work Log entry p:log_task_1.5"},
		"that was finished":          {[]string{"tasks", "update", "p:1.5", `{"status":"completed"}`}, "p:1.5 status: edited since it was added"},
		"that another plan waits on": {[]string{"blockers", "create", `{"task_id":"q:1.1","kind":"task","blocking_task_id":"p:1.5"}`}, "p:1.5: needed since by blocker q:task_p:1.5"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUndoDB(t)
			u.run("setup", "plans", "create", `{"title":"Q","slug":"q"}`)
			u.run("setup", "phases", "create", `{"plan_id":"q","title":"One","slug":"1"}`)
			u.run("setup", "tasks", "create", `{"phase_id":"q:1","title":"Other"}`)
			before := u.state()
			add := u.do("bad", "tasks", "create", `{"phase_id":"p:1","title":"E","design":"e"}`)
			u.backAndForth(before, add)
			redesign := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad"}`)
			u.run("good", c.later...)
			u.refused([]string{c.want}, add)
			// With the later work kept, the task stays and everything else goes back.
			u.undo(add, redesign, "--resolve=later")
			if got := u.task("p:1.5"); got.Title != "E" || *got.Design != "e" {
				t.Errorf("1.5 is %+v", got)
			}
			if got := u.task("p:1.3"); *got.Design != "design C" {
				t.Errorf("1.3 is %q", *got.Design)
			}
		})
	}
}

func TestUndoSession(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("bad", "tasks", "update", "p:1.3", `{"design":"bad 1"}`)
	u.run("good", "tasks", "update", "p:1.4", `{"status":"completed"}`)
	u.run("bad", "tasks", "update", "p:1.3", `{"design":"bad 2"}`)
	u.run("bad", "tasks", "create", `{"phase_id":"p:1","title":"E"}`)
	u.run("good", "tasks", "update", "p:1.1", `{"priority":"high"}`)
	u.run("bad", "tasks", "update", "p:1.5", `{"design":"e"}`)
	u.run("bad", "blockers", "create", `{"task_id":"p:1.3","kind":"task","blocking_task_id":"p:1.5"}`)
	u.run("bad", "plans", "create", `{"title":"R","slug":"r"}`)
	after := u.state()

	if r := u.undo("p", "--of-session", "bad", "--dry-run"); len(r.Undone) != 5 {
		t.Errorf("a dry run would undo %d changes, want the 5 in p", len(r.Undone))
	}
	u.same("after a dry run", after)
	r := u.undo("--of-session", "bad")
	want := newUndoDB(t) // the same plan, with only the other session's work
	want.run("good", "tasks", "update", "p:1.4", `{"status":"completed"}`)
	want.run("good", "tasks", "update", "p:1.1", `{"priority":"high"}`)
	brief := func(u undoDB) string {
		var v struct{ Tasks []plan.StoredTask }
		if err := json.Unmarshal([]byte(u.run("reader", "tasks", "list", "p", "--fields")), &v); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, k := range v.Tasks {
			fmt.Fprintln(&b, k.Slug, k.Title, k.Status, k.Priority, *k.Design)
		}
		return b.String()
	}
	if got, w := brief(u), brief(want); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
	if code, _, _ := u.try("reader", "plans", "get", "--json", "r"); code == ExitOK {
		t.Error("the plan that the session created is still there")
	}
	u.refused([]string{"everything that session bad changed there is undone already"}, "--of-session", "bad")
	u.refused([]string{"session nobody has no changes there"}, "--of-session", "nobody")

	u.undo(r.ChangeID)
	u.same("the undo undone", after)
	u.undo("--of-session", "bad") // in effect again, so it can be undone again
}

// TestUndoOwnUndo undoes a session that had undone a change of its own.
func TestUndoOwnUndo(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	before := u.state()
	c := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad"}`)
	u.run("bad", "changes", "undo", c)
	u.run("bad", "tasks", "update", "p:1.4", `{"design":"bad too"}`)
	u.undo("--of-session", "bad")
	u.same("undone", before)
}

func TestUndoStatus(t *testing.T) {
	t.Parallel()
	// Finishing 1.1 unblocked 1.2, so undoing it blocks 1.2 again.
	u := newUndoDB(t)
	before := u.state()
	c := u.do("bad", "tasks", "update", "p:1.1", `{"status":"completed"}`)
	u.backAndForth(before, c)
	// Unless somebody started on it.
	u.run("good", "tasks", "update", "p:1.2", `{"status":"in_progress"}`)
	u.undo(c)
	if a, b := u.task("p:1.1").Status, u.task("p:1.2").Status; a != plan.StatusTodo || b != plan.StatusInProgress {
		t.Errorf("1.1 is %s and 1.2 is %s", a, b)
	}

	// A blocker that comes back blocks its task, also when the task was set to todo by hand in between.
	u = newUndoDB(t)
	c = u.do("bad", "blockers", "delete", "p:task_1.2_1.1")
	u.run("good", "tasks", "update", "p:1.2", `{"status":"in_progress"}`)
	u.run("good", "tasks", "update", "p:1.2", `{"status":"todo"}`)
	u.undo(c)
	if s := u.task("p:1.2").Status; s != plan.StatusBlocked {
		t.Errorf("1.2 is %s", s)
	}
}

func TestUndoPlan(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("x", "blockers", "create", `{"holds":["p:1.1"],"kind":"user_action","title":"say yes","body":"1. Say yes."}`)
	u.run("x", "comments", "create", `{"blocker_id":"p:B1","body":"first"}`)
	u.run("setup", "plans", "create", `{"title":"Q","slug":"q"}`)
	u.run("setup", "phases", "create", `{"plan_id":"q","title":"One","slug":"1"}`)
	u.run("setup", "tasks", "create", `{"phase_id":"q:1","title":"Other"}`)
	u.run("setup", "blockers", "create", `{"task_id":"q:1.1","kind":"task","blocking_task_id":"p:1.4"}`)
	before := u.state()

	archive := u.do("bad", "plans", "update", "p", `{"status":"archived"}`)
	u.backAndForth(before, archive)
	u.undo(archive)

	u.backAndForth(before, u.do("human", "plans", "delete", "p"))
	gone := u.last("undoer") // the undo of the undo, which deleted it again
	u.undo(gone)
	u.same("back", before)

	// Another plan has its name by now.
	del := u.do("human", "plans", "delete", "p")
	u.run("good", "plans", "create", `{"title":"P again","slug":"p"}`)
	u.refused([]string{"plan p slug: another plan has this name now"}, del)
	u.refused([]string{"can't settle all of it"}, del, "--resolve=later")

	made := u.do("bad", "plans", "create", `{"title":"S","slug":"s"}`)
	u.run("good", "phases", "create", `{"plan_id":"s","title":"One","slug":"1"}`)
	u.refused([]string{"plan s: needed since by phase s:1"}, made)
}

func TestUndoMove(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("setup", "plans", "create", `{"title":"Q","slug":"q"}`)
	u.run("setup", "phases", "create", `{"plan_id":"q","title":"One","slug":"1"}`)
	before := u.state()
	u.backAndForth(before, u.do("bad", "tasks", "move", "p:1.1", `{"phase_id":"q:1"}`))
}

// TestUndoPhase undoes a new phase with a task moved into it. The task goes back, and isn't deleted with the phase.
func TestUndoPhase(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("x", "blockers", "create", `{"holds":["p:1.4"],"kind":"user_action","title":"say yes","body":"1. Say yes."}`)
	u.run("x", "comments", "create", `{"blocker_id":"p:B1","body":"first"}`)
	before := u.state()
	u.run("bad", "phases", "create", `{"plan_id":"p","title":"Two","slug":"2"}`)
	u.run("bad", "tasks", "update", "p:1.4", `{"phase_id":"p:2","slug":"2.1"}`)
	u.run("bad", "tasks", "create", `{"phase_id":"p:1","slug":"1.4","title":"In its place"}`)
	u.backAndForth(before, "--of-session", "bad")
}

func TestUndoUsage(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	for _, args := range [][]string{{}, {"p"}, {"not an id"}, {"p", "q", "--of-session", "x"}, {plan.NewID(), "--resolve=file"}} {
		if code, _, _ := u.try("undoer", append([]string{"changes", "undo"}, args...)...); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	u.refused([]string{"change not found"}, plan.NewID())
}

// TestUndoCommit checks that tasks finished since are listed with their commit.
func TestUndoCommit(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.repo = gitrepo.Repo{Name: "github.com/acme/shop", Worktree: "/shop", Branch: "main", Commit: "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"}
	c := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad"}`)
	u.run("good", "tasks", "update", "p:1.4", `{"status":"completed"}`)
	if _, _, errOut := u.try("undoer", "changes", "undo", c); !strings.Contains(errOut, "undid 1 change, in 1 row, as request 1\n") ||
		!strings.Contains(errOut, "p:1.4 D (completed, at commit a1b2c3d)") {
		t.Errorf("stderr: %s", errOut)
	}
}

// TestUndoRequest: each undo is saved as a request of kind undo, done already, whose steps say what went back, and an
// undo of it is an undo of that request.
func TestUndoRequest(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	c := u.do("bad", "tasks", "update", "p:1.3", `{"design":"bad"}`)
	res := outputOf[store.UndoResult](t, "undo.v1.json", u.run("undoer", "changes", "undo", c))
	r := outputOf[struct{ Request store.Request }](t, "request.v1.json", u.run("reader", "requests", "get", res.Request)).Request
	if r.Kind != store.RequestUndo || r.Status != store.StatusDone || r.FinishedAt == nil || r.UndoOfID != nil ||
		len(r.Plans) != 1 || r.Plans[0].PlanSlug != "p" {
		t.Errorf("request %+v", r)
	}
	again := outputOf[store.UndoResult](t, "undo.v1.json", u.run("undoer", "changes", "undo", res.ChangeID))
	r2 := outputOf[struct{ Request store.Request }](t, "request.v1.json", u.run("reader", "requests", "get", again.Request)).Request
	if again.Request != "2" || r2.UndoOfID == nil || *r2.UndoOfID != r.ID {
		t.Errorf("undo of the undo: %+v", r2)
	}
	st, err := store.Open(t.Context(), u.db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // a test
	var steps []plan.Comment
	if err := st.View(t.Context(), func(tx *store.Tx) (err error) { steps, err = tx.RequestComments(t.Context(), r.ID); return err }); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Kind != "step" || steps[0].Body != "p:1.3: design went back" {
		t.Errorf("steps %+v", steps)
	}
	var on string
	if err := st.DB().QueryRow(`SELECT request_id FROM changes WHERE id = ?`, res.ChangeID).Scan(&on); err != nil || on != r.ID {
		t.Errorf("the undo's change names request %q, %v", on, err)
	}
	if code, _, errOut := u.try("user", "requests", "cancel", "1"); code != ExitError || !strings.Contains(errOut, "done already") {
		t.Errorf("cancel a done undo: %d %s", code, errOut)
	}
}

// TestUndoRequestChanges: --request undoes all that gad changed for a request.
func TestUndoRequestChanges(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("user", "requests", "create", `{"kind": "close", "plans": ["p"]}`)
	st, err := store.Open(t.Context(), u.db)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(t.Context(), func(tx *store.Tx) error {
		r, err := tx.StartCheck(t.Context(), "1")
		if err != nil {
			return err
		}
		v, err := tx.PlanVersion(t.Context(), r.Plans[0].PlanID)
		if err != nil {
			return err
		}
		proposal := `{"changes": [{"op": "task_status", "task": "p:1.1", "status": "completed"}, {"op": "plan_status", "plan": "p", "status": "completed"}]}`
		if _, err := tx.SaveCheck(t.Context(), "1", r.UpdatedAt, store.Check{Proposal: []byte(proposal), Versions: map[string]string{r.Plans[0].PlanID: v}}); err != nil {
			return err
		}
		_, err = tx.CarryOut(t.Context(), "1")
		return err
	})
	st.Close() //nolint:errcheck,gosec // a test
	if err != nil {
		t.Fatal(err)
	}
	if got := u.run("reader", "plans", "get", "--json", "p"); !strings.Contains(got, `"status": "completed"`) {
		t.Fatalf("not carried out:\n%s", got)
	}
	if code, _, errOut := u.try("user", "changes", "undo", "--request", "1", "p"); code != ExitUsage || !strings.Contains(errOut, "--request takes no") {
		t.Errorf("with a plan: %d %s", code, errOut)
	}
	res := outputOf[store.UndoResult](t, "undo.v1.json", u.run("user", "changes", "undo", "--request", "1"))
	if len(res.Undone) != 1 || res.Request != "2" {
		t.Errorf("undo: %+v", res)
	}
	if got := u.run("reader", "plans", "get", "--json", "p"); !strings.Contains(got, `"status": "active"`) {
		t.Errorf("after the undo:\n%s", got)
	}
	if code, _, errOut := u.try("user", "changes", "undo", "--request", "1"); code != ExitError || !strings.Contains(errOut, "undone already") {
		t.Errorf("again: %d %s", code, errOut)
	}
}
