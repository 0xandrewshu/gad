package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The calls of a client machine's daemon. The server writes each prompt and saves each
// reply; the daemon only runs Claude in its own checkout.

const (
	// PollPath is the daemon's poll: its check-in, new work and what to stop.
	PollPath = "/api/v1/agent/poll"
	// JobPath is where a daemon sends what a job came to: POST /api/v1/agent/jobs/{job}.
	JobPath = "/api/v1/agent/jobs/"
)

// PollIn is what a daemon says: the jobs it's running, and how many more it can take.
type PollIn struct {
	Running []string `json:"running"`
	Free    int      `json:"free"`
}

// PollOut is what it's told.
type PollOut struct {
	Work []Work   `json:"work"`
	Stop []string `json:"stop"` // jobs it said it's running that are over: stop them
}

// Work is one job to run.
type Work struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // clarify or review
	Plan string `json:"plan"` // its slug
	Item string `json:"item"` // the question's number
	Repo string `json:"repo"` // whose checkout to run in
	// Directories are where this machine has used the repo, the latest first, with ~ for its home directory.
	Directories []string `json:"directories"`
	Prompt      string   `json:"prompt"`
	Schema      string   `json:"schema"`
	// Role is RoleReviewer for an agent that reads what another wrote; "" for the author.
	Role string `json:"role,omitempty"`
	// State is for the daemon to send back with the reply, as it is.
	State json.RawMessage `json:"state,omitempty"`
}

// JobReply is what a job came to: an output that fits its schema, or why there's none.
type JobReply struct {
	Output  json.RawMessage `json:"output,omitempty"`
	Session string          `json:"session,omitempty"` // Claude Code's, also with a Problem
	Problem agent.Problem   `json:"problem,omitempty"`
	Detail  string          `json:"detail,omitempty"`
	// Declined: the machine can't run it at all (no checkout, no Claude Code), and never started. The job moves on to
	// the next machine, or this server, instead of coming back to the user.
	Declined bool `json:"declined,omitempty"`
	// State is the Work's.
	State json.RawMessage `json:"state,omitempty"`
}

// JobDone answers a JobReply. Used is false for a job that was over by then: nothing was saved. With Next, the job goes on
// with that, and nothing is saved yet.
type JobDone struct {
	Used bool  `json:"used"`
	Next *Work `json:"next,omitempty"`
}

// jobChange is who a job's writes are by: an agent on the machine whose token the call has. The command isn't serve,
// so that this machine counts as one that changed the plan.
func (c Config) jobChange(ctx context.Context, jobID string) store.Change {
	by := c.remoteChange(ctx, Where{Actor: "agent", Agent: "claude-code", Command: "daemon", Session: "serve-" + jobID})
	by.Place = nil
	return by
}

// askedOf is the question a job is for, as it was sent.
func askedOf(j store.SentJob, doc plan.Document) asked {
	q := asked{
		plan: j.PlanID, id: j.RowID, slug: doc.Plan.Slug, what: j.Kind, updatedAt: j.SentUpdatedAt, comment: j.CommentID,
		request: j.ID, takeOver: j.TakeOver,
	}
	if i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == j.RowID }); i >= 0 {
		q.number = doc.Blockers[i].Slug
	}
	return q
}

