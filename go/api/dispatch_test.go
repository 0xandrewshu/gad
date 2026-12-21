package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// A sent question goes to a polling machine that has the repo. With none, the server runs it, or it comes back.
func TestDispatch(t *testing.T) {
	const machine = "01a24ead-0000-7000-8000-00000000000a"
	for _, c := range []struct {
		name    string
		polled  time.Duration // how long ago; 0 for never
		repo    string        // the repo the machine has
		server  bool          // the server can run agents
		runs    int           // the server's
		job     string        // machine, error or none
		blocker string
	}{
		{"no daemon anywhere", 0, "github.com/acme/shop", true, 1, "none", "review"},
		{"a machine has the repo", time.Second, "github.com/acme/shop", true, 0, "machine", "review"},
		{"the machine has another repo", time.Second, "github.com/acme/other", true, 1, "none", "review"},
		{"the machine is silent, and the server runs none", 2 * time.Minute, "github.com/acme/shop", false, 0, "error", "open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			f := newAgentFixture(t)
			f.runner.none = !c.server
			st := f.st
			st.SetChange(store.Change{
				Actor: "agent", Command: "tasks update", Session: "s",
				Machine: &store.Machine{ID: machine, Host: "laptop"},
				Place: func() store.Place {
					return store.Place{Host: "laptop", Repo: c.repo, Directory: "~/shop", Branch: "main"}
				},
			})
			if err := st.Update(ctx, func(tx *store.Tx) error {
				doc, err := tx.Load(ctx, "demo")
				if err != nil {
					return err
				}
				if err := tx.SetPlanOrigin(ctx, doc.Plan.ID, "github.com/acme/shop", "main", ""); err != nil {
					return err
				}
				doc.Plan.Title += "."
				_, err = tx.SaveByID(ctx, doc)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
			if c.polled != 0 {
				at := time.Now().Add(-c.polled).UTC().Format("2006-01-02T15:04:05.000000Z07:00")
				if _, err := st.DB().Exec(`UPDATE machines SET polled_at = ? WHERE id = ?`, at, machine); err != nil {
					t.Fatal(err)
				}
			}
			f.clarify("1.6")
			// The page offers the send wherever something can run it: this server, or a machine.
			var shown PageAgent
			if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo/agent", "localhost").Body.Bytes(), &shown); err != nil {
				t.Fatal(err)
			}
			if want := c.server || c.job == "machine"; (shown.Off == "") != want {
				t.Errorf("agents off %q", shown.Off)
			}
			if w := f.send("1.6"); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			job, status := "none", ""
			var id, problem *string
			switch err := st.DB().QueryRow(`SELECT machine_id, error FROM agent_jobs`).Scan(&id, &problem); {
			case err != nil:
			case id != nil && *id == machine && problem == nil:
				job = "machine"
			case problem != nil:
				job = "error"
			}
			if err := st.DB().QueryRow(`SELECT status FROM blockers WHERE outcome LIKE 'Clarify:%'`).Scan(&status); err != nil {
				t.Fatal(err)
			}
			// The page then says where it went, or why it didn't.
			var after PageAgent
			if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo/agent", "localhost").Body.Bytes(), &after); err != nil {
				t.Fatal(err)
			}
			said := ""
			for _, r := range after.Runs {
				said += fmt.Sprintf("%s %s %s %s; ", r.State, r.Machine, r.Problem, r.Detail)
			}
			if want := map[string]string{"machine": "waiting laptop", "error": "failed  machine No machine could take it"}[c.job]; !strings.Contains(said, want) {
				t.Errorf("runs %q, want %q", said, want)
			}
			if job != c.job || status != c.blocker {
				t.Errorf("job %s, blocker %s; want %s, %s", job, status, c.job, c.blocker)
			}
			if c.runs == 1 {
				deadline := time.Now().Add(5 * time.Second)
				for {
					f.runner.mu.Lock()
					n := len(f.runner.runs)
					f.runner.mu.Unlock()
					if n == 1 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("the server started no run")
					}
					time.Sleep(10 * time.Millisecond)
				}
			} else if n := len(f.runner.runs); n != 0 {
				t.Errorf("the server started %d runs", n)
			}
		})
	}
}

