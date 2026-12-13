package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// restarted is another gad serve on f's database, as after a stop: its own agents, with its clock at now.
func (f agentFixture) restarted(now time.Time) (Config, *fakeRunner) {
	r := &fakeRunner{}
	name := "claude-code"
	a := NewAgents(AgentConfig{
		Runner: r, Dir: f.agents.Dir, Repos: f.agents.Repos, Change: f.agents.Change, By: plan.Comment{Actor: "agent", Agent: &name},
	})
	f.t.Cleanup(a.Close)
	return Config{Store: f.st, Agents: a, Now: func() time.Time { return now }}, r
}

// on is f with c as its server: its page, its agents and their runner.
func (f agentFixture) on(c Config, r *fakeRunner) agentFixture {
	f.h, f.agents, f.runner = New(c), c.Agents, r
	return f
}

// cutOff sends a question to f's agent and stops the server while the agent works on it, as Ctrl-C does.
func (f agentFixture) cutOff(number string) {
	f.t.Helper()
	f.clarify(number)
	f.send(number)
	r := f.run(0)
	f.agents.Close()
	<-r.ended
}

// crashed is cutOff, but the server didn't log the run's end, as after a crash.
func (f agentFixture) crashed(number string) {
	f.t.Helper()
	f.cutOff(number)
	if _, err := f.st.DB().Exec(`DELETE FROM runs WHERE action = 'ended'`); err != nil {
		f.t.Fatal(err)
	}
}

// recovered are the comments gad's start left on the plan's questions, and the commands of the changes it recorded.
func (f agentFixture) recovered() (said []string, commands []string) {
	f.t.Helper()
	all, _ := f.comments()
	for _, c := range all {
		if c.Actor == "gad" {
			said = append(said, c.Body)
		}
	}
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		changes, _, err := tx.Changes(context.Background(), f.docID())
		for _, c := range changes {
			if c.Command == store.CommandRecover {
				commands = append(commands, c.Actor+" "+c.Command)
			}
		}
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return said, commands
}

// TestRecoverRuns: a question whose agent a server was running when it stopped is sent again when the next server
// starts, and the history says that gad's start did it.
func TestRecoverRuns(t *testing.T) {
	f := newAgentFixture(t)
	f.cutOff("1.1")
	if got := f.task("1.1").Question.Submit; got == "" {
		t.Fatalf("after the stop: submit %q", got)
	}
	now := time.Now()
	c, runner := f.restarted(now)
	if wait, err := c.recoverRuns(context.Background(), now); err != nil || wait != 0 {
		t.Fatalf("wait %v, %v", wait, err)
	}
	f = f.on(c, runner)
	r := f.run(0)
	if !strings.HasPrefix(r.req.Session, "serve-"+recoverPrefix) {
		t.Errorf("session %q", r.req.Session)
	}
	if got := f.log("1.1"); got != "serve started, serve ended, serve recovered, serve started" {
		t.Errorf("log %q", got)
	}
	said, commands := f.recovered()
	if len(said) != 1 || !strings.Contains(said[0], "as a step of its start: it sent the question to an agent again.") ||
		strings.Join(commands, ",") != "gad serve recover" {
		t.Errorf("comments %q, changes %q", said, commands)
	}
	// Taken back once: the next look finds nothing.
	if wait, err := c.recoverRuns(context.Background(), now); err != nil || wait != 0 {
		t.Errorf("again: wait %v, %v", wait, err)
	}
	if said, _ := f.recovered(); len(said) != 1 {
		t.Errorf("again: %q", said)
	}
	r.reply(map[string]any{"design": rewritten, "reply": "ok"})
	f.wait("")
}