// poll is POST /api/v1/agent/poll.
func (c Config) poll(w http.ResponseWriter, r *http.Request) {
	var in PollIn
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	ctx := r.Context()
	m, _ := MachineOf(ctx)
	// Not in a transaction of their own: listing reads, and the store has one connection.
	listed, err := c.Store.List(ctx)
	if err != nil {
		opError(w, err)
		return
	}
	out := PollOut{Work: []Work{}, Stop: []string{}}
	err = c.Store.Update(ctx, func(tx *store.Tx) error {
		out = PollOut{Work: []Work{}, Stop: []string{}}
		if err := stillMachine(ctx, tx); err != nil {
			return err
		}
		if err := tx.SeePoll(ctx, m.ID); err != nil {
			return err
		}
		live, err := tx.LiveJobs(ctx)
		if err != nil {
			return err
		}
		mine := map[string]store.SentJob{}
		for _, j := range live {
			if j.MachineID == m.ID {
				mine[j.ID] = j
			}
		}
		for _, id := range in.Running {
			j, ok := mine[id]
			if ok {
				// A question that changed since it was sent: its reply wouldn't be used.
				doc, err := tx.LoadByID(ctx, j.PlanID)
				if err != nil {
					return err
				}
				_, _, err = askedQuestion(ctx, tx, askedOf(j, doc))
				if errors.Is(err, errChanged) {
					ok = false
					err = c.endRun(ctx, tx, j, c.jobChange(ctx, j.ID), "")
					delete(mine, id)
				}
				if err != nil {
					return err
				}
			}
			if !ok {
				out.Stop = append(out.Stop, id)
				continue
			}
			if err := tx.SeeJob(ctx, id); err != nil {
				return err
			}
		}
		claimed := map[string]bool{} // in this poll
		for _, j := range live {
			if _, ok := mine[j.ID]; !ok || j.ClaimedAt != "" || len(out.Work) >= in.Free {
				continue
			}
			// One review or Other run of a plan at a time, on any machine and here, as Agents.reviewing does.
			if changesPlan(j.Kind) && (c.Agents.busyOn(j.PlanID) || slices.ContainsFunc(live, func(o store.SentJob) bool {
				return o.ID != j.ID && o.PlanID == j.PlanID && changesPlan(o.Kind) && (o.ClaimedAt != "" || claimed[o.ID])
			})) {
				continue
			}
			work, ok, err := c.claim(ctx, tx, j, listed, daemonOf(r))
			if err != nil {
				return err
			}
			if ok {
				out.Work = append(out.Work, work)
				claimed[j.ID] = true
			}
		}
		return nil
	})
	if err != nil {
		opError(w, err)
		return
	}
	if len(out.Work) > 0 {
		c.syncRemote(ctx)
	}
	writeValue(w, http.StatusOK, out)
}

// claim hands a job to its daemon: it logs the start, so that other agents see the question is taken, and writes the
// prompt. ok is false for a job that's over instead: the question changed, or another agent has it.
func (c Config) claim(ctx context.Context, tx *store.Tx, j store.SentJob, listed []plan.StoredPlan, d *Daemon) (Work, bool, error) {
	doc, err := tx.LoadByID(ctx, j.PlanID)
	if err != nil {
		return Work{}, false, err
	}
	q := askedOf(j, doc)
	doc, b, err := askedQuestion(ctx, tx, q)
	if errors.Is(err, errChanged) {
		return Work{}, false, tx.EndJob(ctx, j.ID, "")
	}
	if err != nil {
		return Work{}, false, err
	}
	tx.As(c.jobChange(ctx, j.ID))
	var taken *store.TakenError
	if err := tx.StartRun(ctx, store.RunQuestion, b.ID, doc.Plan, j.TakeOver); errors.As(err, &taken) {
		return Work{}, false, tx.EndJob(ctx, j.ID, "")
	} else if err != nil {
		return Work{}, false, err
	}
	stage, err := jobStage(ctx, tx, j)
	if err != nil {
		return Work{}, false, err
	}
	stage.Stage = store.StageDrafting
	if d != nil {
		stage.Model, stage.Effort = d.Author.Name, d.Author.Effort
	}
	if err := tx.ClaimRun(ctx, stage, 0); err != nil {
		return Work{}, false, err
	}
	work, err := c.workOn(ctx, tx, j, doc, b, listed)
	if err != nil {
		return Work{}, false, err
	}
	// "" for the checkout: the server reads none of the daemon's files, so the plan goes in whole.
	thread, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return Work{}, false, err
	}
	work.Prompt, work.Schema = c.runPrompt(j.Kind, doc, b, "", thread)
	if d != nil {
		if work.State, err = json.Marshal(jobState{Stage: store.StageDrafting, Prompted: tx.Now()}); err != nil {
			return Work{}, false, err
		}
	}
	return work, true, tx.ClaimJob(ctx, j.ID)
}