// A daemon polls for its job, runs it and replies. A job whose daemon goes silent comes back.
func TestPollAndReply(t *testing.T) {
	ctx := context.Background()
	f := newJobFixture(t)
	st, c, call, poll, sendAs := f.st, f.c, f.call, f.poll, f.sendAs
	send := func(n string) { t.Helper(); sendAs(n, func() { f.clarify(n) }) }
	state := func() (open, failed int) {
		t.Helper()
		if err := st.DB().QueryRow(`SELECT count(*) FILTER (WHERE ended_at IS NULL), count(*) FILTER (WHERE error IS NOT NULL) FROM agent_jobs`).Scan(&open, &failed); err != nil {
			t.Fatal(err)
		}
		return open, failed
	}

	send("1.6")
	work := poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 || work[0].Kind != "clarify" || work[0].Repo != "github.com/acme/shop" || !strings.Contains(work[0].Prompt, "<plan>") {
		t.Fatalf("work: %+v", work)
	}
	if again := poll(`{"running": ["` + work[0].ID + `"], "free": 1}`); len(again.Work) != 0 || len(again.Stop) != 0 {
		t.Errorf("handed out twice, or stopped: %+v", again)
	}
	reply := `{"output": {"design": "", "reply": "It keeps the data."}, "session": "claude-1"}`
	if got := call(JobPath+work[0].ID, reply); !strings.Contains(got, `"used":true`) {
		t.Errorf("reply: %s", got)
	}
	if got := call(JobPath+work[0].ID, reply); !strings.Contains(got, `"used":false`) {
		t.Errorf("a reply sent again: %s", got)
	}
	var said int
	if err := st.DB().QueryRow(`SELECT count(*) FROM comments WHERE body = 'It keeps the data.' AND actor = 'agent' AND machine_id IS NOT NULL`).Scan(&said); err != nil || said != 1 {
		t.Errorf("%d comments from the machine, %v", said, err)
	}

	// What the reply's change names moved while the machine worked: its history says so, and nothing is made.
	sendAs("1.8", func() { f.answer("1.8", "clarify", askRename) })
	work = poll(`{"running": [], "free": 2}`).Work
	f.meanwhile(retitle("1.3", "Build it well"))
	renamed := `{"output": ` + string(mustJSON(t, renameReply("I renamed 1.3.", "Build all of it"))) + `, "session": "claude-2"}`
	if got := call(JobPath+work[0].ID, renamed); !strings.Contains(got, `"used":true`) {
		t.Errorf("reply: %s", got)
	}
	if all, short := f.comments(); !strings.Contains(short, "comment: **Nothing was changed.** Task 1.3 (Build it) changed") || all[len(all)-1].Kind != plan.CommentProposed || f.title("1.3") != "Build it well" {
		t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
	}
	// What it doesn't name didn't stop it.
	sendAs("1.9", func() { f.answer("1.9", "clarify", askRename) })
	work = poll(`{"running": [], "free": 2}`).Work
	f.meanwhile(retitle("1.5", "Ship all of it"))
	if got := call(JobPath+work[0].ID, renamed); !strings.Contains(got, `"used":true`) || f.title("1.3") != "Build all of it well" {
		t.Errorf("1.3 is %q: %s", f.title("1.3"), got)
	}

	send("1.7")
	work = poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 {
		t.Fatalf("work: %+v", work)
	}
	if got := call(JobPath+work[0].ID, `{"problem": "not_logged_in"}`); !strings.Contains(got, `"used":false`) {
		t.Errorf("a failure: %s", got)
	}
	if open, failed := state(); open != 0 || failed != 1 {
		t.Errorf("after a failure: %d live, %d failed", open, failed)
	}

	send("1.8")
	poll(`{"running": [], "free": 2}`)
	if err := c.expireJobs(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if open, _ := state(); open != 1 {
		t.Errorf("expired too soon: %d live", open)
	}
	f.now = time.Now().Add(2 * time.Minute)
	if err := c.expireJobs(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	var why string
	if err := st.DB().QueryRow(`SELECT error FROM agent_jobs ORDER BY id DESC LIMIT 1`).Scan(&why); err != nil || !strings.Contains(why, "stopped answering") {
		t.Errorf("after 2 minutes of silence: %q %v", why, err)
	}

	// One review of a plan at a time: the second is handed out once the first is
	// saved, with the question it filed in its prompt.
	f.now = time.Time{}
	for _, n := range []string{"1.1", "1.9"} {
		sendAs(n, func() { f.answer(n, "B", "") })
	}
	work = poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 || work[0].Kind != "review" {
		t.Fatalf("two reviews of one plan handed out at once: %+v", work)
	}
	first := work[0]
	if again := poll(`{"running": ["` + first.ID + `"], "free": 1}`); len(again.Work) != 0 {
		t.Errorf("the second review while the first runs: %+v", again.Work)
	}
	// Waiting past its claim deadline isn't missing it: the deadline counts from when the first one ends.
	f.now = time.Now().Add(ClaimDeadline + time.Second)
	if err := c.expireJobs(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	f.now = time.Time{}
	raisedOne := `{"output": {"verdict": "concern", "settled": false, "reply": "See a.go.", "questions": [{"title": "Which copy?", "design": ` + strconv.Quote(raised) + `, "tasks": []}]}, "session": "claude-2"}`
	if got := call(JobPath+first.ID, raisedOne); !strings.Contains(got, `"used":true`) {
		t.Fatalf("reply: %s", got)
	}
	work = poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 || work[0].Kind != "review" || work[0].ID == first.ID || !strings.Contains(work[0].Prompt, "Which copy? (open)") {
		t.Fatalf("the second review: %+v", work)
	}
	call(JobPath+work[0].ID, `{"output": {"verdict": "fine", "settled": true, "reply": "Fine."}, "session": "claude-3"}`)

	// Something else instead: a job of its own kind, whose changes the
	// server makes when the daemon replies.
	sendAs("1.2", func() { f.answer("1.2", mdplan.OptionOther, "Add a to-do to compare the versions instead") })
	work = poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 || work[0].Kind != mdplan.SubmitOther || work[0].Schema != otherSchema || !strings.Contains(work[0].Prompt, "compare the versions") {
		t.Fatalf("the Other job: %+v", work)
	}
	other := `{"output": {"reply": "Added.", "result": "done", "changes": [{"op": "todo", "plan": "demo", "title": "Compare the versions", ` +
		`"asked": "add a to-do to compare the versions instead", "why": "your note"}]}, "session": "claude-4"}`
	if got := call(JobPath+work[0].ID, other); !strings.Contains(got, `"used":true`) {
		t.Fatalf("reply: %s", got)
	}
	var made int
	if err := st.DB().QueryRow(`SELECT count(*) FROM tasks WHERE title = 'Compare the versions'`).Scan(&made); err != nil || made != 1 {
		t.Errorf("%d to-dos made, %v", made, err)
	}
	if b := stored(demoDoc(t, st), "1.2"); b.ResolvedAt == nil {
		t.Errorf("1.2 wasn't let go: %+v", b)
	}
}

// The background daemon has no checkout of its own. It runs what no machine is assigned in a checkout it finds on its
// own computer, with or without client daemons, unless its agents are turned off or it finds none.
func TestServerWithoutACheckout(t *testing.T) {
	ctx := context.Background()
	f := newAgentFixture(t)
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		return tx.SetPlanOrigin(ctx, doc.Plan.ID, "github.com/acme/shop", "main", "")
	}); err != nil {
		t.Fatal(err)
	}
	off := func() string {
		var shown PageAgent
		if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo/agent", "localhost").Body.Bytes(), &shown); err != nil {
			t.Fatal(err)
		}
		return shown.Off
	}
	f.agents.Dir, f.agents.Anywhere = "", true
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string { return "/work/shop" }
	if got := off(); got != "" {
		t.Errorf("before any client daemon: %q", got)
	}
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string { return "" }
	if got := off(); got != "no_checkout" {
		t.Errorf("with no checkout found: %q", got)
	}
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string { return "/work/shop" }
	join(t, f.st, "01a24ead-0000-7000-8000-00000000000a", "laptop")
	if _, err := f.st.DB().Exec(`UPDATE machines SET polled_at = '2020-01-01T00:00:00.000000Z'`); err != nil {
		t.Fatal(err)
	}
	if got := off(); got != "" {
		t.Errorf("with client daemons: %q", got)
	}
	f.agents.Off = true
	if got := off(); got != "turned_off" {
		t.Errorf("turned off: %q", got)
	}
}