// TestRecoverCrash: a run whose end wasn't logged may still be another server's, so it's left until no agent could
// still be running it, and then taken back with its end logged.
func TestRecoverCrash(t *testing.T) {
	f := newAgentFixture(t)
	f.crashed("1.1")
	now := time.Now()
	c, runner := f.restarted(now)
	f = f.on(c, runner)
	wait, err := c.recoverRuns(context.Background(), now)
	if err != nil || wait <= recoverAfter-time.Minute || wait > recoverAfter {
		t.Fatalf("wait %v, %v", wait, err)
	}
	if said, commands := f.recovered(); len(said)+len(commands) != 0 || f.startedOn() != "1.1" {
		t.Errorf("taken back early: %q %q, page says another agent has %q", said, commands, f.startedOn())
	}
	// Nor is a run that started after this server did: it's this server's.
	c.Now = func() time.Time { return now.Add(recoverAfter + time.Second) }
	if wait, err := c.recoverRuns(context.Background(), now.Add(-time.Hour)); err != nil || wait != 0 {
		t.Errorf("wait %v, %v", wait, err)
	}
	if said, _ := f.recovered(); len(said) != 0 {
		t.Errorf("took back a run of its own time: %q", said)
	}
	if _, err := c.recoverRuns(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	r := f.run(0)
	if got := f.log("1.1"); got != "serve started, serve recovered, serve started" {
		t.Errorf("log %q", got)
	}
	if said, _ := f.recovered(); len(said) != 1 || !strings.Contains(said[0], "without ending the run") {
		t.Errorf("comments %q", said)
	}
	r.reply(map[string]any{"design": rewritten, "reply": "ok"})
	f.wait("")
}

// TestRecoverLaterStage: a run that went on to another stage is left for as long after that began as after its start.
func TestRecoverLaterStage(t *testing.T) {
	f := newAgentFixture(t)
	f.crashed("1.1")
	now := time.Now()
	c, runner := f.restarted(now)
	f = f.on(c, runner)
	r, err := f.st.DB().Exec(`UPDATE run_stages SET created_at = ?, ended_at = NULL, outcome = NULL WHERE id = (SELECT max(id) FROM run_stages)`, now.Add(10*time.Minute).UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("%d live stages, %v", n, err)
	}
	c.Now = func() time.Time { return now.Add(recoverAfter + time.Second) }
	if wait, err := c.recoverRuns(context.Background(), now); err != nil || wait < 9*time.Minute {
		t.Errorf("wait %v, %v", wait, err)
	}
	if said, _ := f.recovered(); len(said) != 0 {
		t.Errorf("taken back early: %q", said)
	}
}

// TestRecoverOnce: a run that the start sent again, and that a stop cut off again, goes back to the user.
func TestRecoverOnce(t *testing.T) {
	f := newAgentFixture(t)
	f.cutOff("1.1")
	now := time.Now()
	c, runner := f.restarted(now)
	if _, err := c.recoverRuns(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	f = f.on(c, runner)
	r := f.run(0)
	c.Agents.Close()
	<-r.ended
	last := time.Now()
	c3, runner3 := f.restarted(last)
	f = f.on(c3, runner3)
	if _, err := c3.recoverRuns(context.Background(), last); err != nil {
		t.Fatal(err)
	}
	said, commands := f.recovered()
	if len(said) != 2 || !strings.Contains(said[1], "rather than send it a third time") || len(commands) != 2 {
		t.Errorf("comments %q, changes %q", said, commands)
	}
	if len(runner3.runs) != 0 || f.task("1.1").Question.Step != store.StepFailed || f.startedOn() != "" {
		t.Errorf("%d runs, question %+v, page says another agent has %q", len(runner3.runs), f.task("1.1").Question, f.startedOn())
	}
}

// TestRecoverRace: of two servers that start at once, one takes the run back.
func TestRecoverRace(t *testing.T) {
	f := newAgentFixture(t)
	f.cutOff("1.1")
	now := time.Now()
	a, _ := f.restarted(now)
	b, _ := f.restarted(now)
	var runs []store.CutOffRun
	if err := f.st.View(context.Background(), func(tx *store.Tx) (err error) {
		runs, err = tx.CutOffServeRuns(context.Background(), now)
		return err
	}); err != nil || len(runs) != 1 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	origin, err := a.origin(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Config{a, b} {
		if _, _, err := c.recoverRun(context.Background(), runs[0], now, origin); err != nil {
			t.Fatal(err)
		}
	}
	if said, commands := f.recovered(); len(said) != 1 || len(commands) != 1 {
		t.Errorf("comments %q, changes %q", said, commands)
	}
}

// TestRecoverStageSince: a run that begins another stage after the look that found it too old is left alone, and looked at
// again when that one is too old.
func TestRecoverStageSince(t *testing.T) {
	f := newAgentFixture(t)
	f.crashed("1.1")
	now := time.Now()
	c, _ := f.restarted(now)
	ctx := context.Background()
	var runs []store.CutOffRun
	if err := f.st.View(ctx, func(tx *store.Tx) (err error) { runs, err = tx.CutOffServeRuns(ctx, now); return err }); err != nil || len(runs) != 1 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	if _, err := f.st.DB().Exec(`UPDATE run_stages SET created_at = ?, ended_at = NULL, outcome = NULL WHERE id = (SELECT max(id) FROM run_stages)`, now.Add(10*time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	c.Now = func() time.Time { return now.Add(recoverAfter + time.Second) }
	origin, err := c.origin(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if q, left, err := c.recoverRun(ctx, runs[0], now, origin); err != nil || q != nil || left < 9*time.Minute {
		t.Errorf("%+v, %v left, %v", q, left, err)
	}
	if said, _ := f.recovered(); len(said) != 0 {
		t.Errorf("taken back: %q", said)
	}
}

// TestRecoverLeavesJobs: a question with a live client daemon job is the job's, which WatchJobs moves on: the job whose
// run it was, or one sent since that no daemon has started.
func TestRecoverLeavesJobs(t *testing.T) {
	for _, whose := range []string{"its run's", "a newer one"} {
		t.Run(whose, func(t *testing.T) {
			f := newAgentFixture(t)
			f.crashed("1.1")
			now := time.Now().Add(recoverAfter + time.Second)
			var runs []store.CutOffRun
			if err := f.st.Update(context.Background(), func(tx *store.Tx) (err error) {
				if runs, err = tx.CutOffServeRuns(context.Background(), now); err != nil || len(runs) != 1 {
					return err
				}
				_, err = tx.SendJob(context.Background(), store.Job{PlanID: runs[0].PlanID, Entity: store.RunQuestion, RowID: runs[0].RowID, Kind: "clarify"})
				return err
			}); err != nil || len(runs) != 1 {
				t.Fatalf("%d runs, %v", len(runs), err)
			}
			if whose == "its run's" {
				if _, err := f.st.DB().Exec(`UPDATE agent_jobs SET id = ?`, strings.TrimPrefix(runs[0].Session, "serve-")); err != nil {
					t.Fatal(err)
				}
			}
			c, _ := f.restarted(now)
			if _, err := c.recoverRuns(context.Background(), now); err != nil {
				t.Fatal(err)
			}
			if said, _ := f.recovered(); len(said) != 0 {
				t.Errorf("took back a job's run: %q", said)
			}
		})
	}
}

// TestRecoverLeavesQueued: a question sent again on the new server, and waiting there for its turn, is that send's.
func TestRecoverLeavesQueued(t *testing.T) {
	f := newAgentFixture(t)
	f.cutOff("1.1")
	now := time.Now()
	c, runner := f.restarted(now)
	var runs []store.CutOffRun
	if err := f.st.View(context.Background(), func(tx *store.Tx) (err error) {
		runs, err = tx.CutOffServeRuns(context.Background(), now)
		return err
	}); err != nil || len(runs) != 1 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	k := runKey{runs[0].PlanID, runs[0].RowID}
	c.Agents.mu.Lock()
	c.Agents.runs[k] = &run{asked: asked{plan: k.plan, id: k.id, request: "queued"}, state: runWaiting, cancel: func() {}}
	c.Agents.mu.Unlock()
	if _, err := c.recoverRuns(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if said, _ := f.recovered(); len(said) != 0 || len(runner.runs) != 0 {
		t.Errorf("took back a queued question: %q, %d runs", said, len(runner.runs))
	}
}