// jobDone is POST /api/v1/agent/jobs/{job}. A reply to a job that's over saves nothing, so a daemon can send one
// again when it didn't hear the answer.
func (c Config) jobDone(w http.ResponseWriter, r *http.Request) {
	var in JobReply
	if err := readBodyOf(w, r, &in, maxJobReply); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	ctx := r.Context()
	m, _ := MachineOf(ctx)
	id := r.PathValue("job")
	used := false
	var next *Work    // what the job goes on with
	var here []*asked // for this server to run, once saved
	replied := ""     // the stage the reply is to
	err := c.Store.Update(ctx, func(tx *store.Tx) error {
		used, here, next = false, nil, nil
		if err := stillMachine(ctx, tx); err != nil {
			return err
		}
		j, err := tx.Job(ctx, id)
		if err != nil {
			return err
		}
		if j.MachineID != m.ID {
			return store.ErrNotFound
		}
		if !j.Live {
			return nil
		}
		state, err := stateOf(in, j)
		if err != nil {
			return err
		}
		// Before anything ends the stage.
		replied = state.Stage
		if err := c.nameStage(ctx, tx, j, replied, in.Session); err != nil {
			return err
		}
		first := state.Stage == store.StageDrafting
		if in.Declined && first {
			listed, err := tx.List(ctx)
			if err != nil {
				return err
			}
			q, err := c.reassign(ctx, tx, j, m.Title, strings.TrimSpace(in.Detail), listed)
			if q != nil {
				here = append(here, q)
			}
			return err
		}
		if in.Problem != "" && first {
			return c.giveBack(ctx, tx, j, c.jobChange(ctx, j.ID), failureText(m.Title, in))
		}
		doc, err := tx.LoadByID(ctx, j.PlanID)
		if err != nil {
			return err
		}
		q := askedOf(j, doc)
		doc, b, err := askedQuestion(ctx, tx, q)
		if errors.Is(err, errChanged) {
			return c.endRun(ctx, tx, j, c.jobChange(ctx, j.ID), "")
		}
		if err != nil {
			return err
		}
		// Another run took the question over since: its reply is the one that counts.
		runs, err := tx.UnfinishedRuns(ctx, j.PlanID)
		if err != nil {
			return err
		}
		if u, ok := runs[j.RowID]; !ok || u.Session != q.session() {
			return tx.EndJob(ctx, j.ID, "")
		}
		p, then, outcome, note, err := c.jobStep(ctx, tx, j, doc, in, state, daemonOf(r), m.Title)
		if err != nil {
			return err
		}
		if then != stepSave {
			next, err = c.handOn(ctx, tx, j, doc, b, p, then, state, daemonOf(r), outcome, note)
			return err
		}
		if err := endJobStage(ctx, tx, j, outcome, note); err != nil {
			return err
		}
		by := c.jobChange(ctx, j.ID)
		if err := c.endRun(ctx, tx, j, by, ""); err != nil {
			return err
		}
		by.Session = p.d.Session
		tx.As(by)
		// The saves of a local run, with this machine as who wrote the comments.
		name := by.Agent
		remote := c
		remote.Agents = &Agents{AgentConfig: AgentConfig{By: plan.Comment{Actor: by.Actor, Agent: &name, Host: &by.Host}}}
		said := plan.Comment{ParentID: plan.NullID(j.CommentID), StartedAt: &j.ClaimedAt}
		used = true
		return remote.saveRun(ctx, j.Kind, tx, doc, b, p.d.Reply, said, p.d.read)
	})
	var bad *agent.Error
	if errors.As(err, &bad) { // a reply that doesn't fit: nothing was saved, and the question goes back
		used, next = false, nil
		err = c.Store.Update(ctx, func(tx *store.Tx) error {
			if err := stillMachine(ctx, tx); err != nil {
				return err
			}
			j, err := tx.Job(ctx, id)
			if err != nil || !j.Live {
				return err
			}
			// The rollback took the session's name with it.
			if err := c.nameStage(ctx, tx, j, replied, in.Session); err != nil {
				return err
			}
			return c.giveBack(ctx, tx, j, c.jobChange(ctx, j.ID), failureText(m.Title, JobReply{Problem: bad.Problem, Detail: bad.Detail}))
		})
	}
	if err != nil {
		opError(w, err)
		return
	}
	c.syncRemote(ctx)
	c.startHere(here)
	writeValue(w, http.StatusOK, JobDone{Used: used, Next: next})
}

