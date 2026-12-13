package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// The steps of a job on a client machine. Its daemon runs one agent at a time and
// sends back what it came to. When that has to be read by the reviewer, or rewritten, the server answers with the next
// prompt, on the same job, until there's something to save. The decisions are the ones of a run here (progress). How far
// the job has got goes along with each prompt and comes back with its reply, so the server keeps nothing in between, and a
// restart loses nothing.

// DaemonHeader is where a daemon says what it is, on each call (Daemon). In a header, as a server from before the steps
// refuses a body with a field it doesn't know.
const DaemonHeader = "Gad-Daemon"

// Daemon is a daemon that takes steps. One from before them doesn't send it: what its agents write is saved unread.
type Daemon struct {
	Author   agent.Model `json:"author"`
	Reviewer agent.Model `json:"reviewer"` // with no name, none
}

// RoleReviewer is the Work of an agent that only reads: it has no shell, and runs as the daemon's reviewer.
const RoleReviewer = "reviewer"

func daemonOf(r *http.Request) *Daemon {
	var d Daemon
	if json.Unmarshal([]byte(r.Header.Get(DaemonHeader)), &d) != nil {
		return nil
	}
	return &d
}

// jobState is how far a job has got, as its daemon carries it.
type jobState struct {
	Stage    string `json:"stage"`    // the stage that the reply ends: drafting, checking or rewriting
	Prompted string `json:"prompted"` // when the server wrote the prompt that it answers
	// The draft so far, and when its author read the plan.
	Output  json.RawMessage `json:"output,omitempty"`
	Session string          `json:"session,omitempty"`
	At      string          `json:"at,omitempty"`
	// What progress had then.
	Found   []finding `json:"found,omitempty"`
	Why     string    `json:"why,omitempty"`
	Rewrote bool      `json:"rewrote,omitempty"`
	// Confirmed is for when the rewrite fails, and the draft that was read is saved after all.
	Confirmed []string `json:"confirmed,omitempty"`
}

// stateOf is how far the job was that in replies to. A reply with none is to the first prompt.
func stateOf(in JobReply, j store.SentJob) (jobState, error) {
	s := jobState{Stage: store.StageDrafting, Prompted: j.ClaimedAt}
	if len(in.State) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(in.State, &s); err != nil {
		return s, refuse(http.StatusBadRequest, "the job's state isn't one this server gave: %v", err)
	}
	return s, nil
}

// failure is why the daemon's agent gave no reply; nil when it did.
func (r JobReply) failure() *agent.Error {
	switch {
	case r.Declined:
		return &agent.Error{Problem: agent.Failed, Detail: r.Detail}
	case r.Problem != "":
		return &agent.Error{Problem: r.Problem, Detail: r.Detail}
	}
	return nil
}

// jobStep takes a job's reply, and says what's next. outcome and note are how the stage it was in ends. doc is the plan
// now, and machine the client machine's name.
func (c Config) jobStep(ctx context.Context, tx *store.Tx, j store.SentJob, doc plan.Document, in JobReply, s jobState, d *Daemon, machine string) (p progress, next step, outcome, note string, err error) {
	// The server has no copy of the plan the agent read, so the plan's history says what that was.
	asRead := func(output json.RawMessage, session, at string) (draft, error) {
		was, err := tx.PlanAtTime(ctx, j.PlanID, at)
		if errors.Is(err, store.ErrNotFound) {
			was, err = plan.Document{Plan: doc.Plan}, nil // nothing to compare with: what a change names counts as moved
		}
		// The agent isn't asked again when the plan moved: the first clash is what the user hears of.
		return draft{agent.Reply{Output: output, Session: session}, seen{docs: map[string]plan.Document{doc.Plan.Slug: was}, at: at, last: true}}, err
	}
	read := func(d draft) (written, error) { return writtenOn(j.Kind, j.RowID, d) }
	reviewer := d != nil && d.Reviewer.Name != ""
	p = progress{found: s.Found, why: s.Why, rewrote: s.Rewrote, confirmed: s.Confirmed}
	outcome = store.StageDone
	if s.Stage != store.StageDrafting {
		if p.d, err = asRead(s.Output, s.Session, s.At); err != nil {
			return p, next, outcome, note, err
		}
		if p.w, err = read(p.d); err != nil { // it was read before it was handed on
			return p, next, outcome, note, refuse(http.StatusBadRequest, "the job's state isn't one this server gave: %v", err)
		}
	}
	failed := in.failure()
	switch s.Stage {
	case store.StageChecking:
		p.found = p.w.wrong
		var found []finding
		var confirmed []string
		var lookErr error
		if failed != nil {
			lookErr = failed
		} else if found, _, lookErr = readFindings(p.w, in.Output); lookErr != nil {
			errors.As(lookErr, &failed)
		} else {
			confirmed = readConfirmed(p.w, in.Output)
		}
		outcome, note = readOutcome(slices.Concat(p.w.wrong, found), lookErr)
		return p, p.looked(found, confirmed, failed), outcome, note, nil
	case store.StageRewriting:
		if failed == nil {
			again, err := asRead(in.Output, in.Session, s.Prompted)
			if err != nil {
				return p, next, outcome, note, err
			}
			next, err := p.wrote(again, read, reviewer)
			if err == nil {
				return p, next, outcome, note, nil
			}
			failed = &agent.Error{Problem: agent.BadReply, Detail: err.Error()}
		}
		return p, p.notRewritten(failed), store.StageFailed, failed.Error(), nil
	}
	first, err := asRead(in.Output, in.Session, s.Prompted)
	if err != nil {
		return p, next, outcome, note, err
	}
	p.d = first // also one that can't be read: the save says why
	if d == nil {
		if w, err := read(first); err == nil && (w.toRead() || len(w.wrong) > 0) {
			p.d.read.left = leftover{found: w.wrong, why: "**Not reviewed:** the gad on " + machine + " is too old to have its agents' work reviewed. Update it there with `gad update`."}
		}
		return p, stepSave, outcome, note, nil
	}
	if next, err = p.wrote(first, read, reviewer); err != nil {
		next = stepSave
	}
	return p, next, outcome, note, nil
}

