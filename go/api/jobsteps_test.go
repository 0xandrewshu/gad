package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// jobFixture is a server whose plan's repo is on a client machine, the laptop, with its daemon up.
type jobFixture struct {
	agentFixture
	c      Config
	h      http.Handler
	token  string
	now    time.Time // the server's; zero is the real time
	daemon string    // what the daemon says it is (DaemonHeader)
}

func newJobFixture(t *testing.T) *jobFixture {
	t.Helper()
	ctx := context.Background()
	const laptop = "01a24ead-0000-7000-8000-00000000000a"
	f := &jobFixture{agentFixture: newAgentFixture(t)}
	st := f.st
	f.token = join(t, st, laptop, "laptop")
	f.c = Config{Store: st, Agents: f.agents, Now: func() time.Time {
		if f.now.IsZero() {
			return time.Now()
		}
		return f.now
	}}
	f.h = New(f.c)
	st.SetChange(store.Change{
		Actor: "agent", Command: "tasks update", Session: "s", Machine: &store.Machine{ID: laptop, Host: "laptop"},
		Place: func() store.Place {
			return store.Place{Host: "laptop", Repo: "github.com/acme/shop", Directory: "~/shop", Branch: "main"}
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
	f.poll(`{"running": [], "free": 2}`) // the daemon is up
	return f
}

// call is a call of the daemon's, which the server takes.
func (f *jobFixture) call(path, body string) string {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(ProtocolHeader, "1")
	r.Header.Set("Authorization", "Bearer "+f.token)
	if f.daemon != "" {
		r.Header.Set(DaemonHeader, f.daemon)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		f.t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.String()
}

func (f *jobFixture) poll(body string) (out PollOut) {
	f.t.Helper()
	if err := json.Unmarshal([]byte(f.call(PollPath, body)), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// sendAs sends a question to an agent, once prepare has answered it.
func (f *jobFixture) sendAs(n string, prepare func()) {
	f.t.Helper()
	prepare()
	body := fmt.Sprintf(`{"questions": [{"task": %q, "updated_at": %q}]}`, n, f.task(n).Question.UpdatedAt)
	r := httptest.NewRequest(http.MethodPost, "http://localhost/api/plans/demo/agent", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		f.t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// review has 1.1 answered and sent, and the daemon take it.
func (f *jobFixture) review() Work {
	f.t.Helper()
	f.sendAs("1.1", func() { f.answer("1.1", "B", "But keep a copy.") })
	work := f.poll(`{"running": [], "free": 2}`).Work
	if len(work) != 1 || work[0].Kind != "review" || work[0].Role != "" {
		f.t.Fatalf("work: %+v", work)
	}
	return work[0]
}

// replies sends what the agent of w came to, as the daemon does, with w's state.
func (f *jobFixture) replies(w Work, r JobReply) JobDone {
	f.t.Helper()
	r.State = w.State
	var done JobDone
	if err := json.Unmarshal([]byte(f.call(JobPath+w.ID, string(mustJSON(f.t, r)))), &done); err != nil {
		f.t.Fatal(err)
	}
	return done
}

// goesOn is replies, for a job that goes on with another agent in role.
func (f *jobFixture) goesOn(w Work, r JobReply, role string) Work {
	f.t.Helper()
	done := f.replies(w, r)
	if done.Used || done.Next == nil || done.Next.ID != w.ID || done.Next.Role != role || done.Next.Repo != w.Repo || len(done.Next.Directories) != 1 {
		f.t.Fatalf("not another agent as %q: %+v", role, done)
	}
	return *done.Next
}

func output(t *testing.T, v any) JobReply {
	t.Helper()
	return JobReply{Output: mustJSON(t, v), Session: "claude-1"}
}

const steppingDaemon = `{"author": {"name": "claude-opus-5-5", "effort": "high"}, "reviewer": {"name": "claude-haiku-5-5", "effort": "low"}}`

// TestJobSteps: a job goes through its author, the reviewer and a rewrite on one client, and is saved once.
func TestJobSteps(t *testing.T) {
	f := newJobFixture(t)
	f.daemon = steppingDaemon
	w := f.review()
	first := output(t, review("concern", question("Which hatch?", raised, "1.3")))
	look := f.goesOn(w, first, RoleReviewer)
	if look.Schema != reviewerSchema || !strings.Contains(look.Prompt, "Title: Which hatch?") || !strings.Contains(look.Prompt, "B: Really drop it? But keep a copy.") {
		t.Errorf("the reviewer's work: %+v", look)
	}
	// An answer that got lost: the daemon sends its reply again, and gets the same work.
	if again := f.goesOn(w, first, RoleReviewer); again.Prompt != look.Prompt {
		t.Errorf("another prompt for the same reply:\n%s", again.Prompt)
	}
	if polled := f.poll(`{"running": ["` + w.ID + `"], "free": 1}`); len(polled.Work) != 0 || len(polled.Stop) != 0 {
		t.Errorf("between the steps: %+v", polled)
	}
	// The state is all there is, so a server that restarts goes on with it.
	f.h = New(f.c)
	fix := f.goesOn(look, output(t, findings(judged("question 1", sendBackAt, "The hatch is a word of the plan's."))), "")
	if fix.Schema != reviewSchema || !strings.Contains(fix.Prompt, "You've written your answer to this once already.") || !strings.Contains(fix.Prompt, "The hatch is a word of the plan's.") {
		t.Errorf("the rewrite's work: %+v", fix)
	}
	second := f.goesOn(fix, output(t, review("concern", question("Which export button?", raised, "1.3"))), RoleReviewer)
	if !strings.Contains(second.Prompt, "Which export button?") {
		t.Errorf("the second look is at:\n%s", second.Prompt)
	}
	if all, _ := f.comments(); len(all) != 1 {
		t.Errorf("%d comments before it's done", len(all))
	}
	if done := f.replies(second, output(t, findings(judged("question 1", 5)))); !done.Used || done.Next != nil {
		t.Fatalf("the last reply: %+v", done)
	}
	if note := f.raisedNote("B2"); f.title("B2") != "Which export button?" || strings.Contains(note, "Still not right") {
		t.Errorf("%q, note %s", f.title("B2"), note)
	}
	f.wantStages("review queued done", "review drafting done", "review checking flagged: The hatch is a word of the plan's.", "review rewriting done", "review checking passed")
	var n, models, batches int
	if err := f.st.DB().QueryRow(`SELECT count(*), count(DISTINCT model), count(DISTINCT batch) FROM run_stages s JOIN machines m ON m.id = s.machine_id WHERE m.title = 'laptop'`).Scan(&n, &models, &batches); err != nil || n != 5 || models != 2 || batches != 1 {
		t.Errorf("%d stages on the laptop, as %d models in %d batches, %v", n, models, batches, err)
	}
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM run_stages WHERE claude_session = 'claude-1'`).Scan(&n); err != nil || n != 4 {
		t.Errorf("%d stages name a Claude session, want all 4 that ran an agent, %v", n, err)
	}
	if f.ran() != 0 {
		t.Errorf("the server ran %d agents", f.ran())
	}
}

// TestJobStepFails: when the reviewer or the rewrite fails, the first draft is saved, and says so.
func TestJobStepFails(t *testing.T) {
	limit := JobReply{Problem: agent.UsageLimit, Session: "claude-failed"}
	for _, c := range []struct {
		name  string
		look  JobReply // "" output: the reviewer fails
		fix   *JobReply
		note  string
		stage string // the last
	}{
		{"the reviewer", limit, nil, "Not reviewed:", "review checking failed"},
		{"the reviewer has no checkout anymore", JobReply{Declined: true, Detail: "it has no checkout"}, nil, "Not reviewed:", "review checking failed"},
		{"the reviewer's reply doesn't fit", output(t, map[string]any{"items": 3}), nil, "Not reviewed:", "review checking failed"},
		{"the rewrite", output(t, findings(judged("question 1", 90, "It's unclear."))), &limit, "Not rewritten:", "review rewriting failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newJobFixture(t)
			f.daemon = steppingDaemon
			w := f.goesOn(f.review(), output(t, review("concern", question("Which hatch?", raised, "1.3"))), RoleReviewer)
			last := c.look
			if c.fix != nil {
				w, last = f.goesOn(w, c.look, ""), *c.fix
			}
			if done := f.replies(w, last); !done.Used || done.Next != nil {
				t.Fatalf("%+v", done)
			}
			if note := f.raisedNote("B2"); f.title("B2") != "Which hatch?" || !strings.Contains(note, c.note) {
				t.Errorf("%q, note %s, want %q", f.title("B2"), note, c.note)
			}
			if got := f.stages(); !strings.HasPrefix(got[len(got)-1], c.stage) {
				t.Errorf("stages %q", got)
			}
			if last.Session != "" {
				var n int
				if err := f.st.DB().QueryRow(`SELECT count(*) FROM run_stages WHERE outcome = 'failed' AND claude_session = ?`, last.Session).Scan(&n); err != nil || n != 1 {
					t.Errorf("%d failed stages name their Claude session, %v", n, err)
				}
			}
		})
	}
}

// TestJobRejectedReplyKeepsSession: a reply that doesn't fit saves nothing, but its stage still names the transcript.
func TestJobRejectedReplyKeepsSession(t *testing.T) {
	f := newJobFixture(t)
	w := f.review()
	if done := f.replies(w, JobReply{Session: "claude-rejected", Output: []byte(`{}`)}); done.Used {
		t.Fatalf("%+v", done)
	}
	var n int
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM run_stages WHERE claude_session = 'claude-rejected'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d stages name the rejected reply's Claude session, %v", n, err)
	}
}

// TestOldDaemon: a daemon from before the steps has its agent's reply saved at once, with a note that nobody checked it.
func TestOldDaemon(t *testing.T) {
	f := newJobFixture(t)
	w := f.review()
	if len(w.State) != 0 {
		t.Errorf("state for an old daemon: %s", w.State)
	}
	if done := f.replies(w, output(t, review("concern", question("Which copy?", raised, "1.3")))); !done.Used || done.Next != nil {
		t.Fatalf("%+v", done)
	}
	if note := f.raisedNote("B2"); !strings.Contains(note, "Not reviewed:") || !strings.Contains(note, "laptop is too old") {
		t.Errorf("note %s", note)
	}
	f.wantStages("review queued done", "review drafting done")
}

// TestJobStopsBetweenSteps: a daemon that goes silent between two steps has its question given back, and one whose
// question changed is told to stop.
func TestJobStopsBetweenSteps(t *testing.T) {
	ctx := context.Background()
	t.Run("silent", func(t *testing.T) {
		f := newJobFixture(t)
		f.daemon = steppingDaemon
		w := f.goesOn(f.review(), output(t, review("concern", question("Which hatch?", raised, "1.3"))), RoleReviewer)
		f.now = time.Now().Add(2 * time.Minute)
		if err := f.c.expireJobs(ctx, time.Time{}); err != nil {
			t.Fatal(err)
		}
		var status, step string
		if err := f.st.DB().QueryRow(`SELECT b.status, b.step FROM blockers b JOIN agent_jobs j ON j.row_id = b.id`).Scan(&status, &step); err != nil || status != store.StatusOpen || step != store.StepFailed {
			t.Errorf("1.1 is %s, %s, %v", status, step, err)
		}
		got := f.stages()
		if last := got[len(got)-1]; !strings.HasPrefix(last, "review checking failed: ") || !strings.Contains(last, "stopped answering") {
			t.Errorf("stages %q", got)
		}
		if done := f.replies(w, output(t, findings())); done.Used || done.Next != nil {
			t.Errorf("a reply after that: %+v", done)
		}
	})
	t.Run("changed", func(t *testing.T) {
		f := newJobFixture(t)
		f.daemon = steppingDaemon
		w := f.goesOn(f.review(), output(t, review("concern", question("Which hatch?", raised, "1.3"))), RoleReviewer)
		f.answer("1.1", "A", "Keep it after all.")
		if out := f.poll(`{"running": ["` + w.ID + `"], "free": 1}`); len(out.Stop) != 1 {
			t.Errorf("not stopped: %+v", out)
		}
		got := f.stages()
		if last := got[len(got)-1]; last != "review checking changed" {
			t.Errorf("stages %q", got)
		}
		if done := f.replies(w, output(t, findings())); done.Used || done.Next != nil {
			t.Errorf("a reply after that: %+v", done)
		}
	})
}

// TestJobCorrection: what the reviewer confirmed is kept through a rewrite that fails, since that draft is saved.
func TestJobCorrection(t *testing.T) {
	f := newJobFixture(t)
	f.daemon = steppingDaemon
	out := review("concern", question("Which hatch?", raised, "1.3"))
	out["changes"] = corrected(nil)["changes"]
	w := f.goesOn(f.review(), output(t, out), RoleReviewer)
	look := findings(judged("question 1", 90, "It's unclear."), judged("changes", 5))
	look["corrections"] = confirms(true)["corrections"]
	w = f.goesOn(w, output(t, look), "")
	if done := f.replies(w, JobReply{Problem: agent.UsageLimit}); !done.Used {
		t.Fatalf("%+v", done)
	}
	if f.title("1.3") != "Build it without the copy" || len(f.posted(plan.CommentChanged)) != 1 {
		_, short := f.comments()
		t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
	}
}
