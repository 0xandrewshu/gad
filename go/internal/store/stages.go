package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// The stages of the runs that gad itself starts, on its server or a client machine. The live stage is also the claim on what the run is about: several servers can share a
// database, and only the one whose run has the live stage works on it.

// RunRequest is a run about a request, as RunTask and RunQuestion are about theirs.
const RunRequest = "requests"

// Stages of a run.
const (
	StageQueued    = "queued"    // waiting for its turn, or getting ready
	StageDrafting  = "drafting"  // the agent works
	StageChecking  = "checking"  // a second agent checks what it wrote
	StageRewriting = "rewriting" // it's fixing what the check found
)

// How a stage ended.
const (
	StageDone    = "done"
	StagePassed  = "passed"  // checking: nothing to fix
	StageFlagged = "flagged" // checking: something to fix
	StageFailed  = "failed"
	StageStopped = "stopped" // by the user, or its server stopped
	StageChanged = "changed" // what it's about changed meanwhile, so its work wasn't used
	StageLost    = "lost"    // its server went away without ending it
)

// RunStage is a stage of a run. Live when EndedAt is "".
type RunStage struct {
	PlanID         string // "" for a request
	Entity, RowID  string
	Session, Batch string
	Kind, Stage    string
	Model, Effort  string
	ClaudeSession  string // Claude Code's ID of the stage's last agent, which names its transcript; "" for none
	MachineID      string // the machine that runs it; "" is the transaction's own
	StartedAt      time.Time
	EndedAt        string
	Outcome, Note  string
}

// ClaimedError is the refusal to start a run on what another run has the live stage of.
type ClaimedError struct{ RunStage }

func (e *ClaimedError) Error() string {
	return fmt.Sprintf("another agent is on this (session %s, %s since %s)", e.Session, e.Stage, e.StartedAt.Format(time.RFC3339))
}

// ErrStageLost is a run whose stage isn't live anymore: another server has taken its work.
var ErrStageLost = errors.New("another server has taken this over")

// Claimed reports whether a stage keeps other runs off. One that's older than limit doesn't: no run takes that long, so
// its server went away.
func (s RunStage) Claimed(now time.Time, limit time.Duration) bool {
	return s.EndedAt == "" && now.Sub(s.StartedAt) < limit
}

// ClaimRun starts a run's first stage. It's a *ClaimedError when another run has a live stage on the same thing, unless
// that one is older than limit: then it ends as lost. A run that waited for its turn has a live stage of its own, which is
// done. The transaction has the write lock, so of two servers that claim
// at once, one is refused.
func (t *Tx) ClaimRun(ctx context.Context, s RunStage, limit time.Duration) error {
	live, err := t.LiveRunStages(ctx, s.Entity, s.Kind)
	if err != nil {
		return err
	}
	if was, ok := live[s.RowID]; ok {
		now, err := time.Parse(time.RFC3339Nano, t.now)
		if err != nil {
			return err
		}
		if was.Session != s.Session && was.Claimed(now, limit) {
			return &ClaimedError{was}
		}
		outcome := StageLost
		if was.Session == s.Session {
			outcome = StageDone // its own, from when it was queued
		}
		if err := t.EndRunStage(ctx, was, outcome, ""); err != nil {
			return err
		}
	}
	return t.insertStage(ctx, s)
}

// NextRunStage ends a run's live stage, with its outcome and a note, and starts the next. It's ErrStageLost when the
// run has none.
func (t *Tx) NextRunStage(ctx context.Context, s RunStage, outcome, note string) error {
	if err := t.EndRunStage(ctx, s, outcome, note); err != nil {
		return err
	}
	return t.insertStage(ctx, s)
}

// EndRunStage ends the live stage of the run that s is of, with its outcome and a note. It's ErrStageLost when the run
// has none.
func (t *Tx) EndRunStage(ctx context.Context, s RunStage, outcome, note string) error {
	n, err := t.q.EndRunStage(ctx, db.EndRunStageParams{
		EndedAt: nullID(t.now), Outcome: nullID(outcome), Note: nullID(note), Entity: s.Entity, RowID: s.RowID, Kind: s.Kind, Session: s.Session,
	})
	if err == nil && n == 0 {
		return ErrStageLost
	}
	return err
}

