package api

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"gad/internal/agent"
	"gad/internal/store"
)

// The stages of this server's runs, as the database keeps them (store.RunStage), so that the page can say what each is
// doing, also after a restart.

// liveStage is the stage that a run is in. It's only used by the run's own goroutine.
type liveStage struct {
	run           store.RunStage // what all its stages share
	outcome, note string         // how the live one ends when the run goes on; "" is done
}

// ended says what the live stage came to, for when the run goes on from it.
func (l *liveStage) ended(found []finding, err error) { l.outcome, l.note = readOutcome(found, err) }

// at is a stage of the run.
func (l *liveStage) at(stage string, m agent.Model) store.RunStage {
	s := l.run
	s.Stage, s.Model, s.Effort = stage, m.Name, m.Effort
	return s
}

// next ends the live stage and begins another. Call began once that's saved.
func (l *liveStage) next(ctx context.Context, tx *store.Tx, stage string, m agent.Model) error {
	return tx.NextRunStage(ctx, l.at(stage, m), orDone(l.outcome), l.note)
}

// began forgets how the stage before ended: it's saved.
func (l *liveStage) began() { l.outcome, l.note = "", "" }

// end ends the run's last stage, given the run's error. Another run that took over has ended it already.
func (l *liveStage) end(ctx context.Context, tx *store.Tx, err error) error {
	outcome, note := orDone(l.outcome), l.note
	if err != nil {
		outcome, note = stageOutcome(err)
	}
	if err := tx.EndRunStage(ctx, l.run, outcome, note); !errors.Is(err, store.ErrStageLost) {
		return err
	}
	return nil
}

func orDone(outcome string) string {
	if outcome == "" {
		return store.StageDone
	}
	return outcome
}

// stageOutcome is how a stage ended when its run ended with err, and a note for the user.
func stageOutcome(err error) (outcome, note string) {
	var failed *agent.Error
	switch {
	case err == nil:
		return store.StageDone, ""
	case errors.Is(err, errChanged), errors.As(err, &failed) && failed.Problem == problemTaken:
		return store.StageChanged, ""
	case errors.Is(err, context.Canceled), failed != nil && failed.Problem == agent.Stopped:
		return store.StageStopped, ""
	}
	return store.StageFailed, err.Error()
}

// runAgent runs an agent for the run r.Session, and first records on its live stages which Claude Code session that
// is, so that a run that fails or is stopped names its transcript too. The agent runs also when that can't be saved.
func (a *Agents) runAgent(ctx context.Context, st Store, r agent.Request) (agent.Reply, error) {
	r.ClaudeSession = uuid.NewString()
	if err := a.update(ctx, st.Update, func(tx *store.Tx) error {
		tx.As(a.change(r.Session))
		return tx.SetStageClaudeSession(ctx, r.Session, r.ClaudeSession)
	}); err != nil {
		a.Log.Warn("Agent's session not saved", "run", r.Session, "claude_session", r.ClaudeSession, "error", err.Error())
	}
	return a.Runner.Run(ctx, r)
}
