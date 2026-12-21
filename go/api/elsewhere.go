package api

import (
	"context"
	"slices"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// What the page says of a plan's agents on client machines.

// problemMachine is a run that was sent to a client machine, or couldn't be, and came back: its Detail says why.
const problemMachine = "machine"

// thisServer is the machine of a run that the server does itself, where client daemons are in use.
const thisServer = "this server"

// elsewhere is what the database knows of a plan's agents, beyond what this server does itself.
type elsewhere struct {
	can  bool // a client machine can run them now
	used bool // client daemons are in use here, so each run says where it is
	runs []PageRun
	work []PageWork // every run there was, this server's too
	ids  []string   // the plan's questions and actions, in order
	// copied is the numbers of those that the shared database's agents have, which this one was copied from.
	copied []string
}

// elsewhere reads it. It's read in the transaction, and put on the page after: the server's own runs may start in
// between.
func (c Config) elsewhere(ctx context.Context, tx *store.Tx, doc plan.Document, origin plan.StoredPlan) (e elsewhere, err error) {
	planID := doc.Plan.ID
	copied, err := tx.Copied(ctx)
	if err != nil {
		return e, err
	}
	var stamps map[string]store.Stamps
	if len(copied) > 0 {
		if stamps, err = tx.BlockerStamps(ctx, planID); err != nil {
			return e, err
		}
	}
	e.copied = []string{}
	for _, b := range doc.Blockers {
		e.ids = append(e.ids, b.ID)
		if copied.Has(b.ID, stamps[b.ID].UpdatedAt) {
			e.copied = append(e.copied, b.Slug)
		}
	}
	if e.work, err = c.planWork(ctx, tx, doc); err != nil {
		return e, err
	}
	if e.used, err = tx.AnyDaemon(ctx); err != nil {
		return e, err
	}
	repo := ""
	if origin.Repo != nil {
		repo = *origin.Repo
		if _, e.can, err = tx.PickMachine(ctx, planID, repo, c.Now()); err != nil {
			return e, err
		}
	}
	jobs, err := tx.PlanJobs(ctx, planID)
	if err != nil {
		return e, err
	}
	for _, j := range jobs {
		run := PageRun{Task: j.Number, Machine: j.Machine, sent: j.CreatedAt}
		switch {
		case j.Live && j.ClaimedAt == "":
			run.State = "waiting"
			run.Note = "It has this repo."
			if j.LastUpdated {
				run.Note = "It last updated this plan."
			}
		case j.Live:
			run.State = "running"
			if at, err := time.Parse(time.RFC3339Nano, j.ClaimedAt); err == nil {
				run.StartedAt = at.UTC().Format(time.RFC3339Nano)
			}
			dirs, err := tx.Checkouts(ctx, j.MachineID, repo)
			if err != nil {
				return e, err
			}
			if len(dirs) > 0 {
				run.Note = "In " + dirs[0] + "."
			}
		case j.Error != "" && j.Status == store.StatusOpen && j.Step == store.StepFailed:
			run.State, run.Problem, run.Detail = "failed", problemMachine, j.Error
			run.Note = "Your answer is kept: submit it again."
			if j.MachineID == "" {
				run.Detail, run.Note = "No machine could take it", j.Error+" Your answer is kept."
			}
		default:
			continue
		}
		e.runs = append(e.runs, run)
	}
	return e, nil
}

// on is p, the server's own view, with what's elsewhere. A server that can't run an agent still takes sends while a
// client machine can, so nothing is off then.
func (e elsewhere) on(a *Agents, p PageAgent) PageAgent {
	p.Work, p.Batch, p.Copied = a.inLine(live(e.work)), batchOf(e.work, e.ids), e.copied
	if e.can {
		p.Off, p.Where = "", ""
	}
	for i, r := range p.Runs {
		if !e.used {
			break // no daemons: the server's runs are all there is, and say nothing of machines
		}
		p.Runs[i].Machine = thisServer
		if r.State == "running" || r.State == "waiting" {
			p.Runs[i].Note = "No machine with this repo is polling."
		}
	}
	for _, r := range e.runs {
		switch i := slices.IndexFunc(p.Runs, func(have PageRun) bool { return have.Task == r.Task }); {
		case i < 0:
			p.Runs = append(p.Runs, r)
		case r.State != "failed": // a machine's live job is later than whatever the server last did
			p.Runs[i] = r
		case p.Runs[i].State == runStopped || p.Runs[i].State == runChanged:
			p.Runs[i] = r // the user stopped it, or it changed, and the send since failed
		case p.Runs[i].State == "failed" && !startedAfter(p.Runs[i].StartedAt, r.sent):
			// Both failed: the later attempt's failure is the one to show, not the first one's.
			p.Runs[i] = r
		}
	}
	return p
}

// startedAfter reports whether a run that started at started is later than a send at sent. When either isn't a time,
// it isn't known to be, so the send's failure is the one shown.
func startedAfter(started, sent string) bool {
	a, errA := time.Parse(time.RFC3339Nano, started)
	b, errB := time.Parse(time.RFC3339Nano, sent)
	return errA == nil && errB == nil && a.After(b)
}