// A send has one owner at each step: the machine that last changed the plan, then another that has the repo, then this
// server, then the user, with why each one passed. A decline moves it on at once, and so does a daemon that doesn't take
// the job within ClaimDeadline.
func TestChain(t *testing.T) {
	const a, b = "01a24ead-0000-7000-8000-00000000000a", "01a24ead-0000-7000-8000-00000000000b"
	for _, c := range []struct {
		name   string
		server bool
		last   string // what the chain ends in: running on the server, or the user
	}{
		{"it ends on this server", true, "server"},
		{"it ends with the user", false, "user"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			f := newAgentFixture(t)
			f.runner.none = !c.server
			st := f.st
			tokens := map[string]string{a: join(t, st, a, "alpha"), b: join(t, st, b, "beta")}
			var now time.Time
			cfg := Config{Store: st, Agents: f.agents, Now: func() time.Time {
				if now.IsZero() {
					return time.Now()
				}
				return now
			}}
			h := New(cfg)
			post := func(m, path, body string) string {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set(ProtocolHeader, "1")
				r.Header.Set("Authorization", "Bearer "+tokens[m])
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", path, w.Code, w.Body)
				}
				return w.Body.String()
			}
			poll := func(m string, free int) (out PollOut) {
				t.Helper()
				if err := json.Unmarshal([]byte(post(m, PollPath, fmt.Sprintf(`{"running": [], "free": %d}`, free))), &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			// Both have the repo; b changed the plan last, so it goes first.
			for _, m := range []string{a, b} {
				st.SetChange(store.Change{
					Actor: "agent", Command: "tasks update", Session: "s" + m, Machine: &store.Machine{ID: m, Host: m},
					Place: func() store.Place {
						return store.Place{Host: m, Repo: "github.com/acme/shop", Directory: "~/shop", Branch: "main"}
					},
				})
				if err := st.Update(ctx, func(tx *store.Tx) error {
					doc, err := tx.Load(ctx, "demo")
					if err != nil {
						return err
					}
					if err := tx.SetPlanOrigin(ctx, doc.Plan.ID, "github.com/acme/shop", "main", ""); err != nil {
						return err
					}
					doc.Plan.Title += "."
					_, err = tx.SaveByID(ctx, doc)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
			poll(a, 2)
			poll(b, 2)
			holder := func() string {
				t.Helper()
				var id string
				if err := st.DB().QueryRow(`SELECT coalesce(machine_id, '') FROM agent_jobs WHERE ended_at IS NULL`).Scan(&id); err != nil {
					return ""
				}
				return id
			}
			f.clarify("1.6")
			if w := f.send("1.6"); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if got := holder(); got != b {
				t.Fatalf("first: %q, want b", got)
			}
			// b takes it, finds it has no checkout, and declines: it moves on to a at once.
			work := poll(b, 2).Work
			if len(work) != 1 {
				t.Fatalf("work: %+v", work)
			}
			post(b, JobPath+work[0].ID, `{"declined": true, "detail": "it has no checkout of github.com/acme/shop"}`)
			if got := holder(); got != a {
				t.Fatalf("after b declined: %q, want a", got)
			}
			// a is polling but has no free slot, and doesn't take it within the deadline.
			poll(a, 0)
			now = time.Now().Add(ClaimDeadline + time.Second)
			// Just after the server started: a daemon isn't called silent yet, but the claim deadline counts.
			if err := cfg.expireJobs(ctx, now.Add(-time.Second)); err != nil {
				t.Fatal(err)
			}
			var status, step, why string
			if err := st.DB().QueryRow(`SELECT status, coalesce(step, '') FROM blockers WHERE outcome LIKE 'Clarify:%'`).Scan(&status, &step); err != nil {
				t.Fatal(err)
			}
			if err := st.DB().QueryRow(`SELECT group_concat(coalesce(error, ''), ' ') FROM agent_jobs`).Scan(&why); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"beta: it has no checkout of github.com/acme/shop.", "alpha: it didn't take the job within 15s."} {
				if !strings.Contains(why, want) {
					t.Errorf("reasons %q lack %q", why, want)
				}
			}
			if c.last == "user" {
				if status != "open" || step != "failed" || !strings.Contains(why, "Claude Code isn't installed on this server") {
					t.Errorf("with the user: %s/%s %q", status, step, why)
				}
				return
			}
			if status != "review" || holder() != "" {
				t.Errorf("on the server: %s/%s, held by %q", status, step, holder())
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				f.runner.mu.Lock()
				n := len(f.runner.runs)
				f.runner.mu.Unlock()
				if n == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the server started no run")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// With the server's agents turned off and no machine polling, a send stays in review for the agent session the user
// runs themselves (gad inbox wait), instead of being handed back as failed, which that session never sees.
func TestSendWithAgentsOffStaysInReview(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.Off = true
	f.clarify("1.6")
	if w := f.send("1.6"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var status, step string
	if err := f.st.DB().QueryRow(`SELECT status, COALESCE(step, '') FROM blockers WHERE outcome LIKE 'Clarify:%'`).Scan(&status, &step); err != nil {
		t.Fatal(err)
	}
	if status != store.StatusReview || step == store.StepFailed {
		t.Errorf("after the send: status %q, step %q; want it in review", status, step)
	}
	var jobs int
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM agent_jobs`).Scan(&jobs); err != nil || jobs != 0 {
		t.Errorf("%d jobs, %v", jobs, err)
	}
	if n := len(f.runner.runs); n != 0 {
		t.Errorf("the server started %d runs", n)
	}
}