// nameStage records the Claude Code session that a daemon's reply came from on the job's stage, if the job is still in
// the stage that was replied to: a reply that's sent twice finds it in another, and names none.
func (c Config) nameStage(ctx context.Context, tx *store.Tx, j store.SentJob, replied, session string) error {
	if session == "" {
		return nil
	}
	stage, err := jobStage(ctx, tx, j)
	if err != nil || stage.Stage != replied {
		return err
	}
	tx.As(c.jobChange(ctx, j.ID))
	return tx.SetStageClaudeSession(ctx, stage.Session, session)
}

// maxJobReply is the most of a job's reply: an answer, and the draft before it that its state has.
const maxJobReply = 8 * maxBody

// failureText says why a run on a machine came to nothing.
func failureText(machine string, r JobReply) string {
	why := map[agent.Problem]string{
		agent.NotInstalled: "Claude Code isn't installed there, or not on the daemon's PATH",
		agent.Outdated:     "Claude Code there is too old",
		agent.NotLoggedIn:  "Claude Code isn't logged in there",
		agent.UsageLimit:   "the Claude usage limit was reached",
		agent.TooSlow:      "it took too long",
		agent.BadReply:     "it gave no usable reply",
	}[r.Problem]
	if why == "" {
		why = strings.TrimSpace(r.Detail)
	}
	return "The agent on " + machine + " failed: " + strings.TrimSuffix(why, ".") + "."
}

// endRun ends a job, and logs that its run stopped.
func (c Config) endRun(ctx context.Context, tx *store.Tx, j store.SentJob, by store.Change, why string) error {
	tx.As(by)
	if err := tx.EndRun(ctx, store.RunQuestion, j.RowID, j.PlanID); err != nil {
		return err
	}
	return tx.EndJob(ctx, j.ID, why)
}

// giveBack ends a job and gives the user its question again, with why, unless it's another question by now.
func (c Config) giveBack(ctx context.Context, tx *store.Tx, j store.SentJob, by store.Change, why string) error {
	// Another run took the question over since (gad runs start --take-over): it's that run's, and its reply counts.
	runs, err := tx.UnfinishedRuns(ctx, j.PlanID)
	if err != nil {
		return err
	}
	if u, ok := runs[j.RowID]; ok && u.Session != "serve-"+j.ID {
		return tx.EndJob(ctx, j.ID, why)
	}
	if err := c.endRun(ctx, tx, j, by, why); err != nil {
		return err
	}
	doc, err := tx.LoadByID(ctx, j.PlanID)
	if err != nil {
		return err
	}
	if _, _, err := askedQuestion(ctx, tx, askedOf(j, doc)); errors.Is(err, errChanged) {
		return nil
	} else if err != nil {
		return err
	}
	return setInReview(ctx, tx, j.PlanID, []string{j.RowID}, store.StatusOpen, store.StepFailed)
}

