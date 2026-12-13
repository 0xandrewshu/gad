package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// ClaimDeadline is how long a machine has to take a job its daemon is polling for. A busy daemon, one that went quiet
// and one that declines all come to the same: the job moves on.
const ClaimDeadline = 15 * time.Second

// The chain of a send. The server decides who has it, in this order, and
// each step is answered or times out: the machines that are polling and have the repo, one after the other, then this
// server in a checkout of its own, then the user, with every reason. A daemon answers a job by running it, or by
// declining it (JobReply.Declined); it never leaves one unanswered for longer than ClaimDeadline.

// reassign moves on a job whose machine didn't take it, and says why. It returns the question for this server to run,
// when that's where it went: the caller starts it once the transaction is saved.
func (c Config) reassign(ctx context.Context, tx *store.Tx, j store.SentJob, machine, why string, listed []plan.StoredPlan) (*asked, error) {
	by := c.jobChange(ctx, j.ID)
	why = machine + ": " + strings.TrimSuffix(why, ".") + "."
	// Another run took the question over since (gad runs start --take-over): it's that run's, and not this job's to move.
	runs, err := tx.UnfinishedRuns(ctx, j.PlanID)
	if err != nil {
		return nil, err
	}
	if u, ok := runs[j.RowID]; ok && u.Session != "serve-"+j.ID {
		return nil, tx.EndJob(ctx, j.ID, why)
	}
	stage, err := jobStage(ctx, tx, j)
	if err != nil {
		return nil, err
	}
	if j.ClaimedAt != "" {
		if err := c.endRun(ctx, tx, j, by, why); err != nil {
			return nil, err
		}
	} else if err := tx.EndJob(ctx, j.ID, why); err != nil {
		return nil, err
	}
	doc, err := tx.LoadByID(ctx, j.PlanID)
	if err != nil {
		return nil, err
	}
	q := askedOf(j, doc)
	if _, _, err := askedQuestion(ctx, tx, q); errors.Is(err, errChanged) {
		return nil, nil // it's another question by now
	} else if err != nil {
		return nil, err
	}
	var origin plan.StoredPlan
	for _, p := range listed {
		if p.ID == j.PlanID {
			origin = p
		}
	}
	tried, err := tx.Attempts(ctx, j.Entity, j.RowID, j.SentUpdatedAt)
	if err != nil {
		return nil, err
	}
	skip := make([]string, len(tried))
	for i, a := range tried {
		skip[i] = a.MachineID
	}
	repo := ""
	if origin.Repo != nil {
		repo = *origin.Repo
	}
	next := store.Job{PlanID: j.PlanID, Entity: j.Entity, RowID: j.RowID, Kind: j.Kind, CommentID: j.CommentID, SentUpdatedAt: j.SentUpdatedAt, TakeOver: j.TakeOver}
	pick, ok, err := tx.PickMachine(ctx, j.PlanID, repo, c.Now(), skip...)
	if err != nil {
		return nil, err
	}
	if ok {
		next.MachineID = pick.ID
		id, err := tx.SendJob(ctx, next)
		if err != nil {
			return nil, err
		}
		return nil, jobQueued(ctx, tx, id, stage.Batch, next)
	}
	off := "no_agents"
	if c.Agents != nil {
		if off, _ = c.Agents.off(origin, c.Agents.checkout(ctx, tx, origin)); off == "" {
			q.send, q.request, q.batch = c.Agents.send(q.key()), plan.NewID(), stage.Batch
			q.failed = func() { c.handBack(q) }
			return &q, c.queued(ctx, tx, q)
		}
	}
	reasons := []string{}
	for _, a := range tried {
		if a.Why != "" {
			reasons = append(reasons, a.Why)
		}
	}
	next.Error = strings.Join(reasons, " ") + " No other machine with this repo is polling, and " + serverCant(off, repo) + "."
	if _, err := tx.SendJob(ctx, next); err != nil {
		return nil, err
	}
	return nil, setInReview(ctx, tx, j.PlanID, []string{j.RowID}, store.StatusOpen, store.StepFailed)
}

// startHere runs on this server the questions that reassign gave it, after they're saved.
func (c Config) startHere(here []*asked) {
	for _, p := range here {
		q := *p
		if c.Agents.sentSince(q) {
			continue // the user sent it again since, and that send has it
		}
		c.startAsked(q)
	}
}

// serverCant says why this server can't run an agent, from the reason Agents.off gives, for a failed send's message.
func serverCant(off, repo string) string {
	if repo == "" {
		repo = "this plan's repo"
	}
	switch off {
	case "turned_off":
		return "this server's agents are turned off"
	case "not_installed":
		return "Claude Code isn't installed on this server"
	case "other_repo":
		return "this server's checkout is of another repo than " + repo
	case "no_agents":
		return "this server runs no agents"
	}
	return "this server has no checkout of " + repo + " to run it in"
}