// SetStageClaudeSession records which Claude Code session does the work of a run's live stages. session is the run's.
func (t *Tx) SetStageClaudeSession(ctx context.Context, session, claudeSession string) error {
	return t.q.SetStageClaudeSession(ctx, db.SetStageClaudeSessionParams{ClaudeSession: nullID(claudeSession), UpdatedAt: t.now, Session: session})
}

// LoseRunStages ends the live stages of every run about one thing, as lost: gad took it back from a server that's gone.
func (t *Tx) LoseRunStages(ctx context.Context, entity, rowID string) error {
	return t.q.LoseRunStages(ctx, db.LoseRunStagesParams{EndedAt: nullID(t.now), Entity: entity, RowID: rowID})
}

// LiveRunStages are the live stages of the runs of a kind, by what they're about.
func (t *Tx) LiveRunStages(ctx context.Context, entity, kind string) (map[string]RunStage, error) {
	rows, err := t.q.ListLiveRunStages(ctx, db.ListLiveRunStagesParams{Entity: entity, Kind: kind})
	if err != nil {
		return nil, err
	}
	out := make(map[string]RunStage, len(rows))
	for _, r := range rows {
		if out[r.RowID], err = runStage(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PlanRunStages are all the stages of the runs about a plan's questions and actions, oldest first.
func (t *Tx) PlanRunStages(ctx context.Context, planID string) ([]RunStage, error) {
	return runStages(t.q.ListPlanRunStages(ctx, nullID(planID)))
}

// RowRunStages are all the stages of the runs about one thing, oldest first.
func (t *Tx) RowRunStages(ctx context.Context, entity, rowID string) ([]RunStage, error) {
	return runStages(t.q.ListRowRunStages(ctx, db.ListRowRunStagesParams{Entity: entity, RowID: rowID}))
}

// AllLiveRunStages are the live stages of every run, oldest first.
func (t *Tx) AllLiveRunStages(ctx context.Context) ([]RunStage, error) {
	return runStages(t.q.ListAllLiveRunStages(ctx))
}

func runStages(rows []db.RunStage, err error) ([]RunStage, error) {
	if err != nil {
		return nil, err
	}
	out := make([]RunStage, len(rows))
	for i, r := range rows {
		if out[i], err = runStage(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// LastRunStage is the stage that began last on one thing, live or not; nil when there was none.
func (t *Tx) LastRunStage(ctx context.Context, entity, rowID, kind string) (*RunStage, error) {
	r, err := t.q.LastRunStage(ctx, db.LastRunStageParams{Entity: entity, RowID: rowID, Kind: kind})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s, err := runStage(r)
	return &s, err
}

func (t *Tx) insertStage(ctx context.Context, s RunStage) error {
	on := nullID(s.MachineID)
	if s.MachineID == "" {
		machine, err := t.machine(ctx, t.by.Machine)
		if err != nil {
			return err
		}
		on = machine.id
	}
	return t.q.InsertRunStage(ctx, db.InsertRunStageParams{
		ID: plan.NewID(), PlanID: nullID(s.PlanID), MachineID: on, Entity: s.Entity, RowID: s.RowID, Session: s.Session,
		Batch: nullID(s.Batch), Kind: s.Kind, Stage: s.Stage, Model: nullID(s.Model), Effort: nullID(s.Effort), CreatedAt: t.now, UpdatedAt: t.now,
	})
}

func runStage(r db.RunStage) (RunStage, error) {
	at, err := time.Parse(time.RFC3339Nano, r.CreatedAt)
	if err != nil {
		return RunStage{}, fmt.Errorf("run stage %s: %w", r.ID, err)
	}
	return RunStage{
		PlanID: r.PlanID.String, Entity: r.Entity, RowID: r.RowID, Session: r.Session, Batch: r.Batch.String, Kind: r.Kind, Stage: r.Stage,
		Model: r.Model.String, Effort: r.Effort.String, StartedAt: at, EndedAt: r.EndedAt.String, Outcome: r.Outcome.String, Note: r.Note.String,
		MachineID: r.MachineID.String, ClaudeSession: r.ClaudeSession.String,
	}, nil
}