// expireJobs moves on what daemons didn't take or went silent on. A job its daemon was never handed goes to the next
// machine, or this server, when the daemon is silent or hasn't taken it within ClaimDeadline (it has no free slot, say);
// one it was handed goes back to the user when the daemon is silent. A daemon isn't called silent within DaemonSilence
// of since, when the server started: it couldn't poll before that. The claim deadline still counts then.
func (c Config) expireJobs(ctx context.Context, since time.Time) error {
	now := c.Now()
	starting := now.Sub(since) < store.DaemonSilence
	// due says what to do with a job now, and with which machine's name: "" for nothing. live are all the live jobs.
	due := func(tx *store.Tx, j store.SentJob, live []store.SentJob) (name, why string, err error) {
		name, quiet, err := tx.Silent(ctx, j, now)
		switch {
		case err != nil:
			return "", "", err
		case quiet && !starting && j.ClaimedAt != "":
			return name, name + " stopped answering.", nil
		case quiet && !starting:
			return name, "its daemon stopped answering", nil
		case j.ClaimedAt != "":
			return "", "", nil
		}
		// A review or Other run that waits for another of its plan's (poll) has its deadline from when that one ended.
		since := j.CreatedAt
		if changesPlan(j.Kind) {
			if slices.ContainsFunc(live, func(o store.SentJob) bool {
				return o.ID != j.ID && o.PlanID == j.PlanID && changesPlan(o.Kind) && o.ClaimedAt != ""
			}) {
				return "", "", nil // it waits
			}
			ended, err := tx.LastPlanJobEnd(ctx, j.PlanID, mdplan.SubmitReview, mdplan.SubmitOther)
			if err != nil {
				return "", "", err
			}
			since = max(since, ended)
		}
		if since < now.Add(-ClaimDeadline).UTC().Format("2006-01-02T15:04:05.000000Z07:00") {
			return name, "it didn't take the job within " + ClaimDeadline.String(), nil
		}
		return "", "", nil
	}
	var needed bool
	if err := c.Store.View(ctx, func(tx *store.Tx) error {
		live, err := tx.LiveJobs(ctx)
		if err != nil {
			return err
		}
		for _, j := range live {
			if _, why, err := due(tx, j, live); err != nil || why != "" {
				needed = true
				return err
			}
		}
		return nil
	}); err != nil || !needed { // nothing to write, which is nearly always
		return err
	}
	listed, err := c.Store.List(ctx)
	if err != nil {
		return err
	}
	var here []*asked // for this server to run, once saved
	err = c.Store.Update(ctx, func(tx *store.Tx) error {
		here = nil
		live, err := tx.LiveJobs(ctx)
		if err != nil {
			return err
		}
		for _, j := range live {
			name, why, err := due(tx, j, live)
			if err != nil || why == "" {
				if err != nil {
					return err
				}
				continue
			}
			if j.ClaimedAt == "" {
				q, err := c.reassign(ctx, tx, j, name, why, listed)
				if err != nil {
					return err
				}
				if q != nil {
					here = append(here, q)
				}
				continue
			}
			by := store.Change{Actor: "agent", Agent: "claude-code", Command: "serve", Session: "serve-" + j.ID}
			if err := c.giveBack(ctx, tx, j, by, why); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		c.startHere(here)
	}
	return err
}

// syncRemote tells the agents here which plans a client daemon runs a review or an Other run of (Agents.setRemote).
func (c Config) syncRemote(ctx context.Context) {
	if c.Agents == nil {
		return
	}
	plans := map[string]bool{}
	err := c.Store.View(ctx, func(tx *store.Tx) error {
		live, err := tx.LiveJobs(ctx)
		for _, j := range live {
			if j.ClaimedAt != "" && changesPlan(j.Kind) {
				plans[j.PlanID] = true
			}
		}
		return err
	})
	if err != nil {
		if c.Log != nil && ctx.Err() == nil {
			c.Log.Error("Can't read the jobs client daemons have", "error", err)
		}
		return
	}
	c.Agents.setRemote(plans)
}

// WatchJobs looks every few seconds for jobs whose daemon went silent, until ctx is done.
func (c Config) WatchJobs(ctx context.Context) {
	if c.Now == nil {
		c.Now = time.Now
	}
	since := c.Now()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.expireJobs(ctx, since); err != nil && ctx.Err() == nil && c.Log != nil {
				c.Log.Error("Can't look for silent daemons", "error", err)
			}
			c.syncRemote(ctx)
		}
	}
}