// handOn is a job's next prompt, for the same daemon. outcome and note are how the stage before it ends.
func (c Config) handOn(ctx context.Context, tx *store.Tx, j store.SentJob, doc plan.Document, b *plan.Blocker, p progress, next step, was jobState, d *Daemon, outcome, note string) (*Work, error) {
	listed, err := tx.List(ctx)
	if err != nil {
		return nil, err
	}
	work, err := c.workOn(ctx, tx, j, doc, b, listed)
	if err != nil {
		return nil, err
	}
	thread, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	s := jobState{
		Stage: store.StageChecking, Prompted: tx.Now(), Output: p.d.Output, Session: p.d.Session, At: p.d.read.at,
		Why: p.why, Rewrote: p.rewrote, Confirmed: p.confirmed,
	}
	model := d.Reviewer
	if next == stepReview {
		work.Role = RoleReviewer
		work.Prompt, work.Schema = reviewerPrompt(p.w, c.reviewerMaterial(doc, b, "", thread)), reviewerSchema
	} else {
		s.Stage, s.Found, model = store.StageRewriting, p.found, d.Author
		work.Prompt, work.Schema = c.runPrompt(j.Kind, doc, b, "", thread)
		work.Prompt += rewritePrompt(p.d, p.found)
	}
	if work.State, err = json.Marshal(s); err != nil {
		return nil, err
	}
	// The same reply sent twice, as its answer got lost, gets the same prompt, but the stage has moved on already.
	stage, err := jobStage(ctx, tx, j)
	if err != nil {
		return nil, err
	}
	if stage.Stage != "" && stage.Stage != was.Stage {
		return &work, nil
	}
	stage.Stage, stage.Model, stage.Effort = s.Stage, model.Name, model.Effort
	tx.As(c.jobChange(ctx, j.ID))
	if err := tx.NextRunStage(ctx, stage, outcome, note); err != nil && !errors.Is(err, store.ErrStageLost) {
		return nil, err
	}
	return &work, tx.SeeJob(ctx, j.ID)
}

// jobStage is the stage that a job's run is in, with what all its stages share. Its Stage is "" when it's in none, as for a
// job sent before gad kept them.
func jobStage(ctx context.Context, tx *store.Tx, j store.SentJob) (store.RunStage, error) {
	s := store.RunStage{PlanID: j.PlanID, Entity: j.Entity, RowID: j.RowID, Session: "serve-" + j.ID, Kind: j.Kind}
	live, err := tx.LiveRunStages(ctx, j.Entity, j.Kind)
	if was, ok := live[j.RowID]; ok && was.Session == s.Session {
		s.Batch, s.Stage = was.Batch, was.Stage
	}
	return s, err
}

// jobQueued saves that a job waits for its machine's daemon. batch is what it was sent with.
func jobQueued(ctx context.Context, tx *store.Tx, id, batch string, j store.Job) error {
	return tx.ClaimRun(ctx, store.RunStage{
		PlanID: j.PlanID, Entity: j.Entity, RowID: j.RowID, Session: "serve-" + id, Batch: batch, Kind: j.Kind, Stage: store.StageQueued, MachineID: j.MachineID,
	}, 0)
}

// endJobStage ends the stage that a job's run is in, before the job itself ends.
func endJobStage(ctx context.Context, tx *store.Tx, j store.SentJob, outcome, note string) error {
	err := tx.EndRunStage(ctx, store.RunStage{Entity: j.Entity, RowID: j.RowID, Session: "serve-" + j.ID, Kind: j.Kind}, outcome, note)
	if errors.Is(err, store.ErrStageLost) {
		return nil
	}
	return err
}

// workOn is a job's work but for what to ask.
func (c Config) workOn(ctx context.Context, tx *store.Tx, j store.SentJob, doc plan.Document, b *plan.Blocker, listed []plan.StoredPlan) (w Work, err error) {
	w = Work{ID: j.ID, Kind: j.Kind, Plan: doc.Plan.Slug, Item: b.Slug}
	if i := slices.IndexFunc(listed, func(p plan.StoredPlan) bool { return p.ID == j.PlanID }); i >= 0 && listed[i].Repo != nil {
		w.Repo = *listed[i].Repo
	}
	w.Directories, err = tx.Checkouts(ctx, j.MachineID, w.Repo)
	return w, err
}
