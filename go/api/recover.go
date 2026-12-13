package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// A step of gad serve's start: taking back the questions whose agent a server
// that stopped was running. Requests need none of this, since WatchRequests reads them from the database, nor jobs sent
// to client daemons, which WatchJobs moves on. A question's run lives only in the memory of the server that runs it, so
// when that server stops, the question stays with the agents (status review) and no server runs it. After a clean stop
// the log says the run ended, and only an agent in a terminal (gad tasks next) would take it; after a crash the log still
// has the start, so the page shows it as another agent's and gad tasks next passes it over.

// recoverAfter is how old a run whose end wasn't logged has to be before a server that starts takes it back. Another
// gad serve may share the database and still be running it, but a live server stops its agent at the timeout, and saves
// the reply within lockWait. It's no proof for a server that crashed: the agent has a process group of its own, so it
// can outlive the server, with no timeout left to stop it. What it then writes to the server is lost, but its commands
// still run, beside those of the agent the question is sent to again.
const recoverAfter = agent.DefaultTimeout + lockWait + time.Minute

// recoverPrefix starts the request ID, and so the session, of a run that this step starts, so that one cut off again
// isn't sent a third time: a server that crashes on a run would start it, and crash, again and again.
const recoverPrefix = "recover-"

// RecoverRuns takes back, once, the questions whose agent a stopped server was running, from before since, when this
// server started. One whose end wasn't logged is waited for until no agent could still be running it. It returns when
// none is left, or when ctx is done.
func (c Config) RecoverRuns(ctx context.Context, since time.Time) {
	if c.Agents == nil {
		return
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	for {
		wait, err := c.recoverRuns(ctx, since)
		if err != nil {
			if ctx.Err() == nil {
				c.Agents.Log.Error("Can't take back the agent runs a stop cut off", "error", err)
			}
			return
		}
		if wait == 0 {
			return
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// recoverRuns takes back the runs that are due, and says how long to wait for the next one: 0 when there's none.
func (c Config) recoverRuns(ctx context.Context, since time.Time) (time.Duration, error) {
	var runs []store.CutOffRun
	if err := c.Store.View(ctx, func(tx *store.Tx) (err error) {
		runs, err = c.cutOff(ctx, tx, since)
		return err
	}); err != nil || len(runs) == 0 {
		return 0, err
	}
	listed, err := c.Store.List(ctx)
	if err != nil {
		return 0, err
	}
	now, wait := c.Now(), time.Duration(0)
	for _, r := range runs {
		if left := r.Since.Add(recoverAfter).Sub(now); !r.Ended && left > 0 {
			if wait == 0 || left < wait {
				wait = left
			}
			continue
		}
		i := slices.IndexFunc(listed, func(p plan.StoredPlan) bool { return p.ID == r.PlanID })
		if i < 0 {
			continue // deleted since: so is the question
		}
		q, left, err := c.recoverRun(ctx, r, since, listed[i])
		if err != nil {
			return 0, fmt.Errorf("run %s: %w", r.ID, err)
		}
		if left > 0 && (wait == 0 || left < wait) {
			wait = left
		}
		if q != nil {
			c.startAsked(*q)
		}
	}
	return wait, nil
}

// cutOff are the runs of gad serves that were cut off before since, but those of a question with a live client daemon
// job, which WatchJobs moves on: the job whose run it was, or one sent since that no daemon has started yet.
func (c Config) cutOff(ctx context.Context, tx *store.Tx, since time.Time) ([]store.CutOffRun, error) {
	runs, err := tx.CutOffServeRuns(ctx, since)
	if err != nil || len(runs) == 0 {
		return runs, err
	}
	live, err := tx.LiveJobs(ctx)
	return slices.DeleteFunc(runs, func(r store.CutOffRun) bool {
		return slices.ContainsFunc(live, func(j store.SentJob) bool {
			return r.Session == "serve-"+j.ID || (j.Entity == store.RunQuestion && j.RowID == r.RowID)
		})
	}), err
}

// recoverRun takes back one run, in one transaction recorded as gad's CommandRecover. It logs that in the runs log, sends the question again as a Submit on the page would, or gives it back to the user, and
// says so in a comment on the question, which puts the step in the plan's history and on the page. It returns the
// question when this server is to run it, or how long to wait when the run has gone on to another stage since the caller
// looked: its server is still there.
func (c Config) recoverRun(ctx context.Context, r store.CutOffRun, since time.Time, origin plan.StoredPlan) (*asked, time.Duration, error) {
	by := c.Agents.Change
	by.Actor, by.Agent, by.Session, by.Command = "gad", "", "", store.CommandRecover
	var here *asked
	var did string
	var left time.Duration
	err := c.Agents.update(ctx, c.Store.Update, func(tx *store.Tx) error {
		here, did, left = nil, "", 0
		tx.As(by)
		// Again, with the write lock: of two servers that start at once, the second finds it taken back.
		still, err := c.cutOff(ctx, tx, since)
		at := slices.IndexFunc(still, func(s store.CutOffRun) bool { return s.ID == r.ID })
		if err != nil || at < 0 {
			return err
		}
		if left = still[at].Since.Add(recoverAfter).Sub(c.Now()); !still[at].Ended && left > 0 {
			return nil
		}
		left = 0
		// Sent again on this server since it started, and waiting for its turn: that send has it, with no start logged
		// yet. Sending it once more would take the question from that send, whose failure would then not hand it back.
		if c.Agents.busy(runKey{r.PlanID, r.RowID}) {
			return nil
		}
		if err := tx.RecoverRun(ctx, r); err != nil {
			return err
		}
		if err := tx.LoseRunStages(ctx, store.RunQuestion, r.RowID); err != nil {
			return err
		}
		doc, page, err := c.loadPage(ctx, tx, origin.Slug, origin)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == r.RowID })
		if i < 0 {
			return nil
		}
		b := doc.Blockers[i]
		stored, what := submitted(page, b)
		giveBack := true
		switch {
		case doc.Plan.Status.Closed():
			did = "the plan is closed, so it gave the question back to you."
		case what == "" || mdplan.ForNextAgent(what):
			did = "nothing in the question is left for an agent, so it gave it back to you."
		case strings.HasPrefix(r.Session, "serve-"+recoverPrefix):
			did = "it had sent the question again after an earlier stop, so it gave it back to you rather than send it a " +
				"third time: send it again when you're ready."
		default:
			giveBack = false
			q, err := c.ask(ctx, tx, &doc, page, b.Slug, stored, false)
			if err != nil {
				return err
			}
			q.request = recoverPrefix + plan.NewID()
			off, _ := c.Agents.off(origin, c.Agents.checkout(ctx, tx, origin))
			if err := c.dispatch(ctx, tx, doc.Plan.ID, origin, off, &q); err != nil {
				return err
			}
			if did, err = c.sentAgain(ctx, tx, q); err != nil {
				return err
			}
			if !q.elsewhere {
				q.failed = func() { c.handBack(q) }
				here = &q
			}
		}
		if giveBack {
			if err := tx.SetBlockerState(ctx, b.ID, store.StatusOpen, store.StepFailed); err != nil {
				return err
			}
		}
		_, err = tx.AddComment(ctx, plan.Comment{
			BlockerID: plan.NullID(b.ID), Kind: plan.CommentPlain, Body: recoverNote(r, did),
			Actor: by.Actor, Host: c.Agents.By.Host, Repo: c.Agents.By.Repo, Cwd: c.Agents.By.Cwd,
		})
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	if did != "" {
		c.Agents.Log.Info("Agent run that a stop cut off taken back", "plan", origin.Slug, "blocker_id", r.RowID,
			"session", r.Session, "started_at", r.StartedAt.UTC().Format(time.RFC3339), "ended", r.Ended, "did", did)
	}
	return here, left, nil
}

// recoverNote is gad's comment on a question that its start took back.
func recoverNote(r store.CutOffRun, did string) string {
	how := "stopped"
	if !r.Ended {
		how = "stopped without ending the run, as after a crash,"
	}
	return fmt.Sprintf("gad serve %s while an agent was working on this (session %s, started %s). When gad serve started "+
		"again, it took the question back, as a step of its start: %s", how, r.Session, r.StartedAt.UTC().Format("2006-01-02 15:04 UTC"), did)
}

// sentAgain says where dispatch sent a question that recoverRun sends again.
func (c Config) sentAgain(ctx context.Context, tx *store.Tx, q asked) (string, error) {
	if !q.elsewhere {
		return "it sent the question to an agent again.", nil
	}
	stamps, err := tx.BlockerStamps(ctx, q.plan)
	if err != nil || stamps[q.id].Status == store.StatusReview {
		return "it sent the question again, to a client machine's agent.", err
	}
	return "no agent can run it now, so it gave the question back to you: send it again when one can.", nil
}
